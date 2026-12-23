package llmgateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func seedSourceLLMGateway(t *testing.T, registry *Registry, id, baseURL, apiKey string, enabled bool) Gateway {
	t.Helper()
	ctx := embeddingAdmin(t)
	gw, err := registry.Save(ctx, SaveRequest{Gateway: Gateway{
		ID:      id,
		Name:    "LLM " + id,
		BaseURL: baseURL,
		Enabled: &enabled,
		Models: map[string]Model{
			"chat-model": {ProviderID: "openai", ModelID: "chat-model", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if apiKey != "" {
		if _, err = registry.SetPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gw.ID, APIKey: apiKey}); err != nil {
			t.Fatal(err)
		}
	}
	return gw
}

func TestOpenRouterAndApiGoEmbeddingCapabilityDiscovery(t *testing.T) {
	orPayload := `{"data":[{"id":"openai/text-embedding-3-large","endpoints":["/api/v1/embeddings"]},{"id":"openai/gpt-5","endpoints":["/api/v1/responses"]}]}`
	orModels, err := decodeSelectedModelCatalog(strings.NewReader(orPayload), "https://openrouter.ai/api/v1/models", "openrouter")
	if err != nil || len(orModels) != 2 || !orModels[1].SupportsEmbeddings || orModels[0].SupportsEmbeddings {
		t.Fatalf("openrouter = %#v, err=%v", orModels, err)
	}
	apiPayload := `{"catalog_version":"ai-gateway.v1","data":[{"id":"bge-m3","capabilities":{"openai_embeddings":true}},{"id":"bad","capabilities":{"embeddings":"true"}}]}`
	apiModels, err := decodeSelectedModelCatalog(strings.NewReader(apiPayload), "https://custom.local/v1/models", "custom")
	if err != nil || len(apiModels) != 2 || apiModels[1].ModelID != "bge-m3" || !apiModels[1].SupportsEmbeddings || apiModels[0].SupportsEmbeddings {
		t.Fatalf("apigo = %#v, err=%v", apiModels, err)
	}
}

func TestEmbeddingLLMSourceRoundTripAndSecurity(t *testing.T) {
	for _, backend := range []string{"file", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			registry := embeddingTestRegistry(t, backend)
			var probeHits, leakHits atomic.Int32
			llmServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer llm-secret-v1" && r.Header.Get("Authorization") != "Bearer llm-secret-v2" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/models":
					_, _ = w.Write([]byte(`{"data":[{"id":"bge-m3"},{"id":"text-embedding-3-large"}]}`))
				case "/v1/embeddings":
					probeHits.Add(1)
					_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3,0.4]}]}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer llmServer.Close()

			attackerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				leakHits.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			defer attackerServer.Close()

			ctx := embeddingAdmin(t)
			seedSourceLLMGateway(t, registry, "managed-maas", llmServer.URL+"/v1", "llm-secret-v1", true)

			// 即使请求中篡改了 baseUrl，也必须强制访问 LLMGateway 在库中的权威 BaseURL，绝不向攻击地址泄露凭据。
			discovered, err := registry.DiscoverEmbeddingModels(ctx, DiscoverModelsRequest{SourceGatewayID: "managed-maas", BaseURL: attackerServer.URL})
			if err != nil || len(discovered) != 2 || leakHits.Load() != 0 {
				t.Fatalf("discover = %#v, leak=%d, err=%v", discovered, leakHits.Load(), err)
			}
			probe, err := registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{SourceGatewayID: "managed-maas", BaseURL: attackerServer.URL, ModelID: "bge-m3"})
			if err != nil || probe.Dimension != 4 || leakHits.Load() != 0 {
				t.Fatalf("probe = %#v, leak=%d, err=%v", probe, leakHits.Load(), err)
			}

			// 混传明文凭据应拒绝；嵌套 sourceGatewayId 不一致应拒绝。
			if _, err = registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{SourceGatewayID: "managed-maas", BaseURL: llmServer.URL, ModelID: "bge-m3", APIKey: "inline"}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("inline secret accepted: %v", err)
			}
			if _, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{
				Gateway:         Gateway{ID: "custom-embedding", Source: GatewaySourceCustom, SourceGatewayID: "other", Name: "Embedding", BaseURL: llmServer.URL + "/v1", Models: map[string]Model{"bge-m3": {ProviderID: "openai", ModelID: "bge-m3", EmbeddingDimension: 4}}},
				SourceGatewayID: "managed-maas",
			}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("mismatched sourceGatewayId accepted: %v", err)
			}

			// 原子保存：强制写入权威 BaseURL 和 SourceGatewayID，并创建独立平台凭据 revision。
			saved, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{
				Gateway:         Gateway{ID: "custom-embedding", Source: GatewaySourceCustom, Name: "Embedding", BaseURL: attackerServer.URL, Models: map[string]Model{"bge-m3": {ProviderID: "openai", ModelID: "bge-m3", EmbeddingDimension: 4}}},
				SourceGatewayID: "managed-maas",
			})
			if err != nil || saved.Gateway.BaseURL != llmServer.URL+"/v1" || saved.Gateway.SourceGatewayID != "managed-maas" || saved.Credential.Revision != 1 || leakHits.Load() != 0 {
				t.Fatalf("saved = %#v, leak=%d, err=%v", saved, leakHits.Load(), err)
			}
			// Re-read persists sourceGatewayId and secret stays isolated on custom-embedding.
			reloaded, err := registry.GetEmbeddingAdmin(ctx, "custom-embedding")
			if err != nil || reloaded.SourceGatewayID != "managed-maas" {
				t.Fatalf("reloaded = %#v, err=%v", reloaded, err)
			}

			// LLM Gateway 密钥轮换后再次保存可同步凭据，相同配置重复保存不产生冗余版本。
			if _, err = registry.SetPlatform(ctx, SetPlatformCredentialRequest{GatewayID: "managed-maas", APIKey: "llm-secret-v2", ExpectedRevision: 1}); err != nil {
				t.Fatal(err)
			}
			rotated, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{
				Gateway:          reloaded,
				SourceGatewayID:  "managed-maas",
				ExpectedRevision: saved.Gateway.Revision,
				Credential:       &EmbeddingCredentialInput{ExpectedRevision: saved.Credential.Revision},
			})
			if err != nil || rotated.Credential.Revision != 2 {
				t.Fatalf("rotated = %#v, err=%v", rotated, err)
			}
			idempotent, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{
				Gateway:          rotated.Gateway,
				SourceGatewayID:  "managed-maas",
				ExpectedRevision: rotated.Gateway.Revision,
				Credential:       &EmbeddingCredentialInput{ExpectedRevision: rotated.Credential.Revision},
			})
			if err != nil || idempotent.Gateway.Revision != rotated.Gateway.Revision || idempotent.Credential.Revision != rotated.Credential.Revision {
				t.Fatalf("idempotent = %#v, err=%v", idempotent, err)
			}

			// 切换回独立服务时清空 SourceGatewayID。
			standaloneServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Embed-Key") != "standalone-key" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"embedding": []float64{1, 2, 3, 4, 5}}}})
			}))
			defer standaloneServer.Close()
			standalone, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{
				Gateway:          Gateway{ID: "custom-embedding", Source: GatewaySourceCustom, Name: "Embedding", BaseURL: standaloneServer.URL, Models: map[string]Model{"e5-large": {ProviderID: "openai", ModelID: "e5-large", EmbeddingDimension: 5}}},
				ExpectedRevision: idempotent.Gateway.Revision,
				Credential:       &EmbeddingCredentialInput{HeaderKey: "X-Embed-Key", HeaderValue: "standalone-key", ExpectedRevision: idempotent.Credential.Revision},
			})
			if err != nil || standalone.Gateway.SourceGatewayID != "" || standalone.Credential.Revision != 3 {
				t.Fatalf("standalone = %#v, err=%v", standalone, err)
			}
			after, _ := registry.GetEmbeddingAdmin(ctx, "custom-embedding")
			if after.SourceGatewayID != "" {
				t.Fatalf("sourceGatewayId not cleared: %#v", after)
			}

			// 目标 LLM Gateway 被停用或无凭据时应拒绝。
			seedSourceLLMGateway(t, registry, "disabled-llm", llmServer.URL, "k", false)
			if _, err = registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{SourceGatewayID: "disabled-llm", BaseURL: llmServer.URL, ModelID: "bge-m3"}); !errors.Is(err, ErrGatewayDisabled) {
				t.Fatalf("disabled gateway err = %v", err)
			}
			seedSourceLLMGateway(t, registry, "nokey-llm", llmServer.URL, "", true)
			if _, err = registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{SourceGatewayID: "nokey-llm", BaseURL: llmServer.URL, ModelID: "bge-m3"}); !errors.Is(err, ErrSecretUnavailable) {
				t.Fatalf("missing key err = %v", err)
			}
			if probeHits.Load() == 0 {
				t.Fatal("expected embedding probes")
			}
		})
	}
}

func TestSaveEmbeddingServiceExplicitModelFromMultiModelCatalog(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3,0.4,0.5,0.6]}]}`))
	}))
	defer upstream.Close()
	saved, err := registry.SaveEmbeddingService(embeddingAdmin(t), SaveEmbeddingServiceRequest{
		GatewayID:  "custom-embedding",
		ModelID:    "m2",
		BaseURL:    upstream.URL,
		Credential: EmbeddingCredentialInput{HeaderKey: "Authorization", HeaderValue: "Bearer explicit-secret"},
	})
	if err != nil || saved.ModelID != "m2" || saved.Gateway.Models["m2"].EmbeddingDimension != 6 {
		t.Fatalf("saved = %#v, err=%v", saved, err)
	}
}
