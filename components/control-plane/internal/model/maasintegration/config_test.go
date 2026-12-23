package maasintegration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigExplicitHTTPSAndTokenFile(t *testing.T) {
	for _, name := range []string{"FUSION_MAAS_ENABLED", "FUSION_MAAS_ALLOW_HTTP", "FUSION_MAAS_INTEGRATION_TOKEN", "FUSION_MAAS_INTEGRATION_TOKEN_FILE", "FUSION_MAAS_ISSUER"} {
		t.Setenv(name, "")
	}
	config, err := ConfigFromEnv()
	if err != nil || config.Enabled {
		t.Fatalf("disabled=%+v %v", config, err)
	}
	t.Setenv("FUSION_MAAS_ENABLED", "bad")
	if _, err = ConfigFromEnv(); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MAAS_ENABLED", "true")
	t.Setenv("FUSION_MAAS_CONTROL_PLANE_URL", "http://127.0.0.1:7000")
	t.Setenv("FUSION_MAAS_GATEWAY_URL", "http://127.0.0.1:7001/v1")
	t.Setenv("FUSION_MAAS_CONSOLE_URL", "http://127.0.0.1:7000")
	t.Setenv("FUSION_PUBLIC_BASE_URL", "http://127.0.0.1:7002")
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err = os.WriteFile(tokenPath, []byte("integration-test-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MAAS_INTEGRATION_TOKEN_FILE", tokenPath)
	if _, err = ConfigFromEnv(); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MAAS_ALLOW_HTTP", "true")
	config, err = ConfigFromEnv()
	if err != nil || config.IntegrationToken != "integration-test-token" || config.Issuer != "http://127.0.0.1:7002/oidc" {
		t.Fatalf("load failed: %v", err)
	}
	t.Setenv("FUSION_MAAS_INTEGRATION_TOKEN", "another-test-token")
	if _, err = ConfigFromEnv(); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MAAS_INTEGRATION_TOKEN", "")
	t.Setenv("FUSION_MAAS_INTEGRATION_TOKEN_FILE", filepath.Join(t.TempDir(), "missing"))
	if _, err = ConfigFromEnv(); err == nil {
		t.Fatal("missing token file accepted")
	}
}

func TestConfigRejectsUnsafeURLsWithoutLeakingSecrets(t *testing.T) {
	f := newFixture(t)
	valid := f.service.config
	for _, value := range []string{"/relative", "https://user:password@example.test", "https://example.test?token=secret", "https://example.test/#secret", ":bad", "ftp://example.test"} {
		config := valid
		config.ControlPlaneURL = value
		if err := config.validate(); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), value) {
			t.Fatalf("unsafe URL accepted or disclosed: %v", err)
		}
	}
	for _, token := range []string{"short", strings.Repeat("x", 16385), "integration\nsecret-token"} {
		config := valid
		config.IntegrationToken = token
		if err := config.validate(); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := NewService(valid, nil, f.users, f.service.identities, f.service.gateways); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	service, err := NewService(Config{}, nil, f.users, f.service.identities, nil)
	if err != nil {
		t.Fatal(err)
	}
	platform, err := service.Platform(f.adminCtx)
	if err != nil || platform.DeploymentAvailable || platform.Selected {
		t.Fatalf("disabled status=%+v %v", platform, err)
	}
	state, err := service.Account(f.memberCtx)
	if err != nil || state.State != "unselected" {
		t.Fatalf("disabled account=%+v %v", state, err)
	}
	if _, err = service.Select(f.adminCtx, SelectRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	service.Run(t.Context(), 0, nil)
}
