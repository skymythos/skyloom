package observability

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

func TestExecutionFactsGreptimeIntegration(t *testing.T) {
	endpoint := os.Getenv("FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	if endpoint == "" {
		t.Skip("set FUSION_TEST_FACTS_GREPTIME_ENDPOINT for durable statistics verification")
	}
	store, err := NewGreptimeFacts(BackendConfig{Endpoint: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	ddl, err := os.ReadFile("../../deploy/helm/fusion-harness/files/observability/greptimedb-facts.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.sql(t.Context(), string(ddl)); err != nil {
		t.Fatal(err)
	}
	workspace := "facts-" + fmt.Sprint(time.Now().UnixNano())
	at := time.Now().UTC()
	for _, scenario := range []string{"task", "bot", "automation"} {
		t.Run(scenario, func(t *testing.T) {
			facts := []observation.Fact{
				{ID: "attempt1/call1", Kind: "usage", UsageKnown: true, WorkspaceID: workspace, ExecutionID: scenario, At: at, InputTokens: 10, OutputTokens: 2, CostMicros: 5, CostKnown: true},
				{ID: "attempt2/call1", Kind: "usage", UsageKnown: true, WorkspaceID: workspace, ExecutionID: scenario, At: at.Add(time.Nanosecond), InputTokens: 20, OutputTokens: 3, CostMicros: 7, CostKnown: true},
				TimingFact(workspace, scenario, "2", at.Add(time.Second), 1500, true, 1, 2),
			}
			if err := store.Write(t.Context(), workspace, scenario, facts); err != nil {
				t.Fatal(err)
			}
			// 重新建立查询客户端，验证查询不依赖写入客户端内存。
			reader, _ := NewGreptimeFacts(BackendConfig{Endpoint: endpoint})
			for range 2 {
				if err := store.Write(t.Context(), workspace, scenario, facts); err != nil {
					t.Fatal(err)
				}
			}
			old := TimingFact(workspace, scenario, "1", at, 100, false, 1, 1)
			if err := store.Write(t.Context(), workspace, scenario, []observation.Fact{old}); err != nil {
				t.Fatal(err)
			}
			values, err := reader.Read(t.Context(), workspace, []string{scenario})
			if err != nil {
				t.Fatal(err)
			}
			v := values[scenario]
			if v.Calls != 2 || v.InputTokens != 30 || v.OutputTokens != 5 || v.CostMicros != 12 || v.ActiveMillis != 1500 || !v.UsageKnown || !v.CostKnown {
				t.Fatalf("retry duplicated or stale observation won: %+v", v)
			}
			other, err := reader.Read(t.Context(), workspace+"-other", []string{scenario})
			if err != nil || len(other) != 0 {
				t.Fatalf("workspace isolation: %+v %v", other, err)
			}
		})
	}
	t.Run("lost acknowledgement", func(t *testing.T) {
		target, _ := url.Parse(endpoint)
		proxy := httputil.NewSingleHostReverseProxy(target)
		var lose atomic.Bool
		lose.Store(true)
		proxy.ModifyResponse = func(r *http.Response) error {
			if lose.Swap(false) {
				return fmt.Errorf("injected acknowledgement loss after database write")
			}
			return nil
		}
		server := httptest.NewServer(proxy)
		defer server.Close()
		writer, _ := NewGreptimeFacts(BackendConfig{Endpoint: server.URL})
		fact := observation.Fact{ID: "call", Kind: "usage", UsageKnown: true, WorkspaceID: workspace, ExecutionID: "ack-loss", At: at, InputTokens: 1}
		if writer.Write(t.Context(), workspace, "ack-loss", []observation.Fact{fact}) == nil {
			t.Fatal("lost acknowledgement was accepted")
		}
		if err := writer.Write(t.Context(), workspace, "ack-loss", []observation.Fact{fact}); err != nil {
			t.Fatal(err)
		}
		values, err := writer.Read(t.Context(), workspace, []string{"ack-loss"})
		if err != nil || values["ack-loss"].Calls != 1 {
			t.Fatalf("retry after uncertain commit: %+v %v", values, err)
		}
	})
	t.Run("more than trace detail limit", func(t *testing.T) {
		facts := make([]observation.Fact, 10001)
		for i := range facts {
			facts[i] = observation.Fact{ID: fmt.Sprint(i), Kind: "usage", UsageKnown: true, WorkspaceID: workspace, ExecutionID: "large", At: at, InputTokens: 1}
		}
		if err := store.Write(t.Context(), workspace, "large", facts); err != nil {
			t.Fatal(err)
		}
		values, err := store.Read(t.Context(), workspace, []string{"large"})
		if err != nil || values["large"].InputTokens != 10001 {
			t.Fatalf("aggregate truncated: %+v %v", values, err)
		}
	})
}

func TestExecutionFactsScopedFallbackAndInterruptedSeal(t *testing.T) {
	endpoint := os.Getenv("FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	if endpoint == "" {
		t.Skip("requires isolated GreptimeDB")
	}
	store, _ := NewGreptimeFacts(BackendConfig{Endpoint: endpoint})
	ws := "scoped-" + fmt.Sprint(time.Now().UnixNano())
	at := time.Now().UTC()
	base := observation.Fact{WorkspaceID: ws, ExecutionID: "mixed", At: at, UsageKnown: true, CostKnown: true}
	first := base
	first.ID = "a-call"
	first.Kind = "usage"
	first.ModelID = "model-a"
	first.NodeID = "a"
	first.AgentID = "session-a"
	first.InputTokens = 10
	first.CostMicros = 3
	redundant := first
	redundant.ID = "a-total"
	redundant.Kind = "fallback_usage"
	redundant.InputTokens = 1000
	second := base
	second.ID = "b-total"
	second.Kind = "fallback_usage"
	second.ModelID = "model-b"
	second.NodeID = "b"
	second.AgentID = "session-b"
	second.InputTokens = 20
	second.CostMicros = 4
	override := first
	override.ID = "a-cost"
	override.Kind = "cost_total"
	override.InputTokens = 0
	override.CostMicros = 7
	turn := base
	turn.ID = "turn"
	turn.Kind = "turn"
	turn.Quantity = 1
	marker := TimingFact(ws, "mixed", "one", at, 12, true, 1, 1)
	facts := []observation.Fact{first, redundant, second, override, turn, marker}
	if err := store.Write(t.Context(), ws, "mixed", facts); err != nil {
		t.Fatal(err)
	}
	values, err := store.Read(t.Context(), ws, []string{"mixed"})
	v := values["mixed"]
	if err != nil || v.InputTokens != 30 || v.CostMicros != 11 || v.Calls != 2 || v.Turns != 1 || !v.CostKnown {
		t.Fatalf("cross-agent fallback/cost contamination: %+v %v", v, err)
	}
	nodes, err := store.ReadNodes(t.Context(), ws, "mixed")
	if err != nil || nodes["a"].CostMicros != 7 || nodes["b"].InputTokens != 20 {
		t.Fatalf("node query differs: %+v %v", nodes, err)
	}
	models, err := store.ReadModels(t.Context(), ws, []string{"mixed"})
	if err != nil || len(models["mixed"]) != 2 {
		t.Fatalf("model grouping lost: %+v %v", models, err)
	}
	// 新代次时钟回退、只写入 pending marker；旧结束标记不能宣称新数据完整。
	pending := TimingFact(ws, "mixed", "two/pending", at.Add(-time.Hour), 15, false, 2, 1)
	if err := store.writeBatch(t.Context(), []observation.Fact{pending}); err != nil {
		t.Fatal(err)
	}
	values, err = store.Read(t.Context(), ws, []string{"mixed"})
	if err != nil || values["mixed"].Complete || values["mixed"].CostKnown {
		t.Fatalf("interrupted export falsely complete: %+v %v", values, err)
	}
	done := TimingFact(ws, "mixed", "two", pending.At, 15, true, 2, 1)
	done.UsageKnown, done.CostKnown = false, false
	if err := store.Write(t.Context(), ws, "mixed", append(facts[:5], done)); err != nil {
		t.Fatal(err)
	}
	values, err = store.Read(t.Context(), ws, []string{"mixed"})
	v = values["mixed"]
	if err != nil || !v.Complete || v.CostKnown || v.UsageKnown || v.CostMicros != 11 || v.ActiveMillis != 15 {
		t.Fatalf("failed attempt concealed unknown tail: %+v %v", v, err)
	}
}

func TestExecutionFactsRejectForeignBatchBeforeWriting(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	store, _ := NewGreptimeFacts(BackendConfig{Endpoint: server.URL})
	fact := observation.Fact{ID: "call", Kind: "usage", UsageKnown: true, WorkspaceID: "other", ExecutionID: "run", At: time.Now()}
	if store.Write(context.Background(), "workspace", "run", []observation.Fact{fact}) == nil || requests.Load() != 0 {
		t.Fatal("foreign fact reached storage")
	}
	_, err := store.Read(t.Context(), "workspace", make([]string, 201))
	if err == nil || !strings.Contains(err.Error(), "scope") {
		t.Fatalf("unbounded query accepted: %v", err)
	}
}

func TestExecutionFactsFailureCannotPublishFinalSeal(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 2 {
			http.Error(w, "injected data write failure", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"output":[{"affectedrows":1}]}`))
	}))
	defer server.Close()
	store, _ := NewGreptimeFacts(BackendConfig{Endpoint: server.URL})
	call := observation.Fact{ID: "call", Kind: "usage", WorkspaceID: "w", ExecutionID: "task", At: time.Now()}
	marker := TimingFact("w", "task", "final", call.At, 12, true, 1, 2)
	if err := store.Write(t.Context(), "w", "task", []observation.Fact{call, marker}); err == nil || requests.Load() != 2 {
		t.Fatalf("final seal published after failed data batch: requests=%d err=%v", requests.Load(), err)
	}
	call.InputTokens = -1
	if err := store.Write(t.Context(), "w", "task", []observation.Fact{call}); err == nil || requests.Load() != 2 {
		t.Fatal("invalid fact reached storage")
	}
	if _, err := store.Read(t.Context(), "", []string{"task"}); err == nil {
		t.Fatal("unscoped query accepted")
	}
	if _, err := store.Read(t.Context(), "w", []string{""}); err == nil {
		t.Fatal("empty identity accepted")
	}
	if values, err := store.Read(t.Context(), "w", nil); err != nil || len(values) != 0 {
		t.Fatal(values, err)
	}
}

func TestExecutionFactQueriesSurfaceOutageWithoutResponseSecrets(t *testing.T) {
	if _, err := NewGreptimeFacts(BackendConfig{Endpoint: "file:///tmp/stats"}); err == nil {
		t.Fatal("unsafe backend accepted")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "private-upstream-diagnostic", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	store, _ := NewGreptimeFacts(BackendConfig{Endpoint: server.URL})
	_, err := store.Read(t.Context(), "w", []string{"task"})
	if err == nil || strings.Contains(err.Error(), "private-upstream") {
		t.Fatal(err)
	}
	if _, err = store.ReadNodes(t.Context(), "w", "task"); err == nil {
		t.Fatal("node query hid storage outage")
	}
	if _, err = store.ReadModels(t.Context(), "w", []string{"task"}); err == nil {
		t.Fatal("model query hid storage outage")
	}
}
