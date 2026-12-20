package customconnector_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	customconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/customconnectortest"
)

func TestOAuthAuthorizationPersistsOnlyEncryptedCredentialAndResolvesEnvironment(t *testing.T) {
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	repository := customconnectortest.NewMemoryRepository()
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	exchanger := &fakeExchanger{grant: customconnector.TokenGrant{AccessToken: "never-store-plaintext", RefreshToken: "refresh-secret", TokenType: "Bearer", Scopes: []string{"read"}, ExpiresAt: new(now.Add(time.Hour))}}
	service, err := customconnector.New(customconnector.Config{Repository: repository, Cipher: keys, Exchanger: exchanger, PublicBaseURL: "https://console.example", Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}}
	member := identity.Principal{SubjectID: "user-a", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"workspace-a"}}
	clientSecret := "oauth-client-secret"
	connector, err := service.Save(t.Context(), admin, customconnector.SaveRequest{Connector: customconnector.Connector{ID: "internal-sso", WorkspaceID: "workspace-a", Name: "Internal SSO", Description: "Internal OAuth", EnvironmentName: "INTERNAL_SSO_TOKEN", AuthorizationURL: "https://auth.example/authorize", TokenURL: "https://auth.example/token", ClientID: "client-a", Scopes: []string{"read"}, Exposed: true}, ClientSecret: &clientSecret})
	if err != nil {
		t.Fatal(err)
	}
	if !connector.SecretConfigured || strings.Contains(repository.RawConnectorCiphertext("workspace-a", "internal-sso"), clientSecret) {
		t.Fatal("client secret was not encrypted at rest")
	}

	redirect, err := service.Begin(identity.WithPrincipal(t.Context(), member), member, customconnector.BeginRequest{WorkspaceID: "workspace-a", ConnectorID: "internal-sso", ReturnTo: "/w/workspace-a/connectors"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(redirect.URL)
	if parsed.Query().Get("state") == "" || parsed.Query().Get("code_challenge") == "" || parsed.Query().Get("redirect_uri") != "https://console.example/auth/custom-connectors/callback" {
		t.Fatalf("invalid authorization redirect: %s", redirect.URL)
	}
	state := parsed.Query().Get("state")
	outcome, err := service.Finish(t.Context(), customconnector.OAuthCallback{State: state, Code: "provider-code"})
	if err != nil {
		t.Fatal(err)
	}
	if outcome.ReturnTo != "/w/workspace-a/connectors" || exchanger.code != "provider-code" || exchanger.clientSecret != clientSecret {
		t.Fatalf("unexpected callback outcome: %#v exchanger=%#v", outcome, exchanger)
	}
	if strings.Contains(repository.RawAuthorizationCiphertext("user-a", "workspace-a", "internal-sso"), "never-store-plaintext") {
		t.Fatal("access token was stored in plaintext")
	}
	if _, err = service.Finish(t.Context(), customconnector.OAuthCallback{State: state, Code: "replay"}); !errors.Is(err, customconnector.ErrAuthorization) {
		t.Fatalf("replayed state error = %v", err)
	}

	_, material, err := service.ResolveSelected(identity.WithPrincipal(t.Context(), member), "user-a", "workspace-a", "internal-sso")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(material["INTERNAL_SSO_TOKEN"]); got != "never-store-plaintext" {
		t.Fatalf("resolved secret = %q", got)
	}
}

func TestOAuthAddressChangePreservesInFlightRedirect(t *testing.T) {
	base := "https://old.example"
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	exchanger := &fakeExchanger{grant: customconnector.TokenGrant{AccessToken: "token"}}
	service, err := customconnector.New(customconnector.Config{Repository: customconnectortest.NewMemoryRepository(), Cipher: keys, Exchanger: exchanger, ResolvePublicBaseURL: func(context.Context) (string, error) { return base, nil }})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}}
	member := identity.Principal{SubjectID: "user-a", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"workspace-a"}}
	secret := "secret"
	_, err = service.Save(t.Context(), admin, customconnector.SaveRequest{Connector: customconnector.Connector{ID: "internal-sso", WorkspaceID: "workspace-a", Name: "Internal", EnvironmentName: "INTERNAL_TOKEN", AuthorizationURL: "https://auth.example/authorize", TokenURL: "https://auth.example/token", ClientID: "client", Scopes: []string{"read"}, Exposed: true}, ClientSecret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := service.Begin(t.Context(), member, customconnector.BeginRequest{WorkspaceID: "workspace-a", ConnectorID: "internal-sso", ReturnTo: "/"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(redirect.URL)
	if err != nil {
		t.Fatal(err)
	}
	base = "https://new.example"
	if _, err = service.Finish(t.Context(), customconnector.OAuthCallback{State: parsed.Query().Get("state"), Code: "code"}); err != nil {
		t.Fatal(err)
	}
	if exchanger.redirectURI != "https://old.example/auth/custom-connectors/callback" {
		t.Fatalf("exchange redirect = %q", exchanger.redirectURI)
	}
	connectors, err := service.List(t.Context(), member, "workspace-a")
	if err != nil || len(connectors) != 1 || connectors[0].CallbackURL != "https://new.example/auth/custom-connectors/callback" {
		t.Fatalf("connectors = %#v, %v", connectors, err)
	}
}

func TestAuthorizationStatusAndRevokeKeepAuditRevisionWithoutSecret(t *testing.T) {
	service, repository, member := authorizedFixture(t)
	values, err := service.Status(t.Context(), member, "workspace-a")
	if err != nil || len(values) != 1 || !values[0].Configured || values[0].Revision != 1 {
		t.Fatalf("status = %#v err=%v", values, err)
	}
	revoked, err := service.Revoke(t.Context(), member, "workspace-a", "internal-sso", 1)
	if err != nil {
		t.Fatal(err)
	}
	if revoked.Configured || revoked.Revision != 2 || repository.RawAuthorizationCiphertext("user-a", "workspace-a", "internal-sso") != "" {
		t.Fatalf("revoked = %#v", revoked)
	}
	_, material, err := service.ResolveSelected(identity.WithPrincipal(t.Context(), member), "user-a", "workspace-a", "internal-sso")
	if !errors.Is(err, customconnector.ErrAuthorization) || len(material) != 0 {
		t.Fatalf("material after revoke = %#v err=%v", material, err)
	}
	values, _ = service.Status(t.Context(), member, "workspace-a")
	if len(values) != 1 || values[0].Configured || values[0].Revision != 2 || values[0].UpdatedAt == nil {
		t.Fatalf("audit status = %#v", values)
	}
}

func TestRejectsUnsafeEnvironmentAndOAuthEndpoints(t *testing.T) {
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	service, _ := customconnector.New(customconnector.Config{Repository: customconnectortest.NewMemoryRepository(), Cipher: keys, Exchanger: &fakeExchanger{}, PublicBaseURL: "https://console.example"})
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}}
	secret := "secret"
	base := customconnector.Connector{ID: "internal-sso", WorkspaceID: "workspace-a", Name: "Internal", EnvironmentName: "NORMAL_VALUE", AuthorizationURL: "https://auth.example/authorize", TokenURL: "https://auth.example/token", ClientID: "client", Scopes: []string{"read"}, Exposed: true}
	for name, mutate := range map[string]func(*customconnector.Connector){
		"reserved environment":   func(value *customconnector.Connector) { value.EnvironmentName = "FUSION_RUNNER_TOKEN" },
		"insecure authorization": func(value *customconnector.Connector) { value.AuthorizationURL = "http://auth.example/authorize" },
		"credentialed token URL": func(value *customconnector.Connector) { value.TokenURL = "https://user:pass@auth.example/token" },
		"secret in authorization URL": func(value *customconnector.Connector) {
			value.AuthorizationURL = "https://auth.example/authorize?access_token=plaintext"
		},
		"query on token URL": func(value *customconnector.Connector) { value.TokenURL = "https://auth.example/token?tenant=a" },
	} {
		t.Run(name, func(t *testing.T) {
			value := base
			mutate(&value)
			if _, err := service.Save(t.Context(), admin, customconnector.SaveRequest{Connector: value, ClientSecret: &secret}); !errors.Is(err, customconnector.ErrInvalid) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func authorizedFixture(t *testing.T) (customconnector.Service, *customconnectortest.MemoryRepository, identity.Principal) {
	t.Helper()
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	repository := customconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	service, _ := customconnector.New(customconnector.Config{Repository: repository, Cipher: keys, Exchanger: &fakeExchanger{grant: customconnector.TokenGrant{AccessToken: "token", ExpiresAt: new(now.Add(time.Hour))}}, PublicBaseURL: "https://console.example", Now: func() time.Time { return now }})
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}}
	member := identity.Principal{SubjectID: "user-a", Roles: []identity.Role{identity.RoleWorkspaceMember}, WorkspaceIDs: []string{"workspace-a"}}
	secret := "client-secret"
	_, _ = service.Save(t.Context(), admin, customconnector.SaveRequest{Connector: customconnector.Connector{ID: "internal-sso", WorkspaceID: "workspace-a", Name: "Internal", EnvironmentName: "INTERNAL_TOKEN", AuthorizationURL: "https://auth.example/authorize", TokenURL: "https://auth.example/token", ClientID: "client", Scopes: []string{"read"}, Exposed: true}, ClientSecret: &secret})
	redirect, _ := service.Begin(identity.WithPrincipal(t.Context(), member), member, customconnector.BeginRequest{WorkspaceID: "workspace-a", ConnectorID: "internal-sso", ReturnTo: "/w/workspace-a/connectors"})
	parsed, _ := url.Parse(redirect.URL)
	_, _ = service.Finish(t.Context(), customconnector.OAuthCallback{State: parsed.Query().Get("state"), Code: "code"})
	return service, repository, member
}

type fakeExchanger struct {
	grant                        customconnector.TokenGrant
	refreshCalls                 int
	code, verifier, clientSecret string
	redirectURI                  string
}

func (f *fakeExchanger) Exchange(_ context.Context, _ customconnector.Connector, clientSecret, code, verifier, redirectURI string) (customconnector.TokenGrant, error) {
	f.clientSecret, f.code, f.verifier, f.redirectURI = clientSecret, code, verifier, redirectURI
	return f.grant, nil
}
func (f *fakeExchanger) Refresh(context.Context, customconnector.Connector, string, string, string) (customconnector.TokenGrant, error) {
	f.refreshCalls++
	return f.grant, nil
}
func TestSelectedConnectionUsesOwnerGrantAndCurrentConfiguration(t *testing.T) {
	service, repository, owner := authorizedFixture(t)
	ctx := identity.WithPrincipal(t.Context(), owner)
	selected, material, err := service.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso")
	if err != nil || selected.ID != "internal-sso" || selected.Revision != 1 || selected.AuthorizationRevision != 1 || string(material["INTERNAL_TOKEN"]) != "token" {
		t.Fatalf("selected projection: %+v %v", selected, err)
	}
	other := owner
	other.SubjectID = "user-b"
	if _, _, err = service.ResolveSelected(identity.WithPrincipal(t.Context(), other), owner.SubjectID, "workspace-a", "internal-sso"); !errors.Is(err, customconnector.ErrForbidden) {
		t.Fatalf("foreign principal: %v", err)
	}
	if _, _, err = service.ResolveSelected(identity.WithPrincipal(t.Context(), other), other.SubjectID, "workspace-a", "internal-sso"); !errors.Is(err, customconnector.ErrNotFound) {
		t.Fatalf("foreign grant: %v", err)
	}
	if _, _, err = service.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "unselected"); !errors.Is(err, customconnector.ErrNotFound) {
		t.Fatalf("unselected grant: %v", err)
	}
	if strings.Contains(repository.RawAuthorizationCiphertext(owner.SubjectID, "workspace-a", "internal-sso"), "token") {
		t.Fatal("token persisted in clear")
	}
	if _, err = service.Revoke(ctx, owner, "workspace-a", "internal-sso", 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso"); !errors.Is(err, customconnector.ErrAuthorization) {
		t.Fatalf("revoked grant: %v", err)
	}
}

func TestPublicBaseURLAllowsHTTPOnlyOnLoopback(t *testing.T) {
	cases := map[string]bool{
		"https://console.example":      true,
		"http://localhost:18080":       true,
		"http://127.0.0.1:18080":       true,
		"http://[::1]:18080":           true,
		"http://console.example":       false,
		"http://localhost.example":     false,
		"ftp://localhost":              false,
		"https://console.example/app":  false,
		"https://user@console.example": false,
	}
	for raw, want := range cases {
		if got := customconnector.ValidPublicBaseURL(raw); got != want {
			t.Errorf("customconnector.ValidPublicBaseURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestResolveSelectedIgnoresUnselectedExpiredGrant(t *testing.T) {
	svc, _, owner := authorizedFixture(t)
	internal := svc.(*customconnector.ServiceImpl)
	exchanger := customconnector.GetExchanger(internal).(*fakeExchanger)
	exchanger.grant = customconnector.TokenGrant{AccessToken: "unused-token", RefreshToken: "unused-refresh", ExpiresAt: new(customconnector.Now(internal).Add(-time.Hour))}
	admin := owner
	admin.Roles = []identity.Role{identity.RoleSystemAdmin}
	secret := "client-secret"
	_, err := svc.Save(t.Context(), admin, customconnector.SaveRequest{Connector: customconnector.Connector{ID: "unused", WorkspaceID: "workspace-a", Name: "Unused", EnvironmentName: "UNUSED_TOKEN", AuthorizationURL: "https://auth.example/authorize", TokenURL: "https://auth.example/token", ClientID: "client", Scopes: []string{"read"}, Exposed: true}, ClientSecret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := svc.Begin(t.Context(), owner, customconnector.BeginRequest{WorkspaceID: "workspace-a", ConnectorID: "unused", ReturnTo: "/"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(redirect.URL)
	if _, err := svc.Finish(t.Context(), customconnector.OAuthCallback{State: parsed.Query().Get("state"), Code: "code"}); err != nil {
		t.Fatal(err)
	}
	exchanger.grant = customconnector.TokenGrant{}
	_, material, err := svc.ResolveSelected(identity.WithPrincipal(t.Context(), owner), owner.SubjectID, "workspace-a", "internal-sso")
	if err != nil || len(material) != 1 || string(material["INTERNAL_TOKEN"]) != "token" || exchanger.refreshCalls != 0 {
		t.Fatalf("unselected authorization affected selected connection: %v", err)
	}
	if _, _, err := svc.ResolveSelected(identity.WithPrincipal(t.Context(), owner), owner.SubjectID, "workspace-a", "unused"); !errors.Is(err, customconnector.ErrProvider) || exchanger.refreshCalls != 1 {
		t.Fatalf("unused failure fixture was not exercised: %v", err)
	}
}
