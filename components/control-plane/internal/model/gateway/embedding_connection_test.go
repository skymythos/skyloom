package llmgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func embeddingAdmin(t *testing.T) context.Context {
	t.Helper()
	return identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
}
func embeddingTestRegistry(t *testing.T, backend string) *Registry {
	t.Helper()
	if backend == "file" {
		value, err := New(Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: testKey()})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	pool, _, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	keys, err := NewAESKeyProvider("test-v1", testKey())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(repository, keys)
}
func embeddingGatewayAt(url string) Gateway {
	return Gateway{ID: "custom-embedding", Source: GatewaySourceCustom, Name: "Custom", Kind: GatewayKindEmbedding, BaseURL: url, Models: map[string]Model{"vendor/embed": {ProviderID: "vendor", ModelID: "vendor/embed", EmbeddingDimension: 3}}}
}
func TestEmbeddingConnectionHeaderRoundTrip(t *testing.T) {
	for _, backend := range []string{"file", "postgres"} {
		t.Run(backend, func(t *testing.T) { testEmbeddingHeaderRoundTrip(t, embeddingTestRegistry(t, backend)) })
	}
}
func testEmbeddingHeaderRoundTrip(t *testing.T, registry *Registry) {
	t.Helper()
	ctx := embeddingAdmin(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Api-Key") != "Token custom-secret" {
			w.WriteHeader(401)
			return
		}
		if request.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"vendor/embed"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1,2,3]}]}`))
	}))
	defer server.Close()
	gateway := embeddingGatewayAt(server.URL)
	input := EmbeddingCredentialInput{HeaderKey: "x-api-key", HeaderValue: "Token custom-secret"}
	catalog, err := registry.DiscoverEmbeddingModels(ctx, DiscoverModelsRequest{BaseURL: server.URL, HeaderKey: input.HeaderKey, HeaderValue: input.HeaderValue})
	if err != nil || len(catalog) != 1 {
		t.Fatalf("discover: %v", err)
	}
	saved, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: gateway, Credential: &input})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Gateway.Revision != 1 || saved.Credential.Revision != 1 || saved.Credential.AuthMode != "header" || saved.Credential.HeaderKey != "X-Api-Key" {
		t.Fatalf("unexpected connection status: %#v", saved.Credential)
	}
	assertEmbeddingHeaderResolved(t, registry, 1)
	if _, err = registry.DiscoverEmbeddingModels(ctx, DiscoverModelsRequest{GatewayID: gateway.ID, BaseURL: server.URL}); err != nil {
		t.Fatal(err)
	}
	assertEmbeddingRedacted(t, registry)
	input.ExpectedRevision = 1
	rotated, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: saved.Gateway, ExpectedRevision: 1, Credential: &input})
	if err != nil || rotated.Gateway.Revision != 1 || rotated.Credential.Revision != 2 {
		t.Fatalf("key-only rotation revisions: gateway=%d credential=%d err=%v", rotated.Gateway.Revision, rotated.Credential.Revision, err)
	}
	assertEmbeddingHeaderResolved(t, registry, 1)
	changed := saved.Gateway
	changed.Name = "Must rollback"
	if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: changed, ExpectedRevision: 1, Credential: &input}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale credential CAS: %v", err)
	}
	current, readErr := registry.repository.GetGateway(ctx, saved.Gateway.ID)
	if readErr != nil || current.Name != saved.Gateway.Name || current.Revision != 1 {
		t.Fatal("credential CAS failure committed gateway change")
	}
	if file, ok := registry.repository.(*FileRepository); ok {
		reloaded, loadErr := New(Config{Path: file.path, EncryptionKey: testKey()})
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		assertEmbeddingHeaderResolved(t, reloaded, 2)
	}
}
func assertEmbeddingHeaderResolved(t *testing.T, registry *Registry, revision uint64) {
	t.Helper()
	resolved, err := registry.ResolvePlatformEmbeddingAt(t.Context(), ModelRef{GatewayID: "custom-embedding", Model: "vendor/embed"}, revision)
	if err != nil || resolved.AuthHeaderKey != "X-Api-Key" || resolved.AuthHeaderValue != "Token custom-secret" || resolved.Dimension != 3 {
		t.Fatalf("resolve header contract: %v", err)
	}
}
func assertEmbeddingRedacted(t *testing.T, registry *Registry) {
	t.Helper()
	status, err := registry.StatusEmbeddingPlatform(embeddingAdmin(t), "custom-embedding")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "custom-secret") {
		t.Fatal("status leaked header value")
	}
	if file, ok := registry.repository.(*FileRepository); ok {
		content, readErr := os.ReadFile(file.path)
		if readErr != nil || strings.Contains(string(content), "custom-secret") {
			t.Fatal("file storage leaked header value")
		}
	}
}

func TestEmbeddingConnectionFailsClosedWithoutSendingSecret(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1,2,3]}]}`))
	}))
	defer upstream.Close()
	gateway, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt(upstream.URL)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "legacy-secret"}); err != nil {
		t.Fatal(err)
	}
	request := ProbeEmbeddingRequest{GatewayID: gateway.ID, BaseURL: upstream.URL + "/changed", ModelID: "vendor/embed"}
	if _, err = registry.ProbeEmbedding(ctx, request); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("new URL reused key: %v", err)
	}
	if _, err = registry.DiscoverEmbeddingModels(ctx, DiscoverModelsRequest{GatewayID: gateway.ID, BaseURL: request.BaseURL}); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("new catalog URL reused key: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("changed URL sent an upstream request")
	}
	resolved, err := registry.ResolvePlatformEmbeddingAt(ctx, ModelRef{GatewayID: gateway.ID, Model: "vendor/embed"}, 1)
	if err != nil || resolved.AuthHeaderValue != "Bearer legacy-secret" {
		t.Fatalf("legacy bearer resolution: %v", err)
	}
	if _, err = registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{GatewayID: gateway.ID, BaseURL: gateway.BaseURL, ModelID: "vendor/embed"}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("saved bearer probe did not run")
	}
}
func TestEmbeddingHeaderValidationAndRedirectBoundary(t *testing.T) {
	invalid := []EmbeddingCredentialInput{
		{APIKey: "key", HeaderKey: "X-Key", HeaderValue: "value"},
		{HeaderKey: "Host", HeaderValue: "value"}, {HeaderKey: "Content-Type", HeaderValue: "value"},
		{HeaderKey: "X Key", HeaderValue: "value"}, {HeaderKey: "X-Key", HeaderValue: "value\r\n"},
		{HeaderKey: "X-Key"}, {HeaderValue: "value"}, {APIKey: "bad\nkey"},
	}
	for _, input := range invalid {
		if _, _, _, err := embeddingAuth(input); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid header accepted")
		}
	}
	registry := embeddingTestRegistry(t, "file")
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { leaked.Add(1); w.WriteHeader(200) }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	_, err := registry.DiscoverEmbeddingModels(embeddingAdmin(t), DiscoverModelsRequest{BaseURL: redirect.URL, HeaderKey: "X-Key", HeaderValue: "transient-secret"})
	if !errors.Is(err, ErrDiscoveryFailed) || leaked.Load() != 0 {
		t.Fatalf("redirect credential boundary: %v", err)
	}
}
