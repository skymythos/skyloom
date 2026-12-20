package application

import (
	"context"
	"net/url"
	"testing"
	"time"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	customconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/customconnectortest"
)

type profileOAuthExchanger struct{}

func (profileOAuthExchanger) Exchange(context.Context, customconnector.Connector, string, string, string, string) (customconnector.TokenGrant, error) {
	return customconnector.TokenGrant{AccessToken: "carol-token-value", RefreshToken: "fixture-refresh"}, nil
}
func (profileOAuthExchanger) Refresh(context.Context, customconnector.Connector, string, string, string) (customconnector.TokenGrant, error) {
	return customconnector.TokenGrant{}, customconnector.ErrProvider
}

// 使用正常配置、授权跳转、回调与加密存储，仅 OAuth 供应商是本地替身。
func profileOAuthConnectors(t *testing.T, p identity.Principal) customconnector.Service {
	t.Helper()
	keys, err := llmgateway.NewAESKeyProvider("fixture-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := customconnector.New(customconnector.Config{Repository: customconnectortest.NewMemoryRepository(), Cipher: keys, Exchanger: profileOAuthExchanger{}, PublicBaseURL: "https://console.example", Now: func() time.Time { return time.Now().UTC() }})
	if err != nil {
		t.Fatal(err)
	}
	admin := p
	admin.Roles = []identity.Role{identity.RoleSystemAdmin}
	secret := "fixture-client-secret"
	for _, item := range []struct{ id, env string }{{"conn-carol", "JIRA_TOKEN"}, {"conn-carol-next", "ALT_JIRA_TOKEN"}} {
		if _, err := service.Save(t.Context(), admin, customconnector.SaveRequest{Connector: customconnector.Connector{ID: item.id, WorkspaceID: "ws", Name: item.id, EnvironmentName: item.env, Exposed: true, AuthorizationURL: "https://auth.example/authorize", TokenURL: "https://auth.example/token", ClientID: "fixture", Scopes: []string{"read"}}, ClientSecret: &secret}); err != nil {
			t.Fatal(err)
		}
		redirect, err := service.Begin(t.Context(), p, customconnector.BeginRequest{WorkspaceID: "ws", ConnectorID: item.id, ReturnTo: "/w/ws/connectors"})
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(redirect.URL)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.Finish(t.Context(), customconnector.OAuthCallback{State: parsed.Query().Get("state"), Code: "fixture-code"}); err != nil {
			t.Fatal(err)
		}
	}
	return service
}
