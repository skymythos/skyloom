package oidcprovider

import (
	"strings"
	"testing"
)

func TestEnvironmentRequiresExplicitEnableAndSecureRegistration(t *testing.T) {
	t.Setenv("FUSION_OIDC_ENABLED", "")
	if _, enabled, err := FromEnvironment(); enabled || err != nil {
		t.Fatal("disabled provider read configuration")
	}
	t.Setenv("FUSION_OIDC_ENABLED", "true")
	t.Setenv("FUSION_PUBLIC_BASE_URL", "https://fusion.example")
	t.Setenv("FUSION_OIDC_ISSUER", "")
	t.Setenv("FUSION_OIDC_ALLOW_INSECURE_HTTP", "")
	t.Setenv("FUSION_OIDC_CLIENTS_JSON", `[{"client_id":"maas","client_secret":"`+testSecret+`","redirect_uris":["https://maas.example/callback"]}]`)
	config, enabled, err := FromEnvironment()
	if err != nil || !enabled || config.Issuer != "https://fusion.example/oidc" {
		t.Fatalf("config: %+v %v", config, err)
	}
	t.Setenv("FUSION_OIDC_CLIENTS_JSON", "invalid")
	if _, _, err = FromEnvironment(); err == nil {
		t.Fatal("malformed registration accepted")
	}
}

func TestRegistrationRejectsUnsafeURLsAndDuplicates(t *testing.T) {
	for _, issuer := range []string{"http://fusion.example/oidc", "https://fusion.example/other", "https://user:pass@fusion.example/oidc", "https://fusion.example/oidc?token=x", "https://fusion.example/oidc#fragment"} {
		config := Config{Issuer: issuer, AllowHTTP: true, Clients: []Client{{ID: "maas", Secret: testSecret, Redirects: []string{"https://maas.example/callback"}}}}
		if config.validate() == nil {
			t.Fatalf("unsafe issuer accepted: %s", issuer)
		}
	}
	base := Config{Issuer: "https://fusion.example/oidc", Clients: []Client{{ID: "maas", Secret: testSecret, Redirects: []string{"https://maas.example/callback"}}}}
	for _, redirect := range []string{"http://maas.example/callback", "https://maas.example/*", "https://maas.example/callback#fragment", "javascript:alert(1)"} {
		candidate := base
		candidate.Clients = []Client{{ID: "maas", Secret: testSecret, Redirects: []string{redirect}}}
		if candidate.validate() == nil {
			t.Fatalf("unsafe redirect accepted: %s", redirect)
		}
	}
	base.Clients = append(base.Clients, base.Clients[0])
	if base.validate() == nil {
		t.Fatal("duplicate client accepted")
	}
	base.Clients = []Client{{ID: "maas", Secret: strings.Repeat("x", 3), Redirects: []string{"https://maas.example/callback"}}}
	if base.validate() == nil {
		t.Fatal("short client secret accepted")
	}
}
