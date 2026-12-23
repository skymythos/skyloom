package application

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	trackerconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/trackerconnectortest"
	httptrackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/trackerconnector"
)

// trackerOAuthSettings 的解析顺序：显式覆盖优先，其次 public base + 固定
// callback 路径；两者都缺省时为空（OAuth 降级为 503，但不阻塞启动）。
func TestTrackerOAuthSettings(t *testing.T) {
	t.Setenv("FUSION_PUBLIC_BASE_URL", "")
	t.Setenv(trackerOAuthRedirectEnv, "")
	if settings := trackerOAuthSettings(); settings.RedirectURI != "" {
		t.Fatalf("unconfigured redirect URI = %q", settings.RedirectURI)
	}
	t.Setenv("FUSION_PUBLIC_BASE_URL", "  https://fusion.example/ ")
	settings := trackerOAuthSettings()
	if settings.RedirectURI != "https://fusion.example/api/v1/tracker-connectors/oauth/callback" {
		t.Fatalf("public base redirect URI = %q", settings.RedirectURI)
	}
	if settings.AuthorizeURL != "" || settings.TokenURL != "" {
		t.Fatalf("deployment settings should let domain defaults fill endpoints: %#v", settings)
	}
	t.Setenv(trackerOAuthRedirectEnv, " https://oauth.example/callback ")
	if settings = trackerOAuthSettings(); settings.RedirectURI != "https://oauth.example/callback" {
		t.Fatalf("override redirect URI = %q", settings.RedirectURI)
	}
}

// seedJiraOAuthRegistry 建立一个内存 tracker 服务，写入 jira connector 与
// OAuth app 配置，供授权/降级断言复用。
func seedJiraOAuthRegistry(t *testing.T, resolvers ...func(context.Context) (string, error)) *trackerconnector.Registry {
	t.Helper()
	registry := trackerconnector.NewService(trackerconnectortest.NewMemoryRepository(), testKeyProvider(t), trackerOAuthServiceOption(resolvers...))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if _, err := registry.Save(admin, trackerconnector.SaveRequest{Connector: trackerconnector.Connector{
		ID: "jira-acme", Name: "Acme Jira", Provider: trackerconnector.ProviderJira, BaseURL: "https://acme.atlassian.net", Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SaveOAuthConfig(admin, trackerconnector.SaveOAuthConfigRequest{
		ConnectorID: "jira-acme", ClientID: "client-1", ClientSecret: "secret-1",
	}); err != nil {
		t.Fatal(err)
	}
	return registry
}

// trackerOAuthServiceOption 把部署的 redirect URI 注入域服务：授权 URL 必须带上
// 该 redirect_uri；public base 缺失时 Begin 返回 ErrUnavailable（HTTP 503）。
func TestTrackerOAuthSettingsDriveAuthorizationURL(t *testing.T) {
	t.Setenv("FUSION_PUBLIC_BASE_URL", "https://fusion.example")
	t.Setenv(trackerOAuthRedirectEnv, "")
	registry := seedJiraOAuthRegistry(t)
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}})
	begin, err := registry.BeginAuthorization(member, "jira-acme", "w", "/connectors/jira")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(begin.AuthorizationURL)
	if err != nil || parsed.Query().Get("redirect_uri") != "https://fusion.example/api/v1/tracker-connectors/oauth/callback" {
		t.Fatalf("authorization URL = %q, err = %v", begin.AuthorizationURL, err)
	}

	t.Setenv("FUSION_PUBLIC_BASE_URL", "")
	unconfigured := seedJiraOAuthRegistry(t)
	if _, err := unconfigured.BeginAuthorization(member, "jira-acme", "w", ""); !errors.Is(err, trackerconnector.ErrUnavailable) {
		t.Fatalf("unconfigured BeginAuthorization() error = %v", err)
	}
}

func TestTrackerOAuthUsesCurrentPlatformAddress(t *testing.T) {
	t.Setenv(trackerOAuthRedirectEnv, "https://stale.example/callback")
	base := "https://old.example"
	registry := seedJiraOAuthRegistry(t, func(context.Context) (string, error) { return base, nil })
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}})
	for _, address := range []string{"https://old.example", "https://new.example"} {
		base = address
		begin, err := registry.BeginAuthorization(member, "jira-acme", "w", "")
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(begin.AuthorizationURL)
		if err != nil || parsed.Query().Get("redirect_uri") != address+httptrackerconnector.OAuthCallbackPath {
			t.Fatalf("redirect=%q err=%v", begin.AuthorizationURL, err)
		}
	}
}

// 公开 callback 必须注册在认证中间件之外（Atlassian 浏览器跳转不带会话），
// 成员/管理员路径仍然经过中间件。
func TestRegisterTrackerConnectorRoutesKeepsCallbackPublic(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	deny := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("X-Auth", "denied")
			writer.WriteHeader(http.StatusUnauthorized)
		})
	}
	registerTrackerConnectorRoutes(mux, httptrackerconnector.New(httptrackerconnector.Config{}), deny)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, httptrackerconnector.OAuthCallbackPath+"?state="+strings.Repeat("s", 32), nil))
	if recorder.Code != http.StatusServiceUnavailable || recorder.Header().Get("X-Auth") != "" {
		t.Fatalf("callback status = %d auth header = %q", recorder.Code, recorder.Header().Get("X-Auth"))
	}
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, httptrackerconnector.OAuthCallbackPath, nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST callback = %d", recorder.Code)
	}
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/tracker-connectors/available", nil))
	if recorder.Code != http.StatusUnauthorized || recorder.Header().Get("X-Auth") != "denied" {
		t.Fatalf("member route = %d auth header = %q", recorder.Code, recorder.Header().Get("X-Auth"))
	}
}
