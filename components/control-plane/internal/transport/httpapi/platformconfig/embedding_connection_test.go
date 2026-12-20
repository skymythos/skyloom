package platformconfighttp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func embeddingHTTPRegistry(t *testing.T) *llmgateway.Registry {
	t.Helper()
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestEmbeddingConnectionHTTPRoundTrip(t *testing.T) {
	var probes atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Embedding-Key") != "fixture-header-secret" && r.Header.Get("Authorization") != "Bearer fixture-bearer" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/embeddings":
			probes.Add(1)
			_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3]}]}`))
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"embed-a"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	handler := New(Config{LLMGateways: embeddingHTTPRegistry(t)})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	payload := fmt.Sprintf(`{"gateway":{"id":"custom-embedding","source":"custom","name":"Custom Embedding","baseUrl":%q,"models":[{"modelId":"embed-a","providerId":"custom","embeddingDimension":3}]},"expectedRevision":0,"credential":{"headerKey":"X-Embedding-Key","headerValue":"fixture-header-secret","expectedRevision":0}}`, upstream.URL+"/v1")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/save-connection", payload, admin, ""), http.StatusBadRequest, "request.idempotency_key_required")
	recorder := serve(handler, http.MethodPost, "/api/v1/embedding-gateway/save-connection", payload, admin, "save-header")
	body := assertEnvelope(t, recorder, http.StatusOK, "ok")
	data := body.Data.(map[string]any)
	gateway := data["gateway"].(map[string]any)
	credential := data["credential"].(map[string]any)
	if gateway["revision"] != float64(1) || credential["revision"] != float64(1) || credential["authMode"] != "header" || credential["headerKey"] != "X-Embedding-Key" || probes.Load() != 1 {
		t.Fatalf("saved connection = %#v, probes = %d", data, probes.Load())
	}
	for _, path := range []string{"/api/v1/embedding-gateway/get", "/api/v1/embedding-credential/status", "/api/v1/embedding-gateway/options"} {
		result := serve(handler, http.MethodGet, path, "", admin, "")
		assertEnvelope(t, result, http.StatusOK, "ok")
		if strings.Contains(result.Body.String(), "fixture-header-secret") || strings.Contains(result.Body.String(), "headerValue") {
			t.Fatalf("response exposed secret field: %s", path)
		}
		if strings.HasSuffix(path, "/options") && strings.Contains(result.Body.String(), upstream.URL) {
			t.Fatal("options exposed upstream URL")
		}
	}
	for _, path := range []string{"/api/v1/embedding-gateway/discover-models", "/api/v1/embedding-gateway/probe"} {
		input := map[string]any{"gatewayId": "custom-embedding", "baseUrl": upstream.URL + "/v1"}
		if strings.HasSuffix(path, "/probe") {
			input["modelId"] = "embed-a"
		}
		encoded, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		assertEnvelope(t, serve(handler, http.MethodPost, path, string(encoded), admin, ""), http.StatusOK, "ok")
		input["baseUrl"] = upstream.URL + "/other"
		encoded, err = json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		assertEnvelope(t, serve(handler, http.MethodPost, path, string(encoded), admin, ""), http.StatusUnprocessableEntity, "gateway.credential_unavailable")
	}
	invalid := strings.ReplaceAll(strings.Replace(payload, `"X-Embedding-Key"`, `"Content-Type"`, 1), `"expectedRevision":0`, `"expectedRevision":1`)
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/save-connection", invalid, admin, "invalid-header"), http.StatusBadRequest, "http.invalid_request")
	legacy := `{"gatewayId":"custom-embedding","apiKey":"fixture-bearer","expectedRevision":1}`
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-credential/set", legacy, admin, "legacy-bearer"), http.StatusOK, "ok")
	probe := fmt.Sprintf(`{"gatewayId":"custom-embedding","baseUrl":%q,"modelId":"embed-a"}`, upstream.URL+"/v1")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/probe", probe, admin, ""), http.StatusOK, "ok")
}

func TestEmbeddingOptionsHTTPAuthorization(t *testing.T) {
	handler := New(Config{LLMGateways: embeddingHTTPRegistry(t)})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	ops := iam.Principal{SubjectID: "ops", PlatformRole: iam.PlatformRoleOperations}
	member := iam.Principal{SubjectID: "member"}
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/embedding-gateway/options", "", iam.Principal{}, ""), http.StatusUnauthorized, "auth.unauthenticated")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/embedding-gateway/options", "", member, ""), http.StatusForbidden, "auth.forbidden")
	for _, principal := range []iam.Principal{admin, ops} {
		body := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/embedding-gateway/options", "", principal, ""), http.StatusOK, "ok")
		builtin := body.Data.(map[string]any)["builtin"].(map[string]any)
		if builtin["available"] != false || builtin["unavailableReason"] != "not_configured" {
			t.Fatalf("unconfigured options = %#v", builtin)
		}
	}
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/embedding-gateway/options?unexpected=1", "", admin, ""), http.StatusBadRequest, "http.invalid_request")
}

func TestLLMGatewayRejectsEmbeddingHeaderInputs(t *testing.T) {
	handler := New(Config{LLMGateways: embeddingHTTPRegistry(t)})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	for _, path := range []string{"/api/v1/llm-gateway/discover-models", "/api/v1/platform-llm-credential/set"} {
		input := `{"gatewayId":"test","headerKey":"X-Key","headerValue":"fixture-header-secret"}`
		assertEnvelope(t, serve(handler, http.MethodPost, path, input, admin, "legacy"), http.StatusBadRequest, "http.invalid_request")
	}
}

func TestEmbeddingBuiltinOptionsHideDeploymentConnection(t *testing.T) {
	registry := embeddingHTTPRegistry(t)
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	ctx := iam.WithPrincipal(t.Context(), admin)
	created, err := registry.BootstrapBuiltinEmbedding(ctx, llmgateway.BuiltinEmbeddingConfig{BaseURL: "https://private-embedding.example/v1", APIKey: "builtin-fixture-secret"})
	if err != nil || !created {
		t.Fatalf("bootstrap = %v, %v", created, err)
	}
	handler := New(Config{LLMGateways: registry})
	recorder := serve(handler, http.MethodGet, "/api/v1/embedding-gateway/options", "", admin, "")
	body := assertEnvelope(t, recorder, http.StatusOK, "ok")
	builtin := body.Data.(map[string]any)["builtin"].(map[string]any)
	if builtin["available"] != true || len(builtin["models"].([]any)) != 1 {
		t.Fatalf("builtin option = %#v", builtin)
	}
	if strings.Contains(recorder.Body.String(), "private-embedding.example") || strings.Contains(recorder.Body.String(), "builtin-fixture-secret") {
		t.Fatal("builtin options exposed deployment connection")
	}
}

func TestEmbeddingConnectionRejectsMalformedProjection(t *testing.T) {
	handler := New(Config{LLMGateways: embeddingHTTPRegistry(t)})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	for _, payload := range []string{
		`{"unexpected":true}`,
		`{"gateway":{"models":[{"modelId":""}]}}`,
		`{"gateway":{"models":[{"modelId":"same"},{"modelId":"same"}]}}`,
	} {
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/save-connection", payload, admin, "invalid"), http.StatusBadRequest, "http.invalid_request")
	}
}

func TestEmbeddingLegacySavePreservesSourceProjection(t *testing.T) {
	handler := New(Config{LLMGateways: embeddingHTTPRegistry(t)})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	payload := `{"gateway":{"id":"custom-embedding","name":"Custom","baseUrl":"https://embedding.example/v1","models":[{"modelId":"embed-a","providerId":"custom","embeddingDimension":3}]},"expectedRevision":0}`
	body := assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/save", payload, admin, "legacy-save"), http.StatusCreated, "ok")
	if body.Data.(map[string]any)["source"] != "custom" {
		t.Fatalf("source = %#v", body.Data)
	}
	invalidLLM := strings.Replace(payload, `"id":"custom-embedding"`, `"id":"custom-embedding","source":"custom"`, 1)
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/llm-gateway/save", invalidLLM, admin, "reject-source"), http.StatusBadRequest, "http.invalid_request")
}

func TestLLMDiscoveryRejectsEmbeddingCredentialWithoutCallingUpstreams(t *testing.T) {
	var embeddingCalls, otherCalls atomic.Int32
	embedding := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		embeddingCalls.Add(1)
		if r.Header.Get("X-Embedding-Key") != "fixture-isolated-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3]}]}`))
	}))
	defer embedding.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		otherCalls.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"id":"unexpected-model"}]}`))
	}))
	defer other.Close()
	handler := New(Config{LLMGateways: embeddingHTTPRegistry(t)})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	payload := fmt.Sprintf(`{"gateway":{"id":"custom-embedding","source":"custom","name":"Custom","baseUrl":%q,"models":[{"modelId":"embed-a","providerId":"custom","embeddingDimension":3}]},"expectedRevision":0,"credential":{"headerKey":"X-Embedding-Key","headerValue":"fixture-isolated-secret","expectedRevision":0}}`, embedding.URL+"/v1")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/save-connection", payload, admin, "save-isolated"), http.StatusOK, "ok")
	if embeddingCalls.Load() != 1 {
		t.Fatalf("save probes = %d, want 1", embeddingCalls.Load())
	}
	embeddingCalls.Store(0)
	for _, baseURL := range []string{embedding.URL + "/v1", other.URL + "/v1"} {
		input := fmt.Sprintf(`{"gatewayId":"custom-embedding","baseUrl":%q}`, baseURL)
		recorder := serve(handler, http.MethodPost, "/api/v1/llm-gateway/discover-models", input, admin, "")
		assertEnvelope(t, recorder, http.StatusNotFound, "gateway.not_found")
		if strings.Contains(recorder.Body.String(), "fixture-isolated-secret") || strings.Contains(recorder.Body.String(), "headerValue") {
			t.Fatal("rejected discovery exposed Embedding credential")
		}
	}
	if embeddingCalls.Load() != 0 || otherCalls.Load() != 0 {
		t.Fatalf("rejected discovery called upstreams: embedding=%d other=%d", embeddingCalls.Load(), otherCalls.Load())
	}
}
