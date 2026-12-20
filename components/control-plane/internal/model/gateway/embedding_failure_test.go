package llmgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestEmbeddingSaveValidationReuseAndDimensionFailures(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1,2,3]}]}`))
	}))
	defer server.Close()
	gateway := embeddingGatewayAt(server.URL)
	input := EmbeddingCredentialInput{APIKey: "saved-secret"}
	saved, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: gateway, Credential: &input})
	if err != nil {
		t.Fatal(err)
	}
	reused, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: saved.Gateway, ExpectedRevision: 1})
	if err != nil || reused.Credential.Revision != 1 {
		t.Fatalf("reuse saved key: %v", err)
	}
	if _, err = registry.SaveEmbeddingConnection(t.Context(), SaveEmbeddingConnectionRequest{}); !errors.Is(err, ErrForbidden) {
		t.Fatal("anonymous save allowed")
	}
	invalid := gateway
	invalid.Source = "unknown"
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: invalid}); !errors.Is(err, ErrInvalid) {
		t.Fatal("invalid source accepted")
	}
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: gateway}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("stale gateway accepted")
	}
	badInput := EmbeddingCredentialInput{HeaderKey: "Host", HeaderValue: "bad"}
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: saved.Gateway, ExpectedRevision: 1, Credential: &badInput}); !errors.Is(err, ErrInvalid) {
		t.Fatal("invalid credential accepted")
	}
	wrongRevision := EmbeddingCredentialInput{ExpectedRevision: 9}
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: saved.Gateway, ExpectedRevision: 1, Credential: &wrongRevision}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("stale blank credential accepted")
	}
	changed := saved.Gateway
	changed.Models = cloneModels(changed.Models)
	model := changed.Models["vendor/embed"]
	model.EmbeddingDimension = 5
	changed.Models[model.ModelID] = model
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: changed, ExpectedRevision: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatal("dimension mismatch accepted")
	}
	model.EmbeddingDimension = 3
	model.BaseURL = "https://different.test"
	changed.Models[model.ModelID] = model
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: changed, ExpectedRevision: 1}); err == nil {
		t.Fatal("model endpoint bypass accepted")
	}
	fresh := gateway
	fresh.ID = "no-credential"
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: fresh}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal("missing credential accepted")
	}
}
func TestEmbeddingResolutionRejectsInvalidMissingAndRevoked(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	references := []ModelRef{{GatewayID: "bad id", Model: "vendor/embed"}, {GatewayID: "missing", Model: "vendor/embed"}}
	for _, reference := range references {
		if _, err := registry.ResolvePlatformEmbeddingAt(ctx, reference, 0); err == nil {
			t.Fatal("invalid reference resolved")
		}
	}
	gateway, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt("https://custom.test")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ResolvePlatformEmbeddingAt(ctx, ModelRef{GatewayID: gateway.ID, Model: "missing"}, 0); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing model resolved")
	}
	if _, err = registry.ResolvePlatformEmbeddingAt(ctx, ModelRef{GatewayID: gateway.ID, Model: "vendor/embed"}, 0); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal("missing credential resolved")
	}
	_, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gateway.ID, HeaderKey: "X-Key", HeaderValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.DeleteEmbeddingPlatform(ctx, DeletePlatformCredentialRequest{GatewayID: gateway.ID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ResolvePlatformEmbeddingAt(ctx, ModelRef{GatewayID: gateway.ID, Model: "vendor/embed"}, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal("revoked credential resolved")
	}
}
func TestEmbeddingDiscoveryFailureAndBuiltinProbe(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	status := http.StatusUnauthorized
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1,2,3]}]}`))
	}))
	defer server.Close()
	request := DiscoverModelsRequest{BaseURL: server.URL, HeaderKey: "X-Key", HeaderValue: "value"}
	if _, err := registry.DiscoverEmbeddingModels(t.Context(), request); !errors.Is(err, ErrForbidden) {
		t.Fatal("anonymous discovery allowed")
	}
	if _, err := registry.DiscoverEmbeddingModels(ctx, request); !errors.Is(err, ErrDiscoveryUnauthorized) {
		t.Fatal("upstream unauthorized masked")
	}
	status = http.StatusBadGateway
	if _, err := registry.DiscoverEmbeddingModels(ctx, request); !errors.Is(err, ErrDiscoveryFailed) {
		t.Fatal("upstream failure masked")
	}
	request.BaseURL = "invalid"
	if _, err := registry.DiscoverEmbeddingModels(ctx, request); !errors.Is(err, ErrInvalid) {
		t.Fatal("invalid target accepted")
	}
	if _, err := registry.DiscoverEmbeddingModels(ctx, DiscoverModelsRequest{GatewayID: "missing", BaseURL: server.URL}); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing gateway accepted")
	}
	status = http.StatusOK
	if _, err := registry.BootstrapBuiltinEmbedding(ctx, BuiltinEmbeddingConfig{BaseURL: server.URL, APIKey: "builtin-key"}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{GatewayID: builtinEmbeddingGatewayID, ModelID: builtinEmbeddingModelID}); err != nil {
		t.Fatal(err)
	}
	registry.builtinMu.Lock()
	registry.builtinBaseURL = ""
	registry.builtinMu.Unlock()
	if _, err := registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{GatewayID: builtinEmbeddingGatewayID, ModelID: builtinEmbeddingModelID}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal("removed deployment still probed")
	}
}
func TestEmbeddingFileTransactionCancellationAndPersistenceFailure(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	repository := registry.repository.(*FileRepository)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	gateway := embeddingGatewayAt("https://custom.test")
	if _, _, err := repository.SaveEmbeddingConnection(ctx, gateway, 0, nil, 0, false); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled save succeeded")
	}
	if _, err := repository.BootstrapBuiltinEmbedding(ctx, gateway, encryptedPlatformCredential{}); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled bootstrap succeeded")
	}
	if _, _, err := repository.SaveEmbeddingConnection(t.Context(), gateway, 2, nil, 0, false); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("repository stale CAS succeeded")
	}
	broken := filepath.Join(t.TempDir(), "not-directory")
	if err := os.WriteFile(broken, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	repository.path = filepath.Join(broken, "gateway.json")
	if _, _, err := repository.SaveEmbeddingConnection(t.Context(), gateway, 0, nil, 0, false); err == nil {
		t.Fatal("broken persistence succeeded")
	}
	if _, err := repository.GetGateway(t.Context(), gateway.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("failed persistence published gateway")
	}
}

func TestLLMDiscoveryCannotReuseEmbeddingOrChangedEndpointCredential(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	var calls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); _, _ = w.Write([]byte(`{"data":[]}`)) }))
	defer target.Close()
	embedding, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt("https://embedding.test")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: embedding.ID, HeaderKey: "X-Key", HeaderValue: "embedding-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.DiscoverModels(ctx, DiscoverModelsRequest{GatewayID: embedding.ID, BaseURL: target.URL}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LLM discovered embedding source: %v", err)
	}
	llm, err := registry.Save(ctx, SaveRequest{Gateway: testGateway()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(ctx, SetPlatformCredentialRequest{GatewayID: llm.ID, APIKey: "llm-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.DiscoverModels(ctx, DiscoverModelsRequest{GatewayID: llm.ID, BaseURL: target.URL}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("LLM reused credential for changed URL: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("rejected cross-source discovery still called upstream")
	}
}

func TestEmbeddingStagedModelReplacementAllowsUnavailableOldModel(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	var oldCalls, newCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if request.Model == "vendor/embed" {
			oldCalls.Add(1)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		newCalls.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1,2,3]}]}`))
	}))
	defer server.Close()
	old, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt(server.URL)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: old.ID, APIKey: "saved-key"}); err != nil {
		t.Fatal(err)
	}
	staged := old
	staged.Models = cloneModels(old.Models)
	staged.Models["vendor/new"] = Model{ProviderID: "vendor", ModelID: "vendor/new", EmbeddingDimension: 3}
	saved, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: staged, ExpectedRevision: old.Revision})
	if err != nil || len(saved.Gateway.Models) != 2 || oldCalls.Load() != 0 || newCalls.Load() != 1 {
		t.Fatalf("stage new model while preserving old binding: %v", err)
	}
	// Knowledge 默认切换由独立 API 完成后，清理旧目录项无需再访问下架模型。
	cleanup := saved.Gateway
	cleanup.Models = cloneModels(cleanup.Models)
	delete(cleanup.Models, "vendor/embed")
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: cleanup, ExpectedRevision: saved.Gateway.Revision}); err != nil {
		t.Fatalf("cleanup old model: %v", err)
	}
	if oldCalls.Load() != 0 {
		t.Fatal("staged replacement probed unchanged old model")
	}
}
