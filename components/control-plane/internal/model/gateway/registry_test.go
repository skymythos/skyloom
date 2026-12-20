package llmgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestDiscoverModelsUsesCanonicalEndpointAndTransientKey(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/models" {
			t.Errorf("path = %q", request.URL.Path)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer transient-secret" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-5.6-sol"},{"id":"qwen3.8-max"},{"id":"gpt-5.6-sol"},{"id":"bad model"}]}`))
	}))
	defer server.Close()
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	registry.httpClient = server.Client()
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	models, err := registry.DiscoverModels(admin, DiscoverModelsRequest{BaseURL: server.URL, APIKey: "transient-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ModelID != "gpt-5.6-sol" || models[1].ModelID != "qwen3.8-max" {
		t.Fatalf("models = %#v, want gpt-5.6-sol,qwen3.8-max", models)
	}
}

func TestDiscoverModelsReusesEncryptedPlatformCredential(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer saved-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5.6-sol"}]}`))
	}))
	defer server.Close()
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	registry.httpClient = server.Client()
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway := testGateway()
	gateway.BaseURL = server.URL + "/v1"
	if _, err := registry.Save(admin, SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "saved-secret"}); err != nil {
		t.Fatal(err)
	}
	models, err := registry.DiscoverModels(admin, DiscoverModelsRequest{GatewayID: gateway.ID, BaseURL: gateway.BaseURL})
	if err != nil || len(models) != 1 || models[0].ModelID != "gpt-5.6-sol" {
		t.Fatalf("DiscoverModels() = %v, %v", models, err)
	}
}

func TestProbeEmbeddingVerifiesActualOutputDimension(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/embeddings" || request.Method != http.MethodPost {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer transient-secret" {
			t.Errorf("Authorization = %q", request.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3]}]}`))
	}))
	defer server.Close()
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	registry.httpClient = server.Client()
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	result, err := registry.ProbeEmbedding(admin, ProbeEmbeddingRequest{BaseURL: server.URL, APIKey: "transient-secret", ModelID: "BAAI/bge-m3"})
	if err != nil || result.Dimension != 3 || result.ModelID != "BAAI/bge-m3" {
		t.Fatalf("ProbeEmbedding() = %#v, %v", result, err)
	}
}

func TestCatalogAndPerUserCredentialsAreSeparated(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gateways.json")
	registry, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	saved, err := registry.Save(admin, SaveRequest{Gateway: testGateway()})
	if err != nil || saved.Revision != 1 {
		t.Fatalf("Save() = %#v, %v", saved, err)
	}
	memberA := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	memberB := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-b"})
	if _, err = registry.ResolveForUser(memberA, "user-a", ModelRef{GatewayID: saved.ID, Model: "coding"}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("Resolve before set = %v", err)
	}
	statusA, err := registry.SetCurrent(memberA, SetCredentialRequest{GatewayID: saved.ID, APIKey: "user-a-secret"})
	if err != nil || !statusA.Configured || statusA.Revision != 1 {
		t.Fatalf("SetCurrent() = %#v, %v", statusA, err)
	}
	resolved, err := registry.ResolveForUser(memberA, "user-a", ModelRef{GatewayID: saved.ID, Model: "coding"})
	if err != nil || resolved.Secret != "user-a-secret" || resolved.CredentialRevision != 1 || resolved.GatewayRevision != 1 || resolved.Protocol != runnerv1.ModelProtocolOpenAIResponses {
		t.Fatalf("resolved = %#v, %v", resolved, err)
	}
	if resolved.Pricing.ReleaseID != "openai-prod@1/coding" || resolved.Pricing.Prices.Input != 2 || resolved.Pricing.Prices.Output != 8 {
		t.Fatalf("pricing snapshot = %+v", resolved.Pricing)
	}
	if _, err = registry.ResolveForUser(memberB, "user-b", ModelRef{GatewayID: saved.ID, Model: "coding"}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("other user resolve = %v", err)
	}
	if _, err = registry.ResolveForUser(memberB, "user-a", ModelRef{GatewayID: saved.ID, Model: "coding"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("other principal nominated user-a = %v", err)
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "user-a-secret") {
		t.Fatalf("file contains plaintext: %s", payload)
	}
	var raw map[string]any
	if err = json.Unmarshal(payload, &raw); err != nil {
		t.Fatal(err)
	}
	gateways := raw["gateways"].([]any)
	gateway := gateways[0].(map[string]any)
	if _, exists := gateway["apiKeyCiphertext"]; exists {
		t.Fatal("catalog still owns API key ciphertext")
	}
}

func TestGatewayDerivesProtocolsFromModels(t *testing.T) {
	t.Parallel()
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway := testGateway()
	gateway.Protocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}
	gateway.Models["coding"] = Model{ProviderID: "anthropic", ModelID: "claude-sonnet", Protocol: runnerv1.ModelProtocolAnthropicMessages}
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if len(saved.Protocols) != 1 || saved.Protocols[0] != runnerv1.ModelProtocolAnthropicMessages {
		t.Fatalf("Save() protocols = %v, want model-derived anthropic protocol", saved.Protocols)
	}
	loaded, err := registry.GetAdmin(admin, saved.ID)
	if err != nil {
		t.Fatalf("GetAdmin() error = %v", err)
	}
	if len(loaded.Protocols) != 1 || loaded.Protocols[0] != runnerv1.ModelProtocolAnthropicMessages {
		t.Fatalf("GetAdmin() protocols = %v, want persisted model-derived anthropic protocol", loaded.Protocols)
	}
}

func TestGatewayIconBrandSaveClearAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateways.json")
	registry, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.IconBrand = "claude"
	gateway.Models["coding"] = model
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil || saved.Models["coding"].IconBrand != "claude" {
		t.Fatalf("save = %#v, %v", saved, err)
	}
	reloaded, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := reloaded.GetAdmin(admin, saved.ID)
	if err != nil || loaded.Models["coding"].IconBrand != "claude" {
		t.Fatalf("reload = %#v, %v", loaded, err)
	}
	model.IconBrand = ""
	gateway.Models["coding"] = model
	cleared, err := reloaded.Save(admin, SaveRequest{Gateway: gateway, ExpectedRevision: saved.Revision})
	if err != nil || cleared.Models["coding"].IconBrand != "" {
		t.Fatalf("clear = %#v, %v", cleared, err)
	}
	reloaded, err = New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err = reloaded.GetAdmin(admin, saved.ID)
	if err != nil || loaded.Models["coding"].IconBrand != "" {
		t.Fatalf("reload cleared = %#v, %v", loaded, err)
	}
	for _, invalid := range []string{"auto", "https://example.com/icon.svg", "unknown", "OpenAI"} {
		model.IconBrand = invalid
		gateway.Models["coding"] = model
		if _, err := reloaded.Save(admin, SaveRequest{Gateway: gateway, ExpectedRevision: cleared.Revision}); !errors.Is(err, ErrInvalid) {
			t.Errorf("brand %q: got %v, want ErrInvalid", invalid, err)
		}
	}
}

func TestGatewayCatalogAcceptsMultipleLLMGateways(t *testing.T) {
	t.Parallel()
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if _, err := registry.Save(admin, SaveRequest{Gateway: testGateway()}); err != nil {
		t.Fatalf("first Save() error = %v", err)
	}
	second := testGateway()
	second.ID = "second-gateway"
	second.Name = "Second gateway"
	if _, err := registry.Save(admin, SaveRequest{Gateway: second}); err != nil {
		t.Fatalf("second Save() error = %v", err)
	}
}

func TestModelEndpointOverrideReusesGatewayCredential(t *testing.T) {
	t.Parallel()
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway := testGateway()
	gateway.Protocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages}
	gateway.Models["claude-compatible"] = Model{ProviderID: "deepseek", ModelID: "deepseek-v4-pro", Protocol: runnerv1.ModelProtocolAnthropicMessages, BaseURL: "https://api.deepseek.com/anthropic"}
	if _, err = registry.Save(admin, SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	member := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	if _, err = registry.SetCurrent(member, SetCredentialRequest{GatewayID: gateway.ID, APIKey: "shared-secret"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolveForUser(member, "user-a", ModelRef{GatewayID: gateway.ID, Model: "claude-compatible"})
	if err != nil {
		t.Fatal(err)
	}
	if resolved.BaseURL != "https://api.deepseek.com/anthropic" || resolved.Secret != "shared-secret" || resolved.Protocol != runnerv1.ModelProtocolAnthropicMessages {
		t.Fatalf("resolved model = %#v", resolved)
	}
}

func TestRuntimeBaseURLCanonicalizesProtocolRoot(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		baseURL  string
		protocol runnerv1.ModelProtocol
		want     string
	}{
		{name: "origin", baseURL: "http://ai-gateway.tidemind:8080", protocol: runnerv1.ModelProtocolOpenAIResponses, want: "http://ai-gateway.tidemind:8080/v1"},
		{name: "custom prefix", baseURL: "https://gateway.example/openai/", protocol: runnerv1.ModelProtocolOpenAIResponses, want: "https://gateway.example/openai/v1"},
		{name: "existing v1", baseURL: "https://gateway.example/v1/", protocol: runnerv1.ModelProtocolOpenAIResponses, want: "https://gateway.example/v1"},
		{name: "anthropic client appends v1", baseURL: "https://gateway.example/proxy/v1/", protocol: runnerv1.ModelProtocolAnthropicMessages, want: "https://gateway.example/proxy"},
		{name: "anthropic unchanged", baseURL: "https://gateway.example/anthropic", protocol: runnerv1.ModelProtocolAnthropicMessages, want: "https://gateway.example/anthropic"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := RuntimeBaseURL(test.baseURL, test.protocol); got != test.want {
				t.Fatalf("runtimeBaseURL(%q, %q) = %q, want %q", test.baseURL, test.protocol, got, test.want)
			}
		})
	}
}

func TestGatewayRejectsInvalidModelEndpointOverride(t *testing.T) {
	t.Parallel()
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.BaseURL = "https://user:secret@gateway.example.com"
	gateway.Models["coding"] = model
	if _, err := registry.Save(admin, SaveRequest{Gateway: gateway}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Save() error = %v, want ErrInvalid", err)
	}
}

func TestModelMaxOutputTokensPersistsAndValidates(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gateways.json")
	registry, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.MaxOutputTokens = 8192
	gateway.Models["coding"] = model
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil || saved.Models["coding"].MaxOutputTokens != 8192 {
		t.Fatalf("Save() = %#v, %v", saved, err)
	}

	reloaded, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := reloaded.GetAdmin(admin, saved.ID)
	if err != nil || loaded.Models["coding"].MaxOutputTokens != 8192 {
		t.Fatalf("reloaded model = %#v, %v", loaded.Models["coding"], err)
	}

	unknown := testGateway()
	unknownSaved, err := reloaded.Save(admin, SaveRequest{Gateway: unknown, ExpectedRevision: loaded.Revision})
	if err != nil || unknownSaved.Models["coding"].MaxOutputTokens != 0 {
		t.Fatalf("unknown output limit = %#v, %v", unknownSaved.Models["coding"], err)
	}
	payload, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(payload), `"maxOutputTokens"`) {
		t.Fatalf("unknown output persisted as a new field: %s, %v", payload, err)
	}
	legacyReloaded, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	legacyModel, err := legacyReloaded.GetAdmin(admin, unknownSaved.ID)
	if err != nil || legacyModel.Models["coding"].MaxOutputTokens != 0 {
		t.Fatalf("legacy JSON model = %#v, %v", legacyModel.Models["coding"], err)
	}
	invalid := testGateway()
	invalidModel := invalid.Models["coding"]
	invalidModel.MaxOutputTokens = -1
	invalid.Models["coding"] = invalidModel
	if _, err = legacyReloaded.Save(admin, SaveRequest{Gateway: invalid, ExpectedRevision: unknownSaved.Revision}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative max output = %v, want ErrInvalid", err)
	}
	embedding := Gateway{ID: "embedding", Name: "Embedding", BaseURL: "https://embedding.example.com/v1", Models: map[string]Model{"embed-a": {ProviderID: "openai", ModelID: "embed-a", EmbeddingDimension: 1536, MaxOutputTokens: 1}}}
	if _, err = legacyReloaded.SaveEmbedding(admin, SaveRequest{Gateway: embedding}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("embedding max output = %v, want ErrInvalid", err)
	}
}

func TestGatewayAllowsVersionedLogicalModelName(t *testing.T) {
	t.Parallel()
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway := testGateway()
	gateway.Models = map[string]Model{
		"gpt-5.6-sol": {ProviderID: "openai", ModelID: "gpt-5.6-sol", Protocol: runnerv1.ModelProtocolOpenAIResponses},
	}

	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatalf("Save() rejected a versioned logical model name: %v", err)
	}
	if _, exists := saved.Models["gpt-5.6-sol"]; !exists {
		t.Fatalf("Save() models = %#v", saved.Models)
	}
}

func TestCredentialCASRotationAndTombstone(t *testing.T) {
	t.Parallel()
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	_, _ = registry.Save(admin, SaveRequest{Gateway: testGateway()})
	member := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	first, err := registry.SetCurrent(member, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetCurrent(member, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "stale", ExpectedRevision: 0}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale set = %v", err)
	}
	second, err := registry.SetCurrent(member, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "second", ExpectedRevision: first.Revision})
	if err != nil || second.Revision != 2 {
		t.Fatalf("rotation = %#v, %v", second, err)
	}
	deleted, err := registry.DeleteCurrent(member, DeleteCredentialRequest{GatewayID: "openai-prod", ExpectedRevision: second.Revision})
	if err != nil || deleted.Configured || deleted.Revision != 3 {
		t.Fatalf("delete = %#v, %v", deleted, err)
	}
	if _, err = registry.ResolveForUser(member, "user-a", ModelRef{GatewayID: "openai-prod", Model: "coding"}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("resolve tombstone = %v", err)
	}
}

func TestCredentialConcurrentCASHasSingleWinner(t *testing.T) {
	registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	_, _ = registry.Save(admin, SaveRequest{Gateway: testGateway()})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	first, _ := registry.SetCurrent(member, SetCredentialRequest{GatewayID: "openai-prod", APIKey: "first"})
	var wg sync.WaitGroup
	wg.Add(2)
	results := make(chan error, 2)
	for _, key := range []string{"second-a", "second-b"} {
		go func(key string) {
			defer wg.Done()
			_, err := registry.SetCurrent(member, SetCredentialRequest{GatewayID: "openai-prod", APIKey: key, ExpectedRevision: first.Revision})
			results <- err
		}(key)
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrRevisionConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("success=%d conflict=%d", success, conflict)
	}
}

func TestPlatformCredentialIsAdminManagedAndResolvesWithoutUserCredential(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "g.json")
	registry, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	if _, err = registry.Save(admin, SaveRequest{Gateway: testGateway()}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(member, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "member-secret"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member SetPlatform() error = %v, want ErrForbidden", err)
	}
	first, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "platform-secret"})
	if err != nil || !first.Configured || first.Revision != 1 {
		t.Fatalf("SetPlatform() = %#v, %v", first, err)
	}
	if _, err = registry.StatusPlatform(member, "openai-prod"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member StatusPlatform() error = %v, want ErrForbidden", err)
	}
	resolved, err := registry.ResolvePlatformModel(t.Context(), ModelRef{GatewayID: "openai-prod", Model: "coding"}, 0)
	if err != nil || resolved.Secret != "platform-secret" || resolved.CredentialRevision != 1 || resolved.ModelID != "gpt-5-codex" {
		t.Fatalf("ResolvePlatformModel() = %#v, %v", resolved, err)
	}
	second, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "rotated-secret", ExpectedRevision: first.Revision})
	if err != nil || second.Revision != 2 {
		t.Fatalf("rotate SetPlatform() = %#v, %v", second, err)
	}
	frozen, err := registry.ResolvePlatformModel(t.Context(), ModelRef{GatewayID: "openai-prod", Model: "coding"}, first.Revision)
	if err != nil || frozen.Secret != "platform-secret" || frozen.CredentialRevision != first.Revision {
		t.Fatalf("frozen ResolvePlatformModel() = %#v, %v", frozen, err)
	}
	deleted, err := registry.DeletePlatform(admin, DeletePlatformCredentialRequest{GatewayID: "openai-prod", ExpectedRevision: second.Revision})
	if err != nil || deleted.Configured || deleted.Revision != 3 {
		t.Fatalf("DeletePlatform() = %#v, %v", deleted, err)
	}
	if _, err = registry.ResolvePlatformModel(t.Context(), ModelRef{GatewayID: "openai-prod", Model: "coding"}, 0); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("current resolve after delete = %v, want ErrSecretUnavailable", err)
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "platform-secret") || strings.Contains(string(payload), "rotated-secret") {
		t.Fatal("platform credential file contains plaintext secret")
	}
}

func TestWorkspaceModelAlwaysUsesPlatformCredential(t *testing.T) {
	repository, err := NewFileRepository(filepath.Join(t.TempDir(), "gateways.json"))
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := NewAESKeyProvider("test-v1", testKey())
	registry := NewService(repository, keys)
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin-1", PlatformRole: identity.PlatformRoleAdmin})
	if _, err := registry.Save(admin, SaveRequest{Gateway: Gateway{ID: "openai-prod", Name: "OpenAI", BaseURL: "https://gateway.invalid/v1", Models: map[string]Model{"embedding": {ProviderID: "openai", ModelID: "text-embedding-3-large", Protocol: runnerv1.ModelProtocolOpenAIResponses}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "platform-secret"}); err != nil {
		t.Fatal(err)
	}

	inherited, err := registry.ResolveWorkspaceModel(t.Context(), "workspace-a", ModelRef{GatewayID: "openai-prod", Model: "embedding"})
	if err != nil || inherited.Secret != "platform-secret" || inherited.CredentialSource != CredentialSourcePlatform {
		t.Fatalf("inherited = %#v, %v", inherited, err)
	}

	status, err := registry.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: "workspace-a", GatewayID: "openai-prod", APIKey: "workspace-secret"})
	if err != nil || status.Revision != 1 || status.Source != CredentialSourceWorkspace {
		t.Fatalf("SetWorkspace() = %#v, %v", status, err)
	}
	resolved, err := registry.ResolveWorkspaceModel(t.Context(), "workspace-a", ModelRef{GatewayID: "openai-prod", Model: "embedding"})
	if err != nil || resolved.Secret != "platform-secret" || resolved.CredentialSource != CredentialSourcePlatform || resolved.CredentialRevision != 1 {
		t.Fatalf("resolved = %#v, %v", resolved, err)
	}
	operations := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "operations-1", PlatformRole: identity.PlatformRoleOperations})
	if statuses, statusErr := registry.StatusWorkspace(operations, "workspace-a", "openai-prod"); !errors.Is(statusErr, ErrForbidden) || len(statuses) != 0 {
		t.Fatalf("operations StatusWorkspace() = %#v, %v", statuses, statusErr)
	}
	member := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "member-1", PlatformRole: identity.PlatformRoleMember})
	if _, statusErr := registry.StatusWorkspace(member, "workspace-a", "openai-prod"); !errors.Is(statusErr, ErrForbidden) {
		t.Fatalf("member StatusWorkspace() error = %v, want ErrForbidden", statusErr)
	}
}

func TestWorkspaceModelIgnoresBrokenWorkspaceCredential(t *testing.T) {
	repository, err := NewFileRepository(filepath.Join(t.TempDir(), "gateways.json"))
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := NewAESKeyProvider("test-v1", []byte("01234567890123456789012345678901"))
	registry := NewService(repository, keys)
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin-1", PlatformRole: identity.PlatformRoleAdmin})
	if _, err := registry.Save(admin, SaveRequest{Gateway: Gateway{ID: "openai-prod", Name: "OpenAI", BaseURL: "https://gateway.invalid/v1", Models: map[string]Model{"chat": {ProviderID: "openai", ModelID: "gpt-4.1", Protocol: runnerv1.ModelProtocolOpenAIResponses}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "platform-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetWorkspace(admin, SetWorkspaceCredentialRequest{WorkspaceID: "workspace-a", GatewayID: "openai-prod", APIKey: "workspace-secret"}); err != nil {
		t.Fatal(err)
	}
	repository.workspaceCredentials[workspaceCredentialKey("workspace-a", "openai-prod")][0].WrappedDEK = "broken"

	if resolved, err := registry.ResolveWorkspaceModel(t.Context(), "workspace-a", ModelRef{GatewayID: "openai-prod", Model: "chat"}); err != nil || resolved.Secret != "platform-secret" {
		t.Fatalf("ResolveWorkspaceModel() error = %v", err)
	}
}

func TestPlatformAgentModelIsSingleAdminManagedSelection(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"workspace-a"}})
	if _, err = registry.Save(admin, SaveRequest{Gateway: testGateway()}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "platform-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SelectPlatformAgentModel(member, SelectPlatformAgentModelRequest{GatewayID: "openai-prod", Model: "coding"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("workspace admin selection error = %v, want ErrForbidden", err)
	}
	selected, err := registry.SelectPlatformAgentModel(admin, SelectPlatformAgentModelRequest{GatewayID: "openai-prod", Model: "coding"})
	if err != nil || selected.GatewayID != "openai-prod" || selected.Model != "coding" || selected.Revision != 1 || selected.UpdatedBy != "admin" {
		t.Fatalf("SelectPlatformAgentModel() = %#v, %v", selected, err)
	}
	resolved, err := registry.ResolvePlatformAgentModel(t.Context())
	if err != nil || resolved.ModelID != "gpt-5-codex" || resolved.Secret != "platform-secret" || resolved.CredentialRevision != 1 {
		t.Fatalf("ResolvePlatformAgentModel() = %#v, %v", resolved, err)
	}
	if _, err = registry.SelectPlatformAgentModel(admin, SelectPlatformAgentModelRequest{GatewayID: "openai-prod", Model: "coding", ExpectedRevision: 0}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale selection error = %v, want ErrRevisionConflict", err)
	}
}

func TestDeveloperAgentCLIProfilesAreAdminManagedProtocolCheckedAndCASProtected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "g.json")
	registry, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", Roles: []identity.Role{identity.RoleWorkspaceAdmin}})
	if _, err = registry.Save(admin, SaveRequest{Gateway: testGateway()}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ConfigureDeveloperAgentCLIProfile(member, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: true, GatewayID: "openai-prod", Model: "coding"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member ConfigureDeveloperAgentCLIProfile() error = %v, want ErrForbidden", err)
	}
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: "openai-prod", APIKey: "platform-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "claude", Enabled: true, GatewayID: "openai-prod", Model: "coding"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Claude with Responses model error = %v, want ErrInvalid", err)
	}
	configured, err := registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: true, GatewayID: "openai-prod", Model: "coding"})
	if err != nil || configured.Revision != 1 || configured.UpdatedBy != "admin" {
		t.Fatalf("ConfigureDeveloperAgentCLIProfile() = %#v, %v", configured, err)
	}
	profiles, err := registry.ListDeveloperAgentCLIProfiles(admin)
	if err != nil || len(profiles) != 3 || profiles[0].CLIID != configured.CLIID || profiles[0].Revision != configured.Revision || profiles[0].Status != "available" {
		t.Fatalf("ListDeveloperAgentCLIProfiles() = %#v, %v", profiles, err)
	}
	if _, err = registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: false, GatewayID: "openai-prod", Model: "coding", ExpectedRevision: 0}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale ConfigureDeveloperAgentCLIProfile() error = %v, want ErrRevisionConflict", err)
	}
	reloaded, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	profiles, err = reloaded.ListDeveloperAgentCLIProfiles(admin)
	if err != nil || len(profiles) != 3 || profiles[0].CLIID != configured.CLIID || profiles[0].Revision != configured.Revision {
		t.Fatalf("reloaded ListDeveloperAgentCLIProfiles() = %#v, %v", profiles, err)
	}
}

func TestDeveloperAgentCLIProfileAcceptsSupportedNonDefaultProtocol(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.Protocol = runnerv1.ModelProtocolAnthropicMessages
	model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses}
	gateway.Models["coding"] = model
	if _, err := registry.Save(admin, SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "platform-secret"}); err != nil {
		t.Fatal(err)
	}
	profile, err := registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: true, GatewayID: gateway.ID, Model: "coding"})
	if err != nil || profile.Status != "available" || profile.Revision != 1 {
		t.Fatalf("ConfigureDeveloperAgentCLIProfile() = %#v, %v", profile, err)
	}
	profiles, err := registry.ListDeveloperAgentCLIProfiles(admin)
	if err != nil || len(profiles) != 3 || profiles[0].CLIID != "codex" || profiles[0].Status != "available" {
		t.Fatalf("ListDeveloperAgentCLIProfiles() = %#v, %v", profiles, err)
	}
	if _, err := registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: false, ExpectedRevision: 0}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale disable error = %v", err)
	}
	profile, err = registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: false, ExpectedRevision: 1})
	if err != nil || profile.Status != "disabled" || profile.Revision != 2 {
		t.Fatalf("disable = %#v, %v", profile, err)
	}
}

func TestEmbeddingGatewayIsIndependentFromLLMGateway(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	llm, err := registry.Save(admin, SaveRequest{Gateway: testGateway()})
	if err != nil {
		t.Fatal(err)
	}
	embedding, err := registry.SaveEmbedding(admin, SaveRequest{Gateway: Gateway{ID: "platform-embedding", Name: "Embedding Gateway", BaseURL: "https://embedding.example.com/v1", Models: map[string]Model{"legacy-alias": {ProviderID: "openai", ModelID: "BAAI/bge-m3", EmbeddingDimension: 1024}}}})
	if err != nil {
		t.Fatal(err)
	}
	if llm.Kind != GatewayKindLLM || embedding.Kind != GatewayKindEmbedding {
		t.Fatalf("gateway kinds = %q, %q", llm.Kind, embedding.Kind)
	}
	if values, listErr := registry.ListAdmin(admin); listErr != nil || len(values) != 1 || values[0].ID != llm.ID {
		t.Fatalf("ListAdmin() = %#v, %v", values, listErr)
	}
	if values, listErr := registry.ListEmbeddingAdmin(admin); listErr != nil || len(values) != 1 || values[0].ID != embedding.ID || values[0].Models["BAAI/bge-m3"].EmbeddingDimension != 1024 {
		t.Fatalf("ListEmbeddingAdmin() = %#v, %v", values, listErr)
	}
	if _, exists := embedding.Models["legacy-alias"]; exists {
		t.Fatalf("embedding gateway retained a logical alias: %#v", embedding.Models)
	}
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: embedding.ID, APIKey: "wrong-boundary"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LLM credential accepted embedding gateway: %v", err)
	}
	if _, err = registry.SetEmbeddingPlatform(admin, SetPlatformCredentialRequest{GatewayID: embedding.ID, APIKey: "embedding-platform"}); err != nil {
		t.Fatal(err)
	}
	seedLegacyWorkspaceEmbedding(t, registry, "workspace-a", embedding.ID, "embedding-workspace", 0)
	resolved, err := registry.ResolveWorkspaceEmbeddingAt(t.Context(), "workspace-a", ModelRef{GatewayID: embedding.ID, Model: "BAAI/bge-m3"}, 0)
	if err != nil || resolved.Model != "BAAI/bge-m3" || resolved.ModelID != "BAAI/bge-m3" || resolved.Secret != "embedding-workspace" || resolved.BaseURL != "https://embedding.example.com/v1" {
		t.Fatalf("embedding resolved = %#v, %v", resolved, err)
	}
}

func TestListAvailableProjectsGatewayBaseURLForMember(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	_, err = registry.Save(admin, SaveRequest{Gateway: Gateway{
		ID: "platform", Name: "Platform Gateway", BaseURL: "https://gateway.example/v1",
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
		Models:    map[string]Model{"coding": {ProviderID: "compatible", ModelID: "coding", Protocol: runnerv1.ModelProtocolOpenAIResponses, BaseURL: "https://model.example/v1"}},
	}})
	if err != nil {
		t.Fatal(err)
	}

	member := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "member"})
	available, err := registry.ListAvailable(member)
	if err != nil {
		t.Fatal(err)
	}
	if len(available) != 1 || available[0].BaseURL != "https://gateway.example/v1" {
		t.Fatalf("ListAvailable() = %#v, want the configured gateway base URL", available)
	}
}

func TestBootstrapBuiltinEmbeddingCreatesEncryptedGatewayOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "g.json")
	registry, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	created, err := registry.BootstrapBuiltinEmbedding(t.Context(), BuiltinEmbeddingConfig{BaseURL: "http://embedding.test.svc:8080/v1", APIKey: "deployment-embedding-secret"})
	if err != nil || !created {
		t.Fatalf("BootstrapBuiltinEmbedding() = %t, %v", created, err)
	}
	gateway, err := registry.repository.GetGateway(t.Context(), builtinEmbeddingGatewayID)
	if err != nil || gateway.Kind != GatewayKindEmbedding || gateway.BaseURL != "http://embedding.test.svc:8080/v1" || gateway.Models[builtinEmbeddingModelID].EmbeddingDimension != builtinEmbeddingDimension {
		t.Fatalf("gateway = %#v, %v", gateway, err)
	}
	credential, err := registry.repository.GetPlatformCredential(t.Context(), builtinEmbeddingGatewayID, 0)
	if err != nil || !credential.Configured || credential.Ciphertext == "deployment-embedding-secret" || credential.WrappedDEK == "" {
		t.Fatalf("credential = %#v, %v", credential, err)
	}
	if plaintext, openErr := registry.resolveCurrentPlatformCredential(t.Context(), builtinEmbeddingGatewayID); openErr != nil || plaintext != "deployment-embedding-secret" {
		t.Fatalf("resolved credential = %q, %v", plaintext, openErr)
	}
	content, err := os.ReadFile(path)
	if err != nil || bytes.Contains(content, []byte("deployment-embedding-secret")) {
		t.Fatalf("persisted bootstrap leaked API key: read err=%v", err)
	}
	created, err = registry.BootstrapBuiltinEmbedding(t.Context(), BuiltinEmbeddingConfig{BaseURL: "http://changed.test/v1", APIKey: "changed-secret"})
	if err != nil || created {
		t.Fatalf("repeated BootstrapBuiltinEmbedding() = %t, %v", created, err)
	}
	gateway, _ = registry.repository.GetGateway(t.Context(), builtinEmbeddingGatewayID)
	if gateway.BaseURL != "http://embedding.test.svc:8080/v1" {
		t.Fatalf("repeated bootstrap overwrote gateway: %#v", gateway)
	}
}

func TestBootstrapBuiltinEmbeddingPreservesExistingEmbeddingAndRejectsPartialConfig(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.BootstrapBuiltinEmbedding(t.Context(), BuiltinEmbeddingConfig{BaseURL: "http://embedding.test/v1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("partial config error = %v, want ErrInvalid", err)
	}
	if _, err = registry.BootstrapBuiltinEmbedding(t.Context(), BuiltinEmbeddingConfig{APIKey: "secret"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("partial config error = %v, want ErrInvalid", err)
	}
	if _, err = registry.SaveEmbedding(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin}), SaveRequest{Gateway: Gateway{ID: "external-embedding", Name: "External", BaseURL: "https://embedding.example/v1", Models: map[string]Model{"vendor/model": {ProviderID: "vendor", ModelID: "vendor/model", EmbeddingDimension: 768}}}}); err != nil {
		t.Fatal(err)
	}
	created, err := registry.BootstrapBuiltinEmbedding(t.Context(), BuiltinEmbeddingConfig{BaseURL: "http://embedding.test/v1", APIKey: "secret"})
	if err != nil || !created {
		t.Fatalf("existing embedding bootstrap = %t, %v", created, err)
	}
	if _, err = registry.repository.GetGateway(t.Context(), builtinEmbeddingGatewayID); err != nil {
		t.Fatalf("builtin gateway exists after preserving external config: %v", err)
	}
}

func TestBootstrapBuiltinEmbeddingPreservesOccupiedID(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	if _, err = registry.Save(admin, SaveRequest{Gateway: Gateway{ID: builtinEmbeddingGatewayID, Name: "占用的 LLM Gateway", BaseURL: "https://gateway.example/v1", Models: map[string]Model{"coding": {ProviderID: "openai", ModelID: "gpt-5", Protocol: runnerv1.ModelProtocolOpenAIResponses}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.BootstrapBuiltinEmbedding(t.Context(), BuiltinEmbeddingConfig{BaseURL: "http://embedding.test/v1", APIKey: "secret"}); err != nil {
		t.Fatalf("occupied built-in ID error = %v, want ErrRevisionConflict", err)
	}
	if _, credentialErr := registry.repository.GetPlatformCredential(t.Context(), builtinEmbeddingGatewayID, 0); !errors.Is(credentialErr, ErrNotFound) {
		t.Fatalf("LLM ID collision wrote an Embedding credential: %v", credentialErr)
	}
}

func TestBootstrapBuiltinEmbeddingIsConcurrentAndAtomicOnPersistenceFailure(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	const workers = 12
	results := make(chan bool, workers)
	errs := make(chan error, workers)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			created, callErr := registry.BootstrapBuiltinEmbedding(context.Background(), BuiltinEmbeddingConfig{BaseURL: "http://embedding.test/v1", APIKey: "secret"})
			results <- created
			errs <- callErr
		}()
	}
	group.Wait()
	close(results)
	close(errs)
	createdCount := 0
	for created := range results {
		if created {
			createdCount++
		}
	}
	for callErr := range errs {
		if callErr != nil {
			t.Fatalf("concurrent BootstrapBuiltinEmbedding() error = %v", callErr)
		}
	}
	if createdCount != 1 {
		t.Fatalf("concurrent creation count = %d, want 1", createdCount)
	}

	failingBase, err := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	failing := &Registry{repository: failingBootstrapRepository{FileRepository: failingBase.repository.(*FileRepository)}, keys: failingBase.keys, now: failingBase.now}
	if _, err = failing.BootstrapBuiltinEmbedding(t.Context(), BuiltinEmbeddingConfig{BaseURL: "http://embedding.test/v1", APIKey: "secret"}); err == nil {
		t.Fatal("BootstrapBuiltinEmbedding() succeeded despite repository failure")
	}
	if _, lookupErr := failing.repository.GetGateway(t.Context(), builtinEmbeddingGatewayID); !errors.Is(lookupErr, ErrNotFound) {
		t.Fatalf("failed bootstrap left gateway in memory: %v", lookupErr)
	}
	if _, lookupErr := failing.repository.GetPlatformCredential(t.Context(), builtinEmbeddingGatewayID, 0); !errors.Is(lookupErr, ErrNotFound) {
		t.Fatalf("failed bootstrap left credential in memory: %v", lookupErr)
	}
}

type failingBootstrapRepository struct{ *FileRepository }

func (failingBootstrapRepository) BootstrapBuiltinEmbedding(context.Context, Gateway, encryptedPlatformCredential) (bool, error) {
	return false, errors.New("injected bootstrap persistence failure")
}

func TestModelInputModalitiesNormalizationAndValidation(t *testing.T) {
	g := testGateway()
	m := g.Models["coding"]
	m.InputModalities = []string{"image"}
	g.Models["coding"] = m
	normalized, err := normalizeGateway(g)
	if err != nil || validateGateway(normalized) != nil {
		t.Fatalf("valid inputModalities rejected: %+v, err=%v", normalized, err)
	}
	if want := []string{"text", "image"}; len(normalized.Models["coding"].InputModalities) != 2 || normalized.Models["coding"].InputModalities[0] != want[0] || normalized.Models["coding"].InputModalities[1] != want[1] {
		t.Fatalf("normalized inputModalities = %#v, want %#v", normalized.Models["coding"].InputModalities, want)
	}
	resolved := resolvedModel(normalized, normalized.Models["coding"], "coding", 1, CredentialSourcePlatform, "secret")
	if len(resolved.InputModalities) != 2 || resolved.InputModalities[1] != "image" {
		t.Fatalf("resolved inputModalities = %#v", resolved.InputModalities)
	}
	bad := testGateway()
	bm := bad.Models["coding"]
	bm.InputModalities = []string{"audio"}
	bad.Models["coding"] = bm
	if _, err := normalizeGateway(bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid modality err = %v, want ErrInvalid", err)
	}
	emb := Gateway{ID: "embed-gw", Kind: GatewayKindEmbedding, Source: GatewaySourceCustom, Name: "Embed", BaseURL: "https://embed.example/v1", Models: map[string]Model{"bge-m3": {ProviderID: "compatible", ModelID: "bge-m3", EmbeddingDimension: 1024, InputModalities: []string{"text", "image"}}}}
	if normalizedEmb, err := normalizeGateway(emb); err != nil || !errors.Is(validateGateway(normalizedEmb), ErrInvalid) {
		t.Fatalf("expected embedding inputModalities to be rejected")
	}
}

func testGateway() Gateway {
	return Gateway{ID: "openai-prod", Name: "OpenAI production", BaseURL: "https://gateway.example.com/v1", Models: map[string]Model{"coding": {ProviderID: "openai", ModelID: "gpt-5-codex", Protocol: runnerv1.ModelProtocolOpenAIResponses, Pricing: llmcost.Prices{Input: 2, Output: 8}}}}
}
func testKey() []byte { return []byte("0123456789abcdef0123456789abcdef") }

func BenchmarkNormalizeAndValidateGateway(b *testing.B) {
	gw := testGateway()
	b.ReportAllocs()
	for b.Loop() {
		normalized, err := normalizeGateway(gw)
		if err != nil {
			b.Fatal(err)
		}
		if err := validateGateway(normalized); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDiscoverModelsSingleflightCoalescesConcurrentRequests(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-5.6-sol"}]}`))
	}))
	defer server.Close()

	service, err := New(Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	service.httpClient = server.Client()
	adminCtx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin-1", Roles: []identity.Role{identity.RoleSystemAdmin}})

	const callers = 16
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Go(func() {
			models, callErr := service.DiscoverModels(adminCtx, DiscoverModelsRequest{BaseURL: server.URL, APIKey: "sk-shared"})
			if callErr == nil && len(models) != 1 {
				callErr = errors.New("unexpected model count")
			}
			errs <- callErr
		})
	}
	<-entered
	close(release)
	wg.Wait()
	close(errs)
	for callErr := range errs {
		if callErr != nil {
			t.Fatalf("DiscoverModels err = %v", callErr)
		}
	}
	if calls.Load() >= callers {
		t.Fatalf("expected Singleflight coalescing (<%d calls), got %d", callers, calls.Load())
	}
}
