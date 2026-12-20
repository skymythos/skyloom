package cowork

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestCoworkDirectModelSelectionAndRuntimeOverride(t *testing.T) {
	t.Parallel()
	registry := hubRegistry(t)
	resolver := HubAgents{Models: registry}

	model, runtimeID, err := resolver.ResolveDirect(t.Context(), credentialWorkspace, "", "")
	if err != nil || model != "gateway::model" || runtimeID != "codex" {
		t.Fatalf("default ResolveDirect = (%q, %q, %v)", model, runtimeID, err)
	}

	model, runtimeID, err = resolver.ResolveDirect(t.Context(), credentialWorkspace, "gateway::model", "codex")
	if err != nil || model != "gateway::model" || runtimeID != "codex" {
		t.Fatalf("explicit ResolveDirect = (%q, %q, %v)", model, runtimeID, err)
	}

	if _, _, err = resolver.ResolveDirect(t.Context(), credentialWorkspace, "gateway::model", "claude"); !errors.Is(err, agentsservice.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for incompatible runtimeOverride, got %v", err)
	}

	emptyRegistry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "empty.json"), EncryptionKey: []byte(strings.Repeat("k", 32))})
	if err != nil {
		t.Fatal(err)
	}
	emptyResolver := HubAgents{Models: emptyRegistry}
	if _, _, err = emptyResolver.ResolveDirect(t.Context(), credentialWorkspace, "", ""); !errors.Is(err, agentsservice.ErrModelCredential) {
		t.Fatalf("expected ErrModelCredential when workspace has no credentials, got %v", err)
	}
}
