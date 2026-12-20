package llmgateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestEmbeddingServiceDiscoversUniqueModelAndPreservesIdentityAndDimension(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	var catalogs atomic.Int32
	var dimension atomic.Int32
	dimension.Store(3)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Service-Key") != "first" && r.Header.Get("X-Service-Key") != "rotated" {
			t.Errorf("unexpected authorization")
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/v1/models" {
			catalogs.Add(1)
			_, _ = w.Write([]byte(`{"data":[{"id":"vendor/preserved"}]}`))
			return
		}
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("path=%s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "vendor/preserved" {
			t.Errorf("probe model=%s err=%v", body.Model, err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"embedding": make([]float64, dimension.Load())}}})
	}))
	defer upstream.Close()
	request := SaveEmbeddingServiceRequest{GatewayID: "custom-embedding", BaseURL: upstream.URL, Credential: EmbeddingCredentialInput{HeaderKey: "X-Service-Key", HeaderValue: "first"}}
	first, err := registry.SaveEmbeddingService(embeddingAdmin(t), request)
	if err != nil || first.ModelID != "vendor/preserved" || first.Gateway.Models[first.ModelID].EmbeddingDimension != 3 || first.Gateway.Revision != 1 || first.Credential.Revision != 1 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	request.ModelID, request.ExpectedRevision = first.ModelID, first.Gateway.Revision
	request.Credential.ExpectedRevision, request.Credential.HeaderValue = first.Credential.Revision, "rotated"
	second, err := registry.SaveEmbeddingService(embeddingAdmin(t), request)
	if err != nil || second.ModelID != first.ModelID || second.Credential.Revision != 2 || catalogs.Load() != 1 {
		t.Fatalf("second=%+v catalogs=%d err=%v", second, catalogs.Load(), err)
	}
	request.ExpectedRevision, request.Credential.ExpectedRevision = second.Gateway.Revision, second.Credential.Revision
	dimension.Store(4)
	if _, err = registry.SaveEmbeddingService(embeddingAdmin(t), request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("dimension mismatch saved: %v", err)
	}
	current, err := registry.GetEmbeddingAdmin(embeddingAdmin(t), request.GatewayID)
	if err != nil || current.Models[first.ModelID].EmbeddingDimension != 3 || current.Revision != second.Gateway.Revision {
		t.Fatalf("current=%+v err=%v", current, err)
	}
}

func TestEmbeddingServiceRejectsAmbiguityAndNonAdminWithoutSaving(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"id":"first"},{"id":"second"}]}`))
	}))
	defer upstream.Close()
	input := SaveEmbeddingServiceRequest{GatewayID: "custom-embedding", BaseURL: upstream.URL, Credential: EmbeddingCredentialInput{HeaderKey: "Authorization", HeaderValue: "Bearer private"}}
	operator := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "operator", PlatformRole: iam.PlatformRoleOperations})
	if _, err := registry.SaveEmbeddingService(operator, input); !errors.Is(err, ErrForbidden) || requests.Load() != 0 {
		t.Fatalf("operator requests=%d err=%v", requests.Load(), err)
	}
	if _, err := registry.SaveEmbeddingService(embeddingAdmin(t), input); !errors.Is(err, ErrEmbeddingModelAmbiguous) {
		t.Fatalf("ambiguous=%v", err)
	}
	if _, err := registry.GetEmbeddingAdmin(embeddingAdmin(t), input.GatewayID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial gateway saved: %v", err)
	}
	input.ExpectedRevision = 3
	if _, err := registry.SaveEmbeddingService(embeddingAdmin(t), input); !errors.Is(err, ErrRevisionConflict) || requests.Load() != 1 {
		t.Fatalf("CAS requests=%d err=%v", requests.Load(), err)
	}
}
