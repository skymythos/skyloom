package application

import (
	"encoding/base64"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/projectide"
)

// smokeOptions 返回启动冒烟测试的配置：全部监听地址使用 127.0.0.1 的随机端口，Sandbox 命名空间与假工厂的检查一致。
func smokeOptions(t *testing.T) *Options {
	t.Helper()
	opts := layerTestOptions(t)
	opts.RunnerImage, opts.DevelopmentEnvironmentImage = executionTestRunnerImage, executionTestDevelopmentImage
	opts.SandboxNamespace, opts.SandboxInstallationID = "fusion", "fusion-local"
	opts.Address, opts.WebhookAddress, opts.GitProxyAddress = "127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0"
	opts.SandboxGatewayURL = "https://sandbox.example.test"
	return opts
}

// setSmokeEnvironment 配置通用装配测试；关闭后台原生记忆循环，专属引擎测试自行启用。
func setSmokeEnvironment(t *testing.T) {
	t.Helper()
	setLayerEnvironment(t)
	t.Setenv("FUSION_MEMORY_ENABLED", "false")
	t.Setenv("FUSION_SANDBOX_TOKEN_KEY", executionTestTokenKey)
	t.Setenv("FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN", "")
	t.Setenv("FUSION_SANDBOX_ACCESS_KEY", base64.RawURLEncoding.EncodeToString([]byte(executionTestTokenKey)))
	t.Setenv("FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN", "resolver-token")
	t.Setenv("FUSION_PUBLIC_BASE_URL", "https://fusion.example.test")
	t.Setenv("FUSION_AUTOMATION_ROUTINE_PRODUCER_IMAGE", "registry.example/fusion@sha256:"+strings.Repeat("a", 64))
	configureTestManagedE2BEnv(t)
	originalApplier := integrations.InClusterApplier
	t.Cleanup(func() { integrations.InClusterApplier = originalApplier })
	integrations.InClusterApplier = func() (integrations.ClusterApplier, error) { return &fakeClusterApplier{}, nil }
}

// smokeStack 是 Serve 前四层装配的结果。
type smokeStack struct {
	life *lifecycle
	mux  *http.ServeMux
	rt   runtimeLayer
	c    collabLayer
	w    workforce
	h    httpLayer
}

// smokeRuntime 用假 Agent Sandbox 工厂装配运行时层。测试结束时关闭 lifecycle；Close 只执行一次，测试可以提前关闭。
func smokeRuntime(t *testing.T) *smokeStack {
	t.Helper()
	st := &smokeStack{life: newLifecycle(), mux: http.NewServeMux()}
	t.Cleanup(st.life.Close)
	calls := 0
	var err error
	providers := sandboxProviderModes{task: "e2b", development: "agent-sandbox"}
	if st.rt, err = assembleRuntime(st.life, smokeOptions(t), providers, false, fakeAgentSandboxFactory(t, &calls, nil)); err != nil {
		t.Fatalf("assemble runtime: %v", err)
	}
	if calls != 1 {
		t.Fatalf("Agent Sandbox factory calls = %d, want 1", calls)
	}
	return st
}

// smokeCollaboration 在运行时层之上装配协作层。
func smokeCollaboration(t *testing.T) *smokeStack {
	t.Helper()
	st := smokeRuntime(t)
	var err error
	if st.c, err = assembleCollaboration(st.life, st.rt.foundation, st.rt.services, st.rt.execution); err != nil {
		t.Fatalf("assemble collaboration: %v", err)
	}
	return st
}

// smokeWorkforce 在协作层之上装配工作力层。
func smokeWorkforce(t *testing.T) *smokeStack {
	t.Helper()
	st := smokeCollaboration(t)
	var err error
	if st.w, err = assembleWorkforce(st.mux, st.rt, st.c); err != nil {
		t.Fatalf("assemble workforce: %v", err)
	}
	return st
}

// assembleSmokeStack 按 Serve 的顺序装配运行时、协作、工作力和 HTTP 四层，Agent Sandbox 使用假工厂。
func assembleSmokeStack(t *testing.T) *smokeStack {
	t.Helper()
	setSmokeEnvironment(t)
	st := smokeWorkforce(t)
	var err error
	if st.h, err = assembleHTTP(st.life, st.mux, st.rt, st.c); err != nil {
		t.Fatalf("assemble HTTP: %v", err)
	}
	return st
}

// closeWithin 调用 life.Close，超过 limit 没有返回时让测试失败。
func closeWithin(t *testing.T, life *lifecycle, limit time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		life.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("lifecycle Close did not return within %s", limit)
	}
}

// smokeRoutes 是每个域的一条代表路由和它应匹配的注册模式。
var smokeRoutes = []struct{ method, target, pattern string }{
	{http.MethodGet, "/api/v1/console/state-events?workspaceId=workspace-a", "GET /api/v1/console/state-events"},
	{http.MethodGet, "/healthz", "GET /healthz"},
	{http.MethodGet, "/readyz", "GET /readyz"},
	{http.MethodGet, "/runtime-config.js", "GET /runtime-config.js"},
	{http.MethodPost, "/auth/login", "POST /auth/login"},
	{http.MethodGet, "/api/v1/auth/me", "/api/v1/auth/me"},
	{http.MethodGet, "/api/v1/account/onboarding-get", "/api/v1/account/onboarding-get"},
	{http.MethodPost, "/api/v1/account/onboarding-save", "/api/v1/account/onboarding-save"},
	{http.MethodGet, "/api/v1/account/onboarding-hidden-connectors?workspaceId=workspace-a", "/api/v1/account/onboarding-hidden-connectors"},
	{http.MethodGet, "/api/v1/capability/list", "/api/v1/capability/list"},
	{http.MethodGet, "/api/v1/marketplace/asset-list", "/api/v1/marketplace/asset-list"},
	{http.MethodPost, "/api/v1/marketplace/mcp-preview", "/api/v1/marketplace/mcp-preview"},
	{http.MethodPost, "/api/v1/marketplace/mcp-tool-catalog", "/api/v1/marketplace/mcp-tool-catalog"},
	{http.MethodPost, "/api/v1/marketplace/mcp-tool-policy-save", "/api/v1/marketplace/mcp-tool-policy-save"},
	{http.MethodGet, "/api/v1/flow/list", "/api/v1/flow/list"},
	{http.MethodGet, "/api/v1/cowork/flows", "/api/v1/cowork/"},
	{http.MethodGet, "/api/v1/role-im/runs", "GET /api/v1/role-im/runs"},
	{http.MethodGet, "/api/v1/role-im/identity/status", "GET /api/v1/role-im/identity/status"},
	{http.MethodGet, "/api/v1/machines/status", "/api/v1/machines/status"},
	{http.MethodGet, "/api/v1/development-environment/list", "/api/v1/development-environment/"},
	{http.MethodGet, "/api/v1/task/events", "/api/v1/task/events"},
	{http.MethodGet, "/api/v1/knowledge-quality", "GET /api/v1/knowledge-quality"},
}

func TestAssembleLayersWireEveryDomainRoute(t *testing.T) {
	st := assembleSmokeStack(t)
	defer closeWithin(t, st.life, 30*time.Second)
	if st.rt.services.memory.runtimeEnabled {
		t.Fatal("通用装配测试不应启用原生记忆后台循环")
	}
	for _, route := range smokeRoutes {
		if _, pattern := st.mux.Handler(httptest.NewRequest(route.method, route.target, nil)); pattern != route.pattern {
			t.Errorf("%s %s matched %q, want %q", route.method, route.target, pattern, route.pattern)
		}
	}
	health := httptest.NewRecorder()
	st.h.servers.console.Handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("GET /healthz through the console handler = %d", health.Code)
	}
	protected := httptest.NewRecorder()
	st.h.servers.console.Handler.ServeHTTP(protected, httptest.NewRequest(http.MethodGet, "/api/v1/capability/list", nil))
	if protected.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous GET /api/v1/capability/list = %d, want 401", protected.Code)
	}
	for _, path := range []string{"mcp-preview", "mcp-tool-catalog", "mcp-tool-policy-save"} {
		response := httptest.NewRecorder()
		st.h.servers.console.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/"+path, nil))
		if response.Code != http.StatusUnauthorized {
			t.Errorf("anonymous %s = %d, want 401", path, response.Code)
		}
	}
	requireProjectIDEChecksTheConversation(t, st)
	requireLiveWebhookSettings(t, st)
	if st.h.servers.console.Addr != "127.0.0.1:0" || st.h.servers.sandboxAccess == nil || st.h.servers.lightRAG != nil {
		t.Fatalf("servers = %+v", st.h.servers)
	}
	if st.w.employees.service == nil || st.w.groups.executor.members == nil || st.h.cowork.service == nil || st.h.cowork.service.Workers == nil {
		t.Fatalf("workforce = %+v, cowork = %+v", st.w, st.h.cowork)
	}
	for _, name := range []string{"skill-sync-scheduler"} {
		if !slices.Contains(st.life.background, name) {
			t.Errorf("background = %v, want %q", st.life.background, name)
		}
	}
}

// smokeBackground 是启动全部后台循环后必须登记的任务。
var smokeBackground = []string{
	"skill-sync-scheduler", "cowork-events-worker", "cowork-worker", "internal-git-proxy-server", "project-memory-server",
	"role-memory-contributions", "collaboration-continuations", "conversation-learning", "task-learning", "group-chat-replies", "employee-formation",
	"development-environment-lifecycle-reconciler", "memory-evidence-relay", "task-memory-contribution-relay", "http-shutdown-on-signal", "lark-controller", "role-automatic",
}

func TestStartLoopsRegisterBackgroundTasksAndStopOnClose(t *testing.T) {
	st := assembleSmokeStack(t)
	f, s, x := st.rt.foundation, st.rt.services, st.rt.execution
	sv, err := startServing(st.life, f, x, st.c, st.h.servers)
	if err != nil {
		t.Fatalf("start serving: %v", err)
	}
	t.Cleanup(sv.stop)
	if sv.ctx.Err() != nil || st.h.servers.gitProxy == nil || st.h.servers.gitProxy.Addr != "127.0.0.1:0" {
		t.Fatalf("serving ctx err = %v, git proxy = %+v", sv.ctx.Err(), st.h.servers.gitProxy)
	}
	if err = startCollaborationLoops(st.life, sv, st.h.cowork, f, s, x, st.c, st.w.employees, st.w.groups); err != nil {
		t.Fatalf("start collaboration loops: %v", err)
	}
	startPlatformLoops(st.life, sv, f, s, x, st.c, st.h.servers)
	consoleDone := make(chan error, 1)
	go func() { consoleDone <- serveConsole(st.h.servers.console, f) }()
	for _, name := range smokeBackground {
		if !slices.Contains(st.life.background, name) {
			t.Errorf("background = %v, want %q", st.life.background, name)
		}
	}
	if slices.Contains(st.life.background, "lightrag-model-bridge") {
		t.Errorf("background = %v, want no LightRAG model bridge without a token", st.life.background)
	}
	// Serve 只在收到停止信号、Console 返回之后才关闭 lifecycle。这里调用 stop 模拟信号。
	sv.stop()
	closeWithin(t, st.life, 30*time.Second)
	select {
	case err = <-consoleDone:
		if err != nil {
			t.Fatalf("serveConsole after shutdown = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("console server did not stop after the serving context ended")
	}
}

func TestCloseReturnsWhenConsoleFailsWithoutSignal(t *testing.T) {
	st := assembleSmokeStack(t)
	f, s, x := st.rt.foundation, st.rt.services, st.rt.execution
	sv, err := startServing(st.life, f, x, st.c, st.h.servers)
	if err != nil {
		t.Fatalf("start serving: %v", err)
	}
	t.Cleanup(sv.stop)
	if err = startCollaborationLoops(st.life, sv, st.h.cowork, f, s, x, st.c, st.w.employees, st.w.groups); err != nil {
		t.Fatalf("start collaboration loops: %v", err)
	}
	startPlatformLoops(st.life, sv, f, s, x, st.c, st.h.servers)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy console port: %v", err)
	}
	defer func() { _ = occupied.Close() }()
	st.h.servers.console.Addr = occupied.Addr().String()
	if err = serveConsole(st.h.servers.console, f); err == nil {
		t.Fatal("serveConsole on an occupied port = nil, want error")
	}
	// Serve 在 Console 出错后直接返回，延迟执行 life.Close；此时没有停止信号。
	closeWithin(t, st.life, 30*time.Second)
}

// requireProjectIDEChecksTheConversation 检查项目 IDE 用工作区 Agent 应用确认会话：不存在的会话返回 403。
func requireProjectIDEChecksTheConversation(t *testing.T, st *smokeStack) {
	t.Helper()
	ide, err := registerProjectIDE(st.life, http.NewServeMux(), st.rt.foundation, st.rt.execution, st.c)
	if err != nil {
		t.Fatalf("register project IDE: %v", err)
	}
	principal := identity.Principal{SubjectID: "11111111-1111-4111-8111-111111111111", WorkspaceIDs: []string{"ws1"}}
	request := httptest.NewRequest(http.MethodGet, projectide.Prefix+"workspaces/ws1/conversations/missing/status", nil)
	response := httptest.NewRecorder()
	ide.ServeHTTP(response, request.WithContext(identity.WithPrincipal(request.Context(), principal)))
	if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "会话不可用或无权访问") {
		t.Fatalf("project IDE status for a missing conversation = %d %s", response.Code, response.Body.String())
	}
}
