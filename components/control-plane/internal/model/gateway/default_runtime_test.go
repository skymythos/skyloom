package llmgateway

import (
	"errors"
	"path/filepath"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestGatewayIgnoresLegacyDefaultRuntime(t *testing.T) {
	for _, runtime := range []string{"", "codex", "claude", "pi", "missing"} {
		t.Run(runtime, func(t *testing.T) {
			registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: testKey()})
			admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
			gateway := testGateway()
			model := gateway.Models["coding"]
			model.DefaultRuntimeID = runtime
			model.Protocol = ""
			model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}
			gateway.Models["coding"] = model
			saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
			if err != nil || saved.Models["coding"].DefaultRuntimeID != "" {
				t.Fatalf("save=%+v err=%v", saved, err)
			}
		})
	}
}

func TestDefaultRuntimeRoundTripAndCAS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.json")
	registry, _ := New(Config{Path: path, EncryptionKey: testKey()})
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	gateway := testGateway()
	for name, model := range gateway.Models {
		model.DefaultRuntimeID = "codex"
		gateway.Models[name] = model
	}
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatal(err)
	}
	for name, model := range saved.Models {
		model.DefaultRuntimeID = "pi"
		model.ContextWindowTokens = 100000
		model.MaxOutputTokens = 10000
		saved.Models[name] = model
	}
	if _, err = registry.Save(admin, SaveRequest{Gateway: saved, ExpectedRevision: saved.Revision + 1}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("CAS=%v", err)
	}
	updated, err := registry.Save(admin, SaveRequest{Gateway: saved, ExpectedRevision: saved.Revision})
	if err != nil {
		t.Fatal(err)
	}
	reopened, _ := New(Config{Path: path, EncryptionKey: testKey()})
	loaded, err := reopened.GetAdmin(admin, gateway.ID)
	if err != nil || loaded.Revision != updated.Revision {
		t.Fatalf("roundtrip=%+v err=%v", loaded, err)
	}
	for _, model := range loaded.Models {
		if model.DefaultRuntimeID != "" {
			t.Fatalf("model=%+v", model)
		}
	}
	for name, model := range saved.Models {
		model.DefaultRuntimeID = "invalid"
		saved.Models[name] = model
	}
	if _, err = registry.Save(admin, SaveRequest{Gateway: saved, ExpectedRevision: updated.Revision}); err != nil {
		t.Fatalf("legacy runtime save=%v", err)
	}
}
