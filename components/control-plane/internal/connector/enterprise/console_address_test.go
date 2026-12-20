package enterpriseconnector_test

import (
	"context"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"net/url"
	"testing"
)

func TestConsoleAddressChangesEnterpriseAuthorization(t *testing.T) {
	base := "https://old.example"
	var readErr error
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: enterpriseconnectortest.NewMemoryRepository(), Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}, ResolveConsoleBaseURL: func(context.Context) (string, error) { return base, readErr }})
	if err != nil {
		t.Fatal(err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	config := enterpriseconnector.ProviderConfig{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "app", PublicBaseURL: "https://ignored.example", LoginEnabled: true}
	saved, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: config, AppSecret: new("secret")})
	if err != nil {
		t.Fatal(err)
	}
	if saved.PublicBaseURL != base {
		t.Fatalf("client overrode console address: %q", saved.PublicBaseURL)
	}
	if _, err = service.ActivateProvider(t.Context(), admin, enterpriseconnector.ActivateProviderRequest{OrganizationID: enterpriseconnector.DefaultOrganizationID, Provider: "lark"}); err != nil {
		t.Fatal(err)
	}
	redirect, err := service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(redirect.URL)
	if err != nil || parsed.Query().Get("redirect_uri") != "https://old.example/auth/enterprise/lark/callback" {
		t.Fatalf("redirect=%s err=%v", redirect.URL, err)
	}
	base = "https://new.example"
	if _, err = service.FinishLogin(t.Context(), enterpriseconnector.OAuthCallback{State: parsed.Query().Get("state"), Code: "code"}); !errors.Is(err, enterpriseconnector.ErrAuthorizationExpired) {
		t.Fatalf("old transaction error=%v", err)
	}
	redirect, err = service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ = url.Parse(redirect.URL)
	if parsed.Query().Get("redirect_uri") != "https://new.example/auth/enterprise/lark/callback" {
		t.Fatalf("new redirect=%s", redirect.URL)
	}
	values, err := service.ListProviderConfigs(t.Context(), admin, enterpriseconnector.DefaultOrganizationID)
	if err != nil || len(values) != 1 || values[0].LoginCallbackURL != "https://new.example/auth/enterprise/lark/callback" {
		t.Fatalf("configs=%#v err=%v", values, err)
	}
	readErr = errors.New("database unavailable")
	if _, err = service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: "lark"}); !errors.Is(err, readErr) {
		t.Fatalf("database error=%v", err)
	}
}

func TestConsoleAddressSupportsReverseProxySubpath(t *testing.T) {
	base := "https://console.example:8443/fusion/"
	service, err := enterpriseconnector.New(enterpriseconnector.Config{
		Repository:            enterpriseconnectortest.NewMemoryRepository(),
		Issuer:                fakeIssuer{},
		Importer:              &fakeImporter{},
		Cipher:                testCipher{},
		TenantVerifier:        fakeTenantVerifier{},
		ResolveConsoleBaseURL: func(context.Context) (string, error) { return base, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	saved, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{
		Config: enterpriseconnector.ProviderConfig{
			ID:           "lark",
			Name:         "Lark",
			Region:       enterpriseconnector.ProviderRegionFeishu,
			AppID:        "app",
			LoginEnabled: true,
		},
		AppSecret: new("secret"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.PublicBaseURL != "https://console.example:8443/fusion" {
		t.Fatalf("PublicBaseURL = %q", saved.PublicBaseURL)
	}
	wantCallback := "https://console.example:8443/fusion/auth/enterprise/lark/callback"
	if saved.LoginCallbackURL != wantCallback {
		t.Fatalf("LoginCallbackURL = %q, want %q", saved.LoginCallbackURL, wantCallback)
	}

	for _, invalid := range []string{
		"https://console.example:8443/fusion/../admin",
		"https://console.example:8443/fusion?a=1",
		"https://console.example:8443/fusion#frag",
		"https://console.example:8443/fusion//sub",
	} {
		base = invalid
		if _, err := service.ListProviderConfigs(t.Context(), admin, enterpriseconnector.DefaultOrganizationID); !errors.Is(err, enterpriseconnector.ErrInvalid) {
			t.Fatalf("ListProviderConfigs(%q) err = %v, want ErrInvalid", invalid, err)
		}
	}
}
