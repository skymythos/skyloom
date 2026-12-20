package knowledge_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

type failedDefaultRepository struct {
	*knowledgetest.MemoryRepository
	fail bool
}

func (r *failedDefaultRepository) SavePlatformModel(ctx context.Context, model knowledge.PlatformModel, revision uint64) (knowledge.PlatformModel, error) {
	if r.fail {
		r.fail = false
		return knowledge.PlatformModel{}, errors.New("default storage unavailable")
	}
	return r.MemoryRepository.SavePlatformModel(ctx, model, revision)
}

func embeddingServiceFixture(t *testing.T) (*knowledge.Service, *llmgateway.Registry, context.Context, string) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Embedding-Key") != "test-only-value" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"vendor/original"}]}`))
			return
		}
		if r.URL.Path != "/v1/embeddings" {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3,0.4]}]}`))
	}))
	t.Cleanup(upstream.Close)
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte(strings.Repeat("k", 32))})
	if err != nil {
		t.Fatal(err)
	}
	service, err := knowledge.New(knowledge.Config{Repository: knowledgetest.NewMemoryRepository(), Backend: &testBackend{}, Cipher: testCipher{}, GatewayModels: registry})
	if err != nil {
		t.Fatal(err)
	}
	ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin, Status: iam.UserActive})
	return service, registry, ctx, upstream.URL + "/v1/embeddings"
}

func TestPlatformEmbeddingMinimalFieldsInitializeDefaultAndPreserveInternalIdentity(t *testing.T) {
	service, _, ctx, endpoint := embeddingServiceFixture(t)
	admin := knowledge.Principal{SubjectID: "admin", SystemAdmin: true}
	view, err := service.SavePlatformEmbeddingService(ctx, admin, knowledge.SavePlatformEmbeddingServiceInput{BaseURL: endpoint, HeaderKey: "X-Embedding-Key", HeaderValue: "test-only-value"})
	if err != nil || !view.Configured || view.Revision != 1 || view.CredentialRevision != 1 || view.BaseURL != strings.TrimSuffix(endpoint, "/embeddings") {
		t.Fatalf("view=%+v err=%v", view, err)
	}
	values, err := knowledge.GetRepository(service).ListPlatformModels(ctx)
	if err != nil || len(values) != 1 || values[0].GatewayModel != "vendor/original" || values[0].Parameters.EmbeddingDimension != 4 || !values[0].Default {
		t.Fatalf("models=%+v err=%v", values, err)
	}
	payload, _ := json.Marshal(view)
	if strings.Contains(string(payload), "test-only-value") || strings.Contains(string(payload), "vendor/original") || strings.Contains(string(payload), "dimension") {
		t.Fatalf("internal data exposed: %s", payload)
	}
	_, err = service.SavePlatformEmbeddingService(ctx, admin, knowledge.SavePlatformEmbeddingServiceInput{BaseURL: view.BaseURL, HeaderKey: view.HeaderKey, ExpectedRevision: view.Revision, ExpectedCredentialRevision: view.CredentialRevision})
	if err != nil {
		t.Fatalf("same-target credential reuse failed: %v", err)
	}
	after, _ := knowledge.GetRepository(service).ListPlatformModels(ctx)
	if len(after) != 1 || after[0].ID != values[0].ID || after[0].GatewayModel != values[0].GatewayModel || after[0].Revision != values[0].Revision {
		t.Fatalf("default identity changed: %+v", after)
	}
}

func TestPlatformEmbeddingPartialSaveRefetchesCurrentCASAndCanRetry(t *testing.T) {
	service, _, ctx, endpoint := embeddingServiceFixture(t)
	knowledge.SetRepository(service, &failedDefaultRepository{MemoryRepository: knowledgetest.NewMemoryRepository(), fail: true})
	admin := knowledge.Principal{SubjectID: "admin", SystemAdmin: true}
	input := knowledge.SavePlatformEmbeddingServiceInput{BaseURL: endpoint, HeaderKey: "X-Embedding-Key", HeaderValue: "test-only-value"}
	if _, err := service.SavePlatformEmbeddingService(ctx, admin, input); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("partial save was reported successful: %v", err)
	}
	view, err := service.GetPlatformEmbeddingService(ctx, admin)
	if err != nil || view.Revision != 1 || view.CredentialRevision != 1 || !view.Configured {
		t.Fatalf("current versions=%+v err=%v", view, err)
	}
	if _, err = service.SavePlatformEmbeddingService(ctx, admin, input); !errors.Is(err, llmgateway.ErrRevisionConflict) {
		t.Fatalf("stale CAS accepted: %v", err)
	}
	input.ExpectedRevision, input.ExpectedCredentialRevision = view.Revision, view.CredentialRevision
	if _, err = service.SavePlatformEmbeddingService(ctx, admin, input); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
}

func TestPlatformEmbeddingRejectsCrossTargetCredentialReuseAndNonAdmin(t *testing.T) {
	service, _, ctx, endpoint := embeddingServiceFixture(t)
	admin := knowledge.Principal{SubjectID: "admin", SystemAdmin: true}
	view, err := service.SavePlatformEmbeddingService(ctx, admin, knowledge.SavePlatformEmbeddingServiceInput{BaseURL: endpoint, HeaderKey: "X-Embedding-Key", HeaderValue: "test-only-value"})
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []knowledge.SavePlatformEmbeddingServiceInput{
		{BaseURL: "https://other.test/v1", HeaderKey: view.HeaderKey, ExpectedRevision: view.Revision, ExpectedCredentialRevision: view.CredentialRevision},
		{BaseURL: view.BaseURL, HeaderKey: "Other-Key", ExpectedRevision: view.Revision, ExpectedCredentialRevision: view.CredentialRevision},
	} {
		if _, err = service.SavePlatformEmbeddingService(ctx, admin, input); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
			t.Fatalf("credential reused across target: %v", err)
		}
	}
	if _, err = service.GetPlatformEmbeddingService(ctx, knowledge.Principal{SubjectID: "operator", PlatformOperator: true}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("operator read=%v", err)
	}
	for _, url := range []string{"https://user:pass@example.test/v1", "https://example.test/v1?key=secret", "file:///tmp/embedding"} {
		if _, err = service.SavePlatformEmbeddingService(ctx, admin, knowledge.SavePlatformEmbeddingServiceInput{BaseURL: url}); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("URL %s accepted: %v", url, err)
		}
	}
}

type builtinEmbeddingRegistry struct {
	fixedGatewayModels
	available bool
}

func (r *builtinEmbeddingRegistry) EmbeddingOptions(context.Context) (llmgateway.EmbeddingGatewayOptions, error) {
	return llmgateway.EmbeddingGatewayOptions{Builtin: llmgateway.BuiltinEmbeddingOption{Available: r.available, GatewayID: r.embedding.ID}}, nil
}
func (r *builtinEmbeddingRegistry) ListEmbeddingAdmin(context.Context) ([]llmgateway.Gateway, error) {
	return []llmgateway.Gateway{r.embedding}, nil
}
func (*builtinEmbeddingRegistry) StatusEmbeddingPlatform(context.Context, string) ([]llmgateway.PlatformCredentialStatus, error) {
	return nil, nil
}
func (*builtinEmbeddingRegistry) SaveEmbeddingService(context.Context, llmgateway.SaveEmbeddingServiceRequest) (llmgateway.SaveEmbeddingServiceResult, error) {
	return llmgateway.SaveEmbeddingServiceResult{}, knowledge.ErrInvalid
}

func TestPlatformEmbeddingUnavailableBuiltinCannotClaimEnabled(t *testing.T) {
	f := newPlatformAdminFixture(t)
	registry := &builtinEmbeddingRegistry{fixedGatewayModels: fixedGatewayModels{embedding: llmgateway.Gateway{ID: "builtin", Source: llmgateway.GatewaySourceBuiltin, Models: map[string]llmgateway.Model{"original": {ModelID: "original", EmbeddingDimension: 4}}}}}
	knowledge.SetGatewayModels(f.service, registry)
	if _, err := f.repository.SavePlatformModel(t.Context(), knowledge.PlatformModel{ID: "default", GatewayID: "builtin", GatewayModel: "original", Default: true, Type: knowledge.DataPlaneModelEmbedding, Parameters: knowledge.DataPlaneModelParameters{EmbeddingDimension: 4}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.GetPlatformEmbeddingService(t.Context(), f.admin); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("unavailable builtin reported enabled: %v", err)
	}
	registry.available = true
	view, err := f.service.GetPlatformEmbeddingService(t.Context(), f.admin)
	if err != nil || !view.BuiltinEnabled || !view.Configured || view.BaseURL != "" {
		t.Fatalf("builtin view=%+v err=%v", view, err)
	}
}

func TestResolveCurrentPlatformEmbeddingSupportsConfiguredDefaultAndBuiltinFallback(t *testing.T) {
	service, _, ctx, endpoint := embeddingServiceFixture(t)
	if _, err := service.ResolveCurrentPlatformEmbedding(ctx); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("unconfigured embedding=%v", err)
	}
	admin := knowledge.Principal{SubjectID: "admin", SystemAdmin: true}
	if _, err := service.SavePlatformEmbeddingService(ctx, admin, knowledge.SavePlatformEmbeddingServiceInput{BaseURL: endpoint, HeaderKey: "X-Embedding-Key", HeaderValue: "test-only-value"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := service.ResolveCurrentPlatformEmbedding(t.Context())
	if err != nil || resolved.ModelID != "vendor/original" || resolved.Dimension != 4 || resolved.AuthHeaderKey != "X-Embedding-Key" || resolved.AuthHeaderValue != "test-only-value" {
		t.Fatalf("resolved=%+v err=%v", resolved, err)
	}
}
