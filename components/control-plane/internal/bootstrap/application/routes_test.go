package application

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

// routeStub 是测试用的 handler：返回 204，并在响应头中写出自己的名字。
func routeStub(name string) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("X-Handler", name)
		writer.WriteHeader(http.StatusNoContent)
	})
}

// markWrapped 是测试用的中间件：在响应头中标记请求经过了它。
func markWrapped(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Wrapped", "yes")
		next.ServeHTTP(writer, request)
	})
}

// serveRoute 向 mux 发送一个请求并返回响应。
func serveRoute(mux *http.ServeMux, method, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder
}

// requireServedBy 断言请求到达名为 name 的 handler，并且是否经过中间件与 wrapped 一致。
func requireServedBy(t *testing.T, mux *http.ServeMux, method, target, name string, wrapped bool) {
	t.Helper()
	got := serveRoute(mux, method, target)
	if got.Code == http.StatusNotFound || got.Header().Get("X-Handler") != name {
		t.Fatalf("%s %s: status=%d handler=%q, want handler %q", method, target, got.Code, got.Header().Get("X-Handler"), name)
	}
	if (got.Header().Get("X-Wrapped") == "yes") != wrapped {
		t.Fatalf("%s %s: wrapped=%q, want %v", method, target, got.Header().Get("X-Wrapped"), wrapped)
	}
}

// requireRegistered 只检查路由已注册，不调用 handler；用于 handler 依赖真实服务的路由。
func requireRegistered(t *testing.T, mux *http.ServeMux, method, target string) {
	t.Helper()
	if _, pattern := mux.Handler(httptest.NewRequest(method, target, nil)); pattern == "" {
		t.Fatalf("%s %s is not registered", method, target)
	}
}

// requireNotRegistered 检查路由没有注册。
func requireNotRegistered(t *testing.T, mux *http.ServeMux, method, target string) {
	t.Helper()
	if _, pattern := mux.Handler(httptest.NewRequest(method, target, nil)); pattern != "" {
		t.Fatalf("%s %s is registered as %q, want no route", method, target, pattern)
	}
}

type routeCase struct{ method, target string }

func requireAllServedBy(t *testing.T, mux *http.ServeMux, routes []routeCase, name string, wrapped bool) {
	t.Helper()
	for _, route := range routes {
		requireServedBy(t, mux, route.method, route.target, name, wrapped)
	}
}

func TestHandleEachWrappedCallsMiddlewareOncePerPattern(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	calls := 0
	wrap := func(next http.Handler) http.Handler {
		calls++
		return markWrapped(next)
	}
	handleEachWrapped(mux, []string{"GET /a", "POST /b"}, wrap, routeStub("paths"))
	if calls != 2 {
		t.Fatalf("middleware calls = %d, want 2", calls)
	}
	requireServedBy(t, mux, http.MethodGet, "/a", "paths", true)
	requireServedBy(t, mux, http.MethodPost, "/b", "paths", true)
}

func TestRegisterRoleIMRoutesWrapsCommandsAndRuns(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerRoleIMRoutes(mux, routeStub("led"), routeStub("runs"), markWrapped)
	requireAllServedBy(t, mux, []routeCase{
		{http.MethodPost, "/api/v1/role-im/participations"}, {http.MethodPost, "/api/v1/role-im/profiles"},
		{http.MethodGet, "/api/v1/role-im/profiles"},
	}, "led", true)
	requireAllServedBy(t, mux, []routeCase{
		{http.MethodGet, "/api/v1/role-im/runs"}, {http.MethodPost, "/api/v1/role-im/runs/control"},
	}, "runs", true)
}

func TestRegisterCoworkDomainRoutes(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerCoworkRoutes(mux, routeStub("ingress"), routeStub("cowork"))
	requireServedBy(t, mux, http.MethodPost, "/hooks/cowork/github", "ingress", false)
	requireServedBy(t, mux, http.MethodGet, "/api/v1/cowork/flows", "cowork", false)
	// 已退役的助手接口不再注册。
	for _, path := range []string{"/api/v1/agent-cowork/list", "/api/v1/agent-cowork-memory/list", "/api/v1/agent-cowork-governance/usage", "/api/v1/agent-cowork-routine/list"} {
		if got := serveRoute(mux, http.MethodGet, path); got.Code != http.StatusNotFound {
			t.Fatalf("%s status=%d", path, got.Code)
		}
	}
}

func stubHandlerFunc(name string) http.HandlerFunc { return routeStub(name).ServeHTTP }

func TestRegisterAuthRoutesSkipsMissingOptionalHandlers(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerAuthRoutes(mux, authRoutes{customConnectorCallback: stubHandlerFunc("custom"), login: routeStub("login"), logout: routeStub("logout")})
	for _, route := range []routeCase{
		{http.MethodGet, "/auth/enterprise/organizations"}, {http.MethodGet, "/auth/enterprise/providers"},
		{http.MethodGet, "/auth/enterprise/lark"}, {http.MethodGet, "/auth/enterprise/lark/callback"},
		{http.MethodPost, "/auth/enterprise/login-challenges"}, {http.MethodPost, "/auth/enterprise/login-challenges/c1/status"},
		{http.MethodPost, "/auth/enterprise/login-challenges/c1/complete"}, {http.MethodPost, "/auth/enterprise/login-challenges/c1/cancel"},
	} {
		requireRegistered(t, mux, route.method, route.target)
	}
	requireServedBy(t, mux, http.MethodGet, "/auth/custom-connectors/callback", "custom", false)
	requireServedBy(t, mux, http.MethodPost, "/auth/login", "login", false)
	requireServedBy(t, mux, http.MethodPost, "/auth/logout", "logout", false)
	for _, provider := range []string{"lark", "feishu", "slack"} {
		requireNotRegistered(t, mux, http.MethodGet, "/auth/enterprise/"+provider+"/content/callback")
	}
	requireNotRegistered(t, mux, http.MethodPost, "/auth/im-bots/lark/conn/callback")
	requireNotRegistered(t, mux, http.MethodGet, "/auth/invitations/token")
	requireNotRegistered(t, mux, http.MethodGet, "/auth/identity-link")
	requireNotRegistered(t, mux, http.MethodPost, "/auth/identity-link/begin")
	requireNotRegistered(t, mux, http.MethodPost, "/auth/identity-link/unbind")
}

func TestRegisterAuthRoutesAddsOptionalHandlers(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerAuthRoutes(mux, authRoutes{
		customConnectorCallback: stubHandlerFunc("custom"),
		login:                   routeStub("login"), logout: routeStub("logout"), invitations: routeStub("invitations"),
	})
	requireServedBy(t, mux, http.MethodGet, "/auth/invitations/token", "invitations", false)
	requireServedBy(t, mux, http.MethodPost, "/auth/invitations/token/accept", "invitations", false)
}

func TestRegisterSetupRoutesOnlyWithHandler(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerSetupRoutes(mux, nil)
	requireNotRegistered(t, mux, http.MethodGet, "/auth/setup")
	registerSetupRoutes(mux, routeStub("setup"))
	requireServedBy(t, mux, http.MethodGet, "/auth/setup", "setup", false)
	requireServedBy(t, mux, http.MethodPost, "/auth/setup", "setup", false)
}

func TestRegisterIdentityAndSkillRoutes(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerSystemSkillRoutes(mux, routeStub("skill"))
	registerIdentityRoutes(mux, routeStub("identity"))
	requireServedBy(t, mux, http.MethodGet, "/api/v1/skill/system-settings-get", "skill", false)
	requireServedBy(t, mux, http.MethodPost, "/api/v1/skill/system-settings-save", "skill", false)
	requireServedBy(t, mux, http.MethodGet, "/api/v1/account/onboarding-get", "identity", false)
	requireServedBy(t, mux, http.MethodPost, "/api/v1/account/onboarding-save", "identity", false)
	requireServedBy(t, mux, http.MethodGet, "/api/v1/account/onboarding-hidden-connectors?workspaceId=workspace-a", "identity", false)
	for _, target := range []string{"/api/v1/auth/me", "/api/v1/team/delete-user", "/api/v1/workspace-access/invitation-revoke", "/api/v1/requirement-source/list-available"} {
		requireServedBy(t, mux, http.MethodPost, target, "identity", false)
	}
}

type stubConversationRepository struct{ conversation.Repository }

type stubDocumentSyncRepository struct{ documentsync.Repository }

func TestRegisterLarkRoutesNeedRepositories(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerLarkChatBindingRoutes(mux, larkChannelHTTP{}, markWrapped)
	registerDocumentSyncRoutes(mux, documentSyncHTTP{}, markWrapped)
	requireNotRegistered(t, mux, http.MethodPost, "/api/v1/lark/chat-binding-save")
	requireNotRegistered(t, mux, http.MethodGet, "/api/v1/lark/document-root-list")

	registerLarkChatBindingRoutes(mux, larkChannelHTTP{repository: stubConversationRepository{}}, markWrapped)
	registerDocumentSyncRoutes(mux, documentSyncHTTP{Repository: stubDocumentSyncRepository{}}, markWrapped)
	for _, route := range []routeCase{
		{http.MethodPost, "/api/v1/lark/chat-binding-save"}, {http.MethodGet, "/api/v1/lark/chat-binding-list"},
		{http.MethodGet, "/api/v1/lark/delivery-target-list"},
		{http.MethodPost, "/api/v1/lark/chat-binding-delete"}, {http.MethodGet, "/api/v1/lark/document-root-list"},
		{http.MethodPost, "/api/v1/lark/document-root-create"}, {http.MethodPost, "/api/v1/lark/document-root-sync"},
		{http.MethodPost, "/api/v1/lark/document-root-set-paused"},
	} {
		requireRegistered(t, mux, route.method, route.target)
	}
}

func TestRegisterInternalRoutesSkipsMissingHandlers(t *testing.T) {
	t.Parallel()
	empty := http.NewServeMux()
	registerInternalRoutes(empty, internalRoutes{})
	requireNotRegistered(t, empty, http.MethodGet, "/internal/capabilities/pkg")
	requireNotRegistered(t, empty, http.MethodPost, "/internal/v1/platform-cli/knowledge/recall")
	requireNotRegistered(t, empty, http.MethodGet, "/internal/enterprise-docs/doc")

	mux := http.NewServeMux()
	registerInternalRoutes(mux, internalRoutes{
		capabilities: routeStub("capabilities"), platformCLI: routeStub("platform-cli"), enterpriseDocs: routeStub("docs"),
	})
	requireServedBy(t, mux, http.MethodGet, "/internal/capabilities/pkg", "capabilities", false)
	requireServedBy(t, mux, http.MethodPost, "/internal/v1/platform-cli/knowledge/recall", "platform-cli", false)
	requireServedBy(t, mux, http.MethodPost, "/internal/v1/platform-cli/tasks/list", "platform-cli", false)
	requireServedBy(t, mux, http.MethodPost, "/internal/v1/platform-cli/projects/lookup", "platform-cli", false)
	requireServedBy(t, mux, http.MethodGet, "/internal/enterprise-docs/doc", "docs", false)
}

type stubTerminals struct {
	err         error
	environment string
}

func (s *stubTerminals) TerminalProxy(_ context.Context, _ identity.Principal, environmentID string) (http.Handler, error) {
	s.environment = environmentID
	if s.err != nil {
		return nil, s.err
	}
	return routeStub("terminal"), nil
}

// withTestPrincipal 是测试用的认证中间件：请求头 X-Workspace 存在时写入能访问该工作区的 Principal。
func withTestPrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if workspace := request.Header.Get("X-Workspace"); workspace != "" {
			request = request.WithContext(identity.WithPrincipal(request.Context(), identity.Principal{SubjectID: "u1", WorkspaceIDs: []string{workspace}}))
		}
		next.ServeHTTP(writer, request)
	})
}

func serveTerminal(mux *http.ServeMux, workspace string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/ws-1/development-environments/env-1/terminal/ws", nil)
	if workspace != "" {
		request.Header.Set("X-Workspace", workspace)
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

func TestRegisterDevelopmentTerminalRouteChecksWorkspaceAccess(t *testing.T) {
	t.Parallel()
	terminals := &stubTerminals{}
	mux := http.NewServeMux()
	registerDevelopmentTerminalRoute(mux, terminals, withTestPrincipal)
	if got := serveTerminal(mux, ""); got.Code != http.StatusForbidden {
		t.Fatalf("anonymous status = %d, want 403", got.Code)
	}
	if got := serveTerminal(mux, "ws-other"); got.Code != http.StatusForbidden {
		t.Fatalf("other workspace status = %d, want 403", got.Code)
	}
	if got := serveTerminal(mux, "ws-1"); got.Code != http.StatusNoContent || got.Header().Get("X-Handler") != "terminal" || terminals.environment != "env-1" {
		t.Fatalf("member status=%d handler=%q environment=%q", got.Code, got.Header().Get("X-Handler"), terminals.environment)
	}
	terminals.err = errors.New("environment stopped")
	got := serveTerminal(mux, "ws-1")
	if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "environment stopped") {
		t.Fatalf("proxy failure status=%d body=%q", got.Code, got.Body.String())
	}
}

func TestRegisterRuntimeEventAndConsoleRoutes(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerRuntimeAdminRoutes(mux, routeStub("runtime"))
	registerEventRoutes(mux, routeStub("task-events"), routeStub("chat-events"))
	registerConsoleRoutes(mux, http.HandlerFunc(healthzHandler), routeStub("ready"), routeStub("config"), routeStub("console"))
	registerProjectIDERoutes(mux, "/ide/", "/ide-embedded/", routeStub("ide"), routeStub("embedded"))
	for _, target := range []string{"/api/v1/development-environment/start", "/api/v1/serverless/list", "/api/v1/agent-runtime/get", "/api/v1/sandbox-access/open"} {
		requireServedBy(t, mux, http.MethodPost, target, "runtime", false)
	}
	requireServedBy(t, mux, http.MethodGet, "/api/v1/task/events", "task-events", false)
	requireServedBy(t, mux, http.MethodGet, "/api/v1/chat/events", "chat-events", false)
	requireServedBy(t, mux, http.MethodGet, "/readyz", "ready", false)
	requireServedBy(t, mux, http.MethodGet, "/runtime-config.js", "config", false)
	requireServedBy(t, mux, http.MethodGet, "/workspaces", "console", false)
	requireServedBy(t, mux, http.MethodGet, "/ide/p1", "ide", false)
	requireServedBy(t, mux, http.MethodGet, "/ide-embedded/p1", "embedded", false)
	health := serveRoute(mux, http.MethodGet, "/healthz")
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"ok"`) {
		t.Fatalf("healthz status=%d body=%q", health.Code, health.Body.String())
	}
}

func TestRegisterWorkflowAndKnowledgeQualityRoutes(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerWorkflowRoutes(mux, routeStub("workflow"))
	registerKnowledgeQualityRoutes(mux, routeStub("quality"))
	for _, target := range []string{"/api/v1/flow/list", "/api/v1/flow/worknode-extract", "/api/v1/worknode/move-tag", "/api/v1/worknode/design-apply-changes"} {
		requireServedBy(t, mux, http.MethodPost, target, "workflow", false)
	}
	requireAllServedBy(t, mux, []routeCase{
		{http.MethodGet, "/api/v1/knowledge-quality"}, {http.MethodGet, "/api/v1/knowledge-quality/policy"},
		{http.MethodPost, "/api/v1/knowledge-quality/policy"}, {http.MethodPost, "/api/v1/knowledge-quality/evaluate"},
	}, "quality", false)
}
