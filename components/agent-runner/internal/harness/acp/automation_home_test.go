package acpharness

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
)

func TestPrepareAutomationModelPreparesCodexCatalogAndEnvironment(t *testing.T) {
	work := t.TempDir()
	model := harness.Model{
		ModelID:             "gpt-6.1-terra",
		ContextWindowTokens: 128000,
	}
	if err := PrepareAutomationModel("codex", work, model); err != nil {
		t.Fatalf("PrepareAutomationModel(codex) = %v", err)
	}
	catalogBytes, err := os.ReadFile(filepath.Join(work, ".codex", CodexCatalogFile))
	if err != nil || !strings.Contains(string(catalogBytes), "gpt-6.1-terra") {
		t.Fatalf("codex catalog = %q, err=%v", string(catalogBytes), err)
	}
	configBytes, err := os.ReadFile(filepath.Join(work, ".codex", "config.toml"))
	if err != nil || !strings.Contains(string(configBytes), CodexCatalogFile) {
		t.Fatalf("codex config.toml = %q, err=%v", string(configBytes), err)
	}
	env := AutomationHomeEnvironment("codex", work)
	if !slices.Contains(env, "HOME="+work) || !slices.Contains(env, "CODEX_HOME="+filepath.Join(work, ".codex")) {
		t.Fatalf("AutomationHomeEnvironment(codex) = %v", env)
	}
}
