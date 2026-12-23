package platformconfighttp

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

type discoveryGateway struct {
	LLMGateway
	request       llmgateway.DiscoverModelsRequest
	discoverError error
	probeError    error
}

func (g *discoveryGateway) DiscoverModels(_ context.Context, request llmgateway.DiscoverModelsRequest) ([]llmgateway.DiscoveredModel, error) {
	g.request = request
	if g.discoverError != nil {
		return nil, g.discoverError
	}
	return []llmgateway.DiscoveredModel{{ModelID: "model-a", Pricing: &llmcost.Prices{Input: 0.25, Output: 2.5, Reasoning: 3.75, CacheRead: 0.025, CacheWrite: 0.5}, ContextWindowTokens: 128000, MaxOutputTokens: 8192, InputModalities: []string{"text", "image"}, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}}}, nil
}

func (g *discoveryGateway) DiscoverEmbeddingModels(ctx context.Context, request llmgateway.DiscoverModelsRequest) ([]llmgateway.DiscoveredModel, error) {
	return g.DiscoverModels(ctx, request)
}

func (g *discoveryGateway) ProbeEmbedding(context.Context, llmgateway.ProbeEmbeddingRequest) (llmgateway.EmbeddingProbeResult, error) {
	if g.probeError != nil {
		return llmgateway.EmbeddingProbeResult{}, g.probeError
	}
	return llmgateway.EmbeddingProbeResult{ModelID: "model-a", Dimension: 1024}, nil
}

func TestGatewayDiscoveryMetadataHTTPContract(t *testing.T) {
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	for _, tc := range []struct {
		name, path, body string
		metadata         bool
	}{
		{"llm metadata", "/api/v1/llm-gateway/discover-models", `,"includeMetadata":true`, true},
		{"legacy llm", "/api/v1/llm-gateway/discover-models", "", false},
		{"embedding unchanged", "/api/v1/embedding-gateway/discover-models", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &discoveryGateway{}
			handler := New(Config{LLMGateways: service})
			recorder := serve(handler, http.MethodPost, tc.path, `{"baseUrl":"https://api.apigo.ai","apiKey":"fixture-secret"`+tc.body+`}`, admin, "")
			body := assertEnvelope(t, recorder, http.StatusOK, "ok")
			var want any = []any{"model-a"}
			if tc.metadata {
				want = []any{map[string]any{"modelId": "model-a", "pricing": map[string]any{"inputUsdPerMillion": 0.25, "outputUsdPerMillion": 2.5, "reasoningUsdPerMillion": 3.75, "cacheReadUsdPerMillion": 0.025, "cacheWriteUsdPerMillion": 0.5}, "contextWindowTokens": float64(128000), "maxOutputTokens": float64(8192), "inputModalities": []any{"text", "image"}, "supportedProtocols": []any{"anthropic-messages"}}}
			}
			if !reflect.DeepEqual(body.Data, want) || body.Total == nil || *body.Total != 1 {
				t.Fatalf("response = %#v", body)
			}
			if service.request.IncludeMetadata != tc.metadata || service.request.APIKey != "fixture-secret" {
				t.Fatal("discovery request was not forwarded")
			}
			if strings.Contains(recorder.Body.String(), "fixture-secret") {
				t.Fatal("discovery response leaked credential")
			}
		})
	}
}

func TestGatewayDiscoveryAndProbeFailureStatusMapping(t *testing.T) {
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	for _, tc := range []struct {
		name       string
		path       string
		body       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "probe unauthorized returns 422 instead of 401",
			path:       "/api/v1/embedding-gateway/probe",
			body:       `{"baseUrl":"https://api.apigo.ai","modelId":"bge-m3","headerKey":"Authorization","headerValue":"Bearer bad"}`,
			err:        llmgateway.ErrDiscoveryUnauthorized,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "gateway.discovery_unauthorized",
		},
		{
			name:       "discover unauthorized returns 422 instead of 401",
			path:       "/api/v1/embedding-gateway/discover-models",
			body:       `{"baseUrl":"https://api.apigo.ai","headerKey":"Authorization","headerValue":"Bearer bad"}`,
			err:        llmgateway.ErrDiscoveryUnauthorized,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "gateway.discovery_unauthorized",
		},
		{
			name:       "discover failed returns 502",
			path:       "/api/v1/embedding-gateway/discover-models",
			body:       `{"baseUrl":"https://api.apigo.ai","headerKey":"Authorization","headerValue":"Bearer bad"}`,
			err:        llmgateway.ErrDiscoveryFailed,
			wantStatus: http.StatusBadGateway,
			wantCode:   "gateway.discovery_failed",
		},
		{
			name:       "probe failed returns 502",
			path:       "/api/v1/embedding-gateway/probe",
			body:       `{"baseUrl":"https://api.apigo.ai","modelId":"bge-m3","headerKey":"Authorization","headerValue":"Bearer bad"}`,
			err:        llmgateway.ErrEmbeddingProbeFailed,
			wantStatus: http.StatusBadGateway,
			wantCode:   "embedding_gateway.probe_failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &discoveryGateway{discoverError: tc.err, probeError: tc.err}
			handler := New(Config{LLMGateways: service})
			assertEnvelope(t, serve(handler, http.MethodPost, tc.path, tc.body, admin, ""), tc.wantStatus, tc.wantCode)
		})
	}
}
