package application

import (
	"testing"
)

func TestBuildOIDCProviderConfiguration(t *testing.T) {
	t.Setenv("FUSION_OIDC_ENABLED", "")
	handler, err := buildOIDCProvider(nil, nil, nil, false)
	if handler != nil || err != nil {
		t.Fatal("disabled provider required infrastructure")
	}
	t.Setenv("FUSION_OIDC_ENABLED", "true")
	t.Setenv("FUSION_OIDC_CLIENTS_JSON", "invalid")
	if _, err = buildOIDCProvider(nil, nil, nil, false); err == nil {
		t.Fatal("malformed static clients accepted")
	}
	t.Setenv("FUSION_OIDC_ISSUER", "https://fusion.example/oidc")
	t.Setenv("FUSION_OIDC_ALLOW_INSECURE_HTTP", "")
	t.Setenv("FUSION_OIDC_CLIENTS_JSON", `[{"client_id":"maas","client_secret":"oidc-test-client-secret-32-characters","redirect_uris":["https://maas.example/callback"]}]`)
	if _, err = buildOIDCProvider(nil, nil, nil, false); err == nil {
		t.Fatal("enabled provider accepted missing persistent infrastructure")
	}
}

func TestBuildOIDCProviderSkipsNonServingUpgrade(t *testing.T) {
	t.Setenv("FUSION_OIDC_ENABLED", "true")
	t.Setenv("FUSION_OIDC_CLIENTS_JSON", "invalid")
	handler, err := buildOIDCProvider(nil, nil, nil, true)
	if handler != nil || err != nil {
		t.Fatal("non-serving upgrade initialized OIDC configuration or persistence")
	}
}
