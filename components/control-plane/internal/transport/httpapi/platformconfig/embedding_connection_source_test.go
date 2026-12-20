package platformconfighttp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestEmbeddingSourceGatewayHTTPRoundTrip(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer maas-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"catalog_version":"ai-gateway.v1","data":[{"id":"bge-m3","capabilities":{"embeddings":true}}]}`))
		case "/v1/embeddings":
			_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3,0.4]}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	registry := embeddingHTTPRegistry(t)
	ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin})
	if _, err := registry.Save(ctx, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{
		ID: "managed-maas", Name: "内置 MaaS", BaseURL: upstream.URL + "/v1",
		Models: map[string]llmgateway.Model{"chat": {ProviderID: "openai", ModelID: "chat", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetPlatform(ctx, llmgateway.SetPlatformCredentialRequest{GatewayID: "managed-maas", APIKey: "maas-secret"}); err != nil {
		t.Fatal(err)
	}

	handler := New(Config{LLMGateways: registry})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}

	discoverBody := fmt.Sprintf(`{"sourceGatewayId":"managed-maas","baseUrl":%q}`, upstream.URL+"/v1")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/discover-models", discoverBody, admin, ""), http.StatusOK, "ok")

	probeBody := fmt.Sprintf(`{"sourceGatewayId":"managed-maas","baseUrl":%q,"modelId":"bge-m3"}`, upstream.URL+"/v1")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/probe", probeBody, admin, ""), http.StatusOK, "ok")

	saveBody := fmt.Sprintf(`{"gateway":{"id":"custom-embedding","source":"custom","sourceGatewayId":"managed-maas","name":"Embedding Gateway","baseUrl":%q,"models":[{"modelId":"bge-m3","providerId":"openai","embeddingDimension":4}]},"expectedRevision":0}`, upstream.URL+"/v1")
	saved := assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/embedding-gateway/save-connection", saveBody, admin, "save-source"), http.StatusOK, "ok").Data.(map[string]any)
	gateway := saved["gateway"].(map[string]any)
	if gateway["sourceGatewayId"] != "managed-maas" {
		t.Fatalf("saved gateway = %#v", gateway)
	}

	fetched := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/embedding-gateway/get?id=custom-embedding", "", admin, ""), http.StatusOK, "ok").Data.(map[string]any)
	if fetched["sourceGatewayId"] != "managed-maas" {
		t.Fatalf("fetched gateway = %#v", fetched)
	}
}
