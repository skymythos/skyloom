package acpdriver

import (
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
)

func TestDiagnosticLogsRedactFrozenSecretsAndCredentialForms(t *testing.T) {
	driver := &Driver{config: Config{Model: model.Resolved{Secret: "bare-model-secret"}, Environment: []string{"TOKEN=bare-env-secret", "PATH=/usr/bin", "INVALID"}}}
	value := driver.SanitizeDiagnosticLog("missing executable; bare-model-secret bare-env-secret password=assigned-secret Authorization: Bearer token-secret")
	if !strings.Contains(value, "missing executable") {
		t.Fatal("useful diagnostic disappeared")
	}
	for _, secret := range []string{"bare-model-secret", "bare-env-secret", "assigned-secret", "token-secret"} {
		if strings.Contains(value, secret) {
			t.Fatalf("diagnostic leaked %q: %s", secret, value)
		}
	}
}
