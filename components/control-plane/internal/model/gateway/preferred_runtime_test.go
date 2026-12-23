package llmgateway

import (
	"errors"
	"path/filepath"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestGatewayPersistsPreferredRuntimeAndResolvesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.json")
	registry, _ := New(Config{Path: path, EncryptionKey: testKey()})
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.PreferredRuntimeID = " codex "
	model.DefaultRuntimeID = "pi"
	gateway.Models["coding"] = model
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Models["coding"].PreferredRuntimeID != "codex" || saved.Models["coding"].DefaultRuntimeID != "" {
		t.Fatalf("saved model = %+v", saved.Models["coding"])
	}
	reopened, _ := New(Config{Path: path, EncryptionKey: testKey()})
	loaded, err := reopened.GetAdmin(admin, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Models["coding"].PreferredRuntimeID != "codex" {
		t.Fatalf("loaded preferred runtime = %q", loaded.Models["coding"].PreferredRuntimeID)
	}
	if _, err = reopened.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: saved.ID, APIKey: "platform-secret"}); err != nil {
		t.Fatal(err)
	}
	platformResolved, err := reopened.ResolvePlatformModel(t.Context(), ModelRef{GatewayID: saved.ID, Model: "coding"}, 0)
	if err != nil || platformResolved.PreferredRuntimeID != "codex" {
		t.Fatalf("platform resolved = %+v, %v", platformResolved, err)
	}
	member := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	if _, err = reopened.SetCurrent(member, SetCredentialRequest{GatewayID: saved.ID, APIKey: "user-secret"}); err != nil {
		t.Fatal(err)
	}
	userResolved, err := reopened.ResolveForUser(member, "user-a", ModelRef{GatewayID: saved.ID, Model: "coding"})
	if err != nil || userResolved.PreferredRuntimeID != "codex" {
		t.Fatalf("user resolved = %+v, %v", userResolved, err)
	}
	if direct := resolvedModel(loaded, loaded.Models["coding"], "coding", 1, CredentialSourceWorkspace, "secret"); direct.PreferredRuntimeID != "codex" {
		t.Fatalf("direct resolved preferred runtime = %q", direct.PreferredRuntimeID)
	}
}

func TestGatewayValidatesPreferredRuntimeCompatibility(t *testing.T) {
	for _, test := range []struct {
		name            string
		preferred       string
		supported       []runnerv1.ModelProtocol
		context, output int
		wantInvalid     bool
	}{
		{name: "empty preference", supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
		{name: "codex responses", preferred: "codex", supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
		{name: "pi messages with capacity", preferred: "pi", supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}, context: 128000, output: 16000},
		{name: "unknown runtime", preferred: "missing", supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, wantInvalid: true},
		{name: "protocol mismatch", preferred: "claude", supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, wantInvalid: true},
		{name: "pi missing capacity", preferred: "pi", supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}, wantInvalid: true},
		{name: "deepseek missing capacity", preferred: "deepseek", supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, wantInvalid: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: testKey()})
			admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
			gateway := testGateway()
			model := gateway.Models["coding"]
			model.PreferredRuntimeID = test.preferred
			model.SupportedProtocols = test.supported
			model.ContextWindowTokens = test.context
			model.MaxOutputTokens = test.output
			gateway.Models["coding"] = model
			_, err := registry.Save(admin, SaveRequest{Gateway: gateway})
			if test.wantInvalid && !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v, want ErrInvalid", err)
			}
			if !test.wantInvalid && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestEmbeddingGatewayRejectsPreferredRuntime(t *testing.T) {
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: testKey()})
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	gateway := Gateway{
		ID: "embedding-a", Name: "Embedding", BaseURL: "https://gateway.example/v1",
		Models: map[string]Model{
			"embedding-a": {ProviderID: "openai", ModelID: "embedding-a", EmbeddingDimension: 1024, PreferredRuntimeID: "pi"},
		},
	}
	if _, err := registry.SaveEmbedding(admin, SaveRequest{Gateway: gateway}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("error = %v, want ErrInvalid", err)
	}
}
