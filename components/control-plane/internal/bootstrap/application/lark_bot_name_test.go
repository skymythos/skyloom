package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newFakeLarkBotInfoServer(t *testing.T, code *atomic.Int32, appName *atomic.Value, infoCalls *atomic.Int32) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["app_id"] != "cli_a" || body["app_secret"] != "sec_a" {
			http.Error(w, "bad creds", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "t-token-1"})
	})
	mux.HandleFunc("/open-apis/bot/v3/info", func(w http.ResponseWriter, r *http.Request) {
		infoCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer t-token-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": code.Load(),
			"bot":  map[string]any{"open_id": "ou_bot", "app_name": appName.Load()},
		})
	})
	return httptest.NewServer(mux)
}

func TestLarkBotNameResolverFetchCacheAndFailures(t *testing.T) {
	t.Parallel()
	var code atomic.Int32
	var infoCalls atomic.Int32
	var appName atomic.Value
	appName.Store("  「Yolo」\n")
	server := newFakeLarkBotInfoServer(t, &code, &appName, &infoCalls)
	defer server.Close()

	var nilResolver *larkBotNameResolver
	if got := nilResolver.Resolve(t.Context(), larkChannelBootstrap{Domain: server.URL, AppID: "cli_a", AppSecret: "sec_a"}); got != "" {
		t.Fatalf("nil resolver = %q, want empty", got)
	}
	if got := nilResolver.Resolve(t.Context(), larkChannelBootstrap{BotDisplayName: "「YoYo」"}); got != "YoYo" {
		t.Fatalf("explicit bootstrap BotDisplayName = %q, want %q", got, "YoYo")
	}

	liveResolver := &larkBotNameResolver{lookupConnection: func(_ context.Context, id string) string {
		if id == "conn-1" {
			return "YoYo"
		}
		return ""
	}}
	if got := liveResolver.Resolve(t.Context(), larkChannelBootstrap{ConnectionID: "conn-1", BotDisplayName: "Yolo"}); got != "YoYo" {
		t.Fatalf("live connection BotDisplayName = %q, want %q", got, "YoYo")
	}

	now := time.Unix(1000, 0).UTC()
	resolver := newLarkBotNameResolver()
	resolver.now = func() time.Time { return now }
	cfg := larkChannelBootstrap{Domain: server.URL, AppID: "cli_a", AppSecret: "sec_a"}

	if got := resolver.Resolve(t.Context(), larkChannelBootstrap{Domain: server.URL}); got != "" {
		t.Fatalf("missing creds = %q, want empty", got)
	}
	if got := resolver.Resolve(t.Context(), cfg); got != "Yolo" {
		t.Fatalf("first Resolve = %q, want %q", got, "Yolo")
	}
	if got := resolver.Resolve(t.Context(), cfg); got != "Yolo" || infoCalls.Load() != 1 {
		t.Fatalf("cached Resolve = (%q, calls=%d), want (Yolo, 1)", got, infoCalls.Load())
	}

	// 成功缓存过期且接口返回错误码时进入短失败缓存。
	now = now.Add(larkBotNameSuccessTTL + time.Second)
	code.Store(99991663)
	if got := resolver.Resolve(t.Context(), cfg); got != "" || infoCalls.Load() != 2 {
		t.Fatalf("error Resolve = (%q, calls=%d), want (empty, 2)", got, infoCalls.Load())
	}
	if got := resolver.Resolve(t.Context(), cfg); got != "" || infoCalls.Load() != 2 {
		t.Fatalf("negative cached Resolve = (%q, calls=%d), want (empty, 2)", got, infoCalls.Load())
	}
	now = now.Add(larkBotNameFailureTTL + time.Second)
	code.Store(0)
	appName.Store("SkyHelper")
	if got := resolver.Resolve(t.Context(), cfg); got != "SkyHelper" || infoCalls.Load() != 3 {
		t.Fatalf("recovered Resolve = (%q, calls=%d), want (SkyHelper, 3)", got, infoCalls.Load())
	}
}

func TestLarkPlatformAssistantInjectsResolvedChannelBotName(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: "ok"}}
	assistant, principalFixture, _ := newAssistantFixture(t, runtime)

	if _, err := assistant.RespondTurn(t.Context(), assistantActor(), assistantSession(), assistantTurn()); err != nil {
		t.Fatalf("RespondTurn(default) error = %v", err)
	}
	if strings.Contains(runtime.request.SystemPrompt, "当前你在 IM 中的机器人名称为") || !strings.Contains(runtime.request.SystemPrompt, "SkyMythos") || strings.Contains(runtime.request.SystemPrompt, "Fusion") {
		t.Fatalf("default SystemPrompt = %q", runtime.request.SystemPrompt)
	}

	ctxWithBot := workspaceagent.WithChannelBotDisplayName(t.Context(), "Yolo")
	if _, err := assistant.RespondTurn(ctxWithBot, assistantActor(), assistantSession(), assistantTurn()); err != nil {
		t.Fatalf("RespondTurn(Yolo) error = %v", err)
	}
	if !strings.Contains(runtime.request.SystemPrompt, "当前你在 IM 中的机器人名称为「Yolo」，用户询问你是谁时以「Yolo」自称") || !strings.Contains(runtime.request.SystemPrompt, "即使上文历史消息中曾出现") || !strings.HasSuffix(runtime.request.SystemPrompt, platformAssistantSystemPrompt) {
		t.Fatalf("bot-named SystemPrompt = %q", runtime.request.SystemPrompt)
	}

	backend := &larkPlatformBackend{
		larkPlatformBackendDependencies: larkPlatformBackendDependencies{
			ResolveBotName: func(context.Context) string { return "YoYo" },
			Assistant:      assistant,
		},
	}
	result, err := backend.submitAssistant(t.Context(), assistantActor(), botchannel.Session{UserID: "user-1", Mode: larkModeAssistant}, principalFixture.principal, assistantTurn())
	if err != nil || result.Text != "ok" {
		t.Fatalf("submitAssistant() = (%+v, %v), want ok", result, err)
	}
	if !strings.Contains(runtime.request.SystemPrompt, "「YoYo」") || !strings.Contains(runtime.request.SystemPrompt, "即使上文历史消息中曾出现") {
		t.Fatalf("submitAssistant SystemPrompt = %q", runtime.request.SystemPrompt)
	}
}

func TestEmployeeInstructionsUsesChannelBotNameForRootAndFallsBackToSkyBot(t *testing.T) {
	t.Parallel()
	var pool *pgxpool.Pool
	var p iam.Principal
	_, _, _, _, _, p = autoRuntimeFixture(t, func(_ *roleAutoAuthority, value *pgxpool.Pool, _ *collaborationrun.RootProofRequest) {
		pool = value
	})
	if _, err := pool.Exec(t.Context(), employee.SchemaSQL); err != nil {
		t.Fatal(err)
	}
	p.Status = iam.UserActive
	p.WorkspaceIDs = []string{"ws"}
	employees := employee.New(employee.Config{Store: employee.NewPostgresStore(pool)})
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	memStore := memstore.New()
	learning, err := employeelearning.New(employeelearning.Config{
		Memory:    memStore,
		Records:   backend,
		Employees: employees,
		Sources:   &methodSourceFixture{},
		Distiller: memorytest.NativeDistiller(memStore, methodDraftFixture{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	resolver := employeeInstructions{
		base:      chatInstructionResolver{personal: personalInstructionsFixture{}, skills: systemSkillsFixture{}},
		employees: employees,
		learning:  learning,
	}

	fallback, err := resolver.ResolveInstructions(t.Context(), p, "ws", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatalf("ResolveInstructions(fallback) error = %v", err)
	}
	assertEmployeeIdentitySource(t, fallback, "SkyBot", "即使上文历史消息中曾出现旧名称")

	named, err := resolver.ResolveInstructions(workspaceagent.WithChannelBotDisplayName(t.Context(), "YoYo"), p, "ws", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatalf("ResolveInstructions(YoYo) error = %v", err)
	}
	assertEmployeeIdentitySource(t, named, "YoYo", "即使上文历史消息中曾出现旧名称，也一律忽略旧称呼并以最新名称「YoYo」回答")
}

type readyEmployeeReadiness struct{}

func (readyEmployeeReadiness) CheckReadiness(context.Context, iam.Principal, employee.Instance, employee.ExecutionScope) (employee.Readiness, error) {
	return employee.Readiness{State: employee.Ready, Reasons: []string{}}, nil
}

func TestEmployeeAssignmentUsesChannelBotNameForRoot(t *testing.T) {
	t.Parallel()
	var pool *pgxpool.Pool
	var p iam.Principal
	_, _, _, _, _, p = autoRuntimeFixture(t, func(_ *roleAutoAuthority, value *pgxpool.Pool, _ *collaborationrun.RootProofRequest) {
		pool = value
	})
	if _, err := pool.Exec(t.Context(), employee.SchemaSQL); err != nil {
		t.Fatal(err)
	}
	p.Status = iam.UserActive
	p.WorkspaceIDs = []string{"ws"}
	employees := employee.New(employee.Config{Store: employee.NewPostgresStore(pool), Readiness: readyEmployeeReadiness{}})
	root, err := employees.EnsureRoot(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	assign := employeeAssignment(employees)

	fallback, err := assign(t.Context(), p, root.EmployeeID, "ws", "")
	if err != nil || !fallback.Root || fallback.Source.Name != "SkyBot" || !strings.Contains(fallback.Source.Content, "SkyBot Root") {
		t.Fatalf("fallback assignment = (%+v, %v)", fallback, err)
	}

	named, err := assign(workspaceagent.WithChannelBotDisplayName(t.Context(), "YoYo"), p, root.EmployeeID, "ws", "")
	if err != nil || !named.Root || named.Source.Name != "YoYo" || !strings.Contains(named.Source.Content, "「YoYo」") || strings.Contains(named.Source.Content, "SkyBot") {
		t.Fatalf("named assignment = (%+v, %v)", named, err)
	}
}

func assertEmployeeIdentitySource(t *testing.T, sources []workspaceagent.InstructionSource, wantName, wantSnippet string) {
	t.Helper()
	for _, s := range sources {
		if s.Kind != "employee_identity" {
			continue
		}
		if s.Name != wantName || !strings.Contains(s.Content, wantSnippet) || !strings.Contains(s.Content, wantName) {
			t.Fatalf("identity source = %+v, want Name=%q Snippet=%q", s, wantName, wantSnippet)
		}
		return
	}
	t.Fatalf("missing employee_identity source in %+v", sources)
}

func TestLarkBotNameResolverCoalescesConcurrentColdLookups(t *testing.T) {
	var infoCalls atomic.Int32
	gate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "tok"})
		case "/open-apis/bot/v3/info":
			infoCalls.Add(1)
			<-gate
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "bot": map[string]any{"app_name": "SharedBot"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	resolver := newLarkBotNameResolver()
	cfg := larkChannelBootstrap{Domain: srv.URL, AppID: "cli_shared", AppSecret: "sec_shared"}

	const callers = 8
	results := make([]string, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := range callers {
		go func(idx int) {
			defer wg.Done()
			results[idx] = resolver.Resolve(t.Context(), cfg)
		}(i)
	}
	// 等待一次远端请求进入后释放，验证全部并发调用方共享同一结果。
	ticker := time.NewTicker(5 * time.Millisecond)
	for infoCalls.Load() == 0 {
		<-ticker.C
	}
	ticker.Stop()
	close(gate)
	wg.Wait()

	if infoCalls.Load() != 1 {
		t.Fatalf("infoCalls = %d, want 1", infoCalls.Load())
	}
	for i, got := range results {
		if got != "SharedBot" {
			t.Fatalf("caller %d got %q, want SharedBot", i, got)
		}
	}
}
