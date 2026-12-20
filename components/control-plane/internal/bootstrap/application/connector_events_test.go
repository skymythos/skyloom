package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	appcowork "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/cowork"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

// fixedConnectorEventLookup 是 Connector 目录端口的固定实现。
type fixedConnectorEventLookup struct {
	provider string
	enabled  bool
	err      error
}

func (f fixedConnectorEventLookup) ResolveEventConnector(context.Context, string) (string, bool, error) {
	return f.provider, f.enabled, f.err
}

// 部署配置的来源不能使用 Connector 事件前缀，否则可以冒充 provider 投递。
func TestCoworkEventSourcesReservesTheConnectorPrefix(t *testing.T) {
	t.Setenv("FUSION_AUTOMATION_EVENT_SOURCES_JSON", `{"hook":{"workspaceId":"w","source":"connector:github:github-com","type":"github.push","secret":"`+strings.Repeat("s", 32)+`"}}`)
	if _, err := appcowork.EventSources(); err == nil {
		t.Fatal("a connector event source was accepted")
	}
	t.Setenv("FUSION_AUTOMATION_EVENT_SOURCES_JSON", `{"hook":{"workspaceId":"w","source":"schedule:nightly","type":"schedule.fired","secret":"`+strings.Repeat("s", 32)+`"}}`)
	if sources, err := appcowork.EventSources(); err != nil || len(sources) != 1 {
		t.Fatalf("sources = %#v, err = %v", sources, err)
	}
}

// Connector 入口与只读 API 各自注册在自己的路径族上，并与 Cowork 入口并列。
func TestRegisterConnectorEventRoutes(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	registerConnectorEventRoutes(mux, routeStub("connector-ingress"), routeStub("connector-api"))
	requireServedBy(t, mux, http.MethodPost, "/hooks/connectors/w/github-com", "connector-ingress", false)
	requireServedBy(t, mux, http.MethodGet, "/api/v1/connector-events/catalog", "connector-api", false)
	requireServedBy(t, mux, http.MethodGet, "/api/v1/connector-events/ingress?workspaceId=w&connectorId=github-com", "connector-api", false)
	registerCoworkRoutes(mux, routeStub("cowork-ingress"), routeStub("cowork-api"))
	requireServedBy(t, mux, http.MethodPost, "/hooks/cowork/nightly", "cowork-ingress", false)
	requireServedBy(t, mux, http.MethodGet, "/api/v1/cowork/definition-list", "cowork-api", false)
}

// 根密钥缺失时 Connector 入口不可用（401），但进程仍可启动并提供其它接口。
func TestConnectorEventIngressWithoutRootSecretRejects(t *testing.T) {
	t.Parallel()
	ingress := agentsservice.ConnectorEventIngress{Connectors: fixedConnectorEventLookup{provider: "github", enabled: true}}
	request := httptest.NewRequest(http.MethodPost, "/hooks/connectors/w/github-com", strings.NewReader("{}"))
	recorder := httptest.NewRecorder()
	ingress.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/hooks/connectors/w/github-com", nil)
	recorder = httptest.NewRecorder()
	ingress.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", recorder.Code)
	}
}

// 装配层把 gitconnector.Registry 适配成事件入口的只读端口；未知 Connector 与
// 缺少 Registry 都返回不可用，而不是让 agents 直接依赖 connector/git。
func TestConnectorEventLookupAdaptsGitRegistry(t *testing.T) {
	t.Parallel()
	if provider, enabled, err := (newConnectorEventLookup(nil, nil, nil)).ResolveEventConnector(t.Context(), "github-com"); err != nil || provider != "" || enabled {
		t.Fatalf("nil registry = (%q, %v, %v)", provider, enabled, err)
	}
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys)
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if _, err := registry.Save(admin, gitconnector.SaveRequest{Connector: gitconnector.Connector{
		ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	lookup := newConnectorEventLookup(registry, nil, nil)
	if provider, enabled, err := lookup.ResolveEventConnector(t.Context(), "github-com"); err != nil || provider != "github" || !enabled {
		t.Fatalf("ResolveEventConnector() = (%q, %v, %v)", provider, enabled, err)
	}
	if provider, enabled, err := lookup.ResolveEventConnector(t.Context(), "missing"); err != nil || provider != "" || enabled {
		t.Fatalf("unknown = (%q, %v, %v)", provider, enabled, err)
	}
}
