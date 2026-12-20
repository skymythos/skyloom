package observability

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

func TestFlowCostQueryScopeAndInvalidAggregates(t *testing.T) {
	for _, amount := range []any{int64(12), "bad", int64(-1)} {
		t.Run(fmt.Sprint(amount), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				sql := r.Form.Get("sql")
				if !strings.Contains(sql, "workspace_id='w''1'") || !strings.Contains(sql, "GROUP BY r.definition_id") {
					t.Fatalf("unscoped query: %s", sql)
				}
				columns := []map[string]string{{"name": "definition_id"}, {"name": "runs"}, {"name": "cost_micros"}, {"name": "unknown_runs"}}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "output": []any{map[string]any{"records": map[string]any{"schema": map[string]any{"column_schemas": columns}, "rows": [][]any{{"flow", 2, amount, 1}}}}}})
			}))
			defer server.Close()
			store, _ := NewGreptimeFacts(BackendConfig{Endpoint: server.URL})
			values, err := store.ReadFlowCosts(t.Context(), "w'1")
			if amount == int64(12) {
				if err != nil || values["flow"] != (FlowCosts{Runs: 2, CostMicros: 12, UnknownRuns: 1}) {
					t.Fatalf("aggregate: %+v %v", values, err)
				}
			} else if err == nil {
				t.Fatal("invalid cost accepted")
			}
			if _, err := store.ReadFlowCosts(t.Context(), ""); err == nil {
				t.Fatal("empty workspace accepted")
			}
			if err := store.WriteFlowExecution(t.Context(), "w", "r", "f", time.Time{}); err == nil {
				t.Fatal("unstable creation time accepted")
			}
		})
	}
}

func TestFlowCostsGreptimeIntegration(t *testing.T) {
	endpoint := os.Getenv("FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	if endpoint == "" {
		t.Skip("set FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	}
	store, err := NewGreptimeFacts(BackendConfig{Endpoint: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	ddl, err := os.ReadFile("../../deploy/helm/fusion-harness/files/observability/greptimedb-facts.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.sql(t.Context(), string(ddl)); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureFlowFacts(t.Context()); err != nil {
		t.Fatal(err)
	}
	workspace := fmt.Sprintf("flow-costs-%d", time.Now().UnixNano())
	at := time.Now().UTC()
	for _, id := range []string{"known", "unknown", "zero", "pending", "trial"} {
		facts := []observation.Fact{TimingFact(workspace, id, "1", at, 0, id != "pending", 1, 1)}
		if id != "zero" && id != "pending" {
			facts = append(facts, observation.Fact{ID: "call", Kind: "usage", WorkspaceID: workspace, ExecutionID: id, At: at, CostMicros: 7, CostKnown: id != "unknown", UsageKnown: true})
		}
		for range 2 {
			if id != "trial" {
				if err := store.WriteFlowExecution(t.Context(), workspace, id, "flow", at); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Write(t.Context(), workspace, id, facts); err != nil {
				t.Fatal(err)
			}
		}
	}
	values, err := store.ReadFlowCosts(t.Context(), workspace)
	if err != nil || len(values) != 1 || values["flow"] != (FlowCosts{Runs: 4, CostMicros: 14, UnknownRuns: 2}) {
		t.Fatalf("flow costs: %+v %v", values, err)
	}
	other, err := store.ReadFlowCosts(t.Context(), workspace+"-other")
	if err != nil || len(other) != 0 {
		t.Fatalf("workspace leak: %+v %v", other, err)
	}
}

// BenchmarkFlowCostsGreptime 用 20 个流程、1,000 次运行、20,000 次调用测量整页费用汇总。
func BenchmarkFlowCostsGreptime(b *testing.B) {
	endpoint := os.Getenv("FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	if endpoint == "" {
		b.Skip("set FUSION_TEST_FACTS_GREPTIME_ENDPOINT")
	}
	store, err := NewGreptimeFacts(BackendConfig{Endpoint: endpoint})
	if err != nil {
		b.Fatal(err)
	}
	if err := store.EnsureFlowFacts(b.Context()); err != nil {
		b.Fatal(err)
	}
	workspace := fmt.Sprintf("flow-bench-%d", time.Now().UnixNano())
	seedFlowCostBenchmark(b, store, workspace)
	b.ResetTimer()
	for range b.N {
		values, err := store.ReadFlowCosts(b.Context(), workspace)
		if err != nil || len(values) != 20 || values["flow-0"] != (FlowCosts{Runs: 50, CostMicros: 1000}) {
			b.Fatalf("costs: %+v %v", values, err)
		}
	}
}

func seedFlowCostBenchmark(b *testing.B, store *GreptimeFacts, workspace string) {
	b.Helper()
	at := time.Now().UTC()
	var rows []string
	var facts []observation.Fact
	for i := range 1000 {
		id := fmt.Sprintf("run-%d", i)
		rows = append(rows, "("+sqlLiteral(at.Format(time.RFC3339Nano))+","+sqlLiteral(workspace)+","+sqlLiteral(id)+","+sqlLiteral(fmt.Sprintf("flow-%d", i%20))+")")
		facts = append(facts, TimingFact(workspace, id, "1", at, 0, true, 1, 1))
		for j := range 20 {
			facts = append(facts, observation.Fact{ID: fmt.Sprintf("call-%d", j), Kind: "usage", WorkspaceID: workspace, ExecutionID: id, At: at, CostMicros: 1, CostKnown: true, UsageKnown: true})
		}
	}
	if _, err := store.sql(b.Context(), "INSERT INTO fusion_flow_executions_v1 (created_at,workspace_id,execution_id,definition_id) VALUES "+strings.Join(rows, ",")); err != nil {
		b.Fatal(err)
	}
	if err := store.writeBatch(b.Context(), facts); err != nil {
		b.Fatal(err)
	}
}
