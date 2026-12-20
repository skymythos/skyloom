package development

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
)

func TestConfigureProjectMemoryBackendTokenSources(t *testing.T) {
	newStore := func(t *testing.T) *agentconversation.Store {
		t.Helper()
		return &agentconversation.Store{}
	}
	t.Run("all unset fails closed", func(t *testing.T) {
		t.Setenv("FUSION_PROJECT_MEMORY_URL", "")
		t.Setenv("FUSION_PROJECT_MEMORY_TOKEN", "")
		t.Setenv("FUSION_PROJECT_MEMORY_TOKEN_FILE", "")
		if err := ConfigureProjectMemoryBackend(newStore(t)); err == nil {
			t.Fatal("accepted missing Project Memory service")
		}
	})
	t.Run("partial config fails", func(t *testing.T) {
		t.Setenv("FUSION_PROJECT_MEMORY_URL", "https://memory.internal")
		t.Setenv("FUSION_PROJECT_MEMORY_TOKEN_FILE", "")
		t.Setenv("FUSION_PROJECT_MEMORY_TOKEN", "")
		if err := ConfigureProjectMemoryBackend(newStore(t)); err == nil {
			t.Fatal("accepted URL without token")
		}
	})
	t.Run("environment token is consumed and unset", func(t *testing.T) {
		t.Setenv("FUSION_PROJECT_MEMORY_URL", "https://memory.internal")
		t.Setenv("FUSION_PROJECT_MEMORY_TOKEN_FILE", "")
		t.Setenv("FUSION_PROJECT_MEMORY_TOKEN", strings.Repeat("t", 32))
		if err := ConfigureProjectMemoryBackend(newStore(t)); err != nil {
			t.Fatal(err)
		}
		if _, exists := os.LookupEnv("FUSION_PROJECT_MEMORY_TOKEN"); exists {
			t.Fatal("token remains in process environment")
		}
	})
	t.Run("token env and file are mutually exclusive", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(path, []byte(strings.Repeat("f", 32)), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("FUSION_PROJECT_MEMORY_URL", "https://memory.internal")
		t.Setenv("FUSION_PROJECT_MEMORY_TOKEN_FILE", path)
		t.Setenv("FUSION_PROJECT_MEMORY_TOKEN", strings.Repeat("t", 32))
		if err := ConfigureProjectMemoryBackend(newStore(t)); err == nil {
			t.Fatal("accepted two token sources")
		}
		if _, exists := os.LookupEnv("FUSION_PROJECT_MEMORY_TOKEN"); exists {
			t.Fatal("token remains in process environment")
		}
	})
}
