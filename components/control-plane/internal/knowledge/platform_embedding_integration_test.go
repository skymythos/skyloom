package knowledge_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/modelbridge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type knowledgeEmbeddingIntegration struct {
	service    *knowledge.Service
	registry   *llmgateway.Registry
	handler    http.Handler
	ctx        context.Context
	admin      knowledge.Principal
	repository *llmgateway.PostgresRepository
	keys       llmgateway.KeyProvider
}

func newKnowledgeEmbeddingIntegration(t *testing.T, upstream string) knowledgeEmbeddingIntegration {
	t.Helper()
	pool, _, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,organization_id,created_at,updated_at) VALUES('workspace','Embedding test','00000000-0000-4000-8000-000000000001',now(),now())`); err != nil {
		t.Fatal(err)
	}
	repository := llmgateway.NewPostgresRepository(pool)
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	keys, err := llmgateway.NewAESKeyProvider("test", []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	registry := llmgateway.NewService(repository, keys)
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "operator", PlatformRole: identity.PlatformRoleAdmin})
	_, err = registry.SaveEmbeddingConnection(ctx, llmgateway.SaveEmbeddingConnectionRequest{
		Gateway:    llmgateway.Gateway{ID: "embedding", Source: llmgateway.GatewaySourceCustom, Name: "Custom embedding", BaseURL: upstream + "/v1", Models: map[string]llmgateway.Model{"test/model": {ProviderID: "openai", ModelID: "test/model", EmbeddingDimension: 4}}},
		Credential: &llmgateway.EmbeddingCredentialInput{HeaderKey: "X-Embedding-Token", HeaderValue: "platform-header-test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := knowledge.New(knowledge.Config{Repository: knowledgetest.NewMemoryRepository(), Backend: &embeddingBackend{testBackend: &testBackend{}}, Cipher: testCipher{}, GatewayModels: registry})
	if err != nil {
		t.Fatal(err)
	}
	admin := knowledge.Principal{SubjectID: "operator", SystemAdmin: true, PlatformOperator: true}
	if _, err = service.ConfigureOrganizationRuntime(ctx, admin, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "default", BaseURL: "https://runtime.example", APIKey: "runtime-test"}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SavePlatformModel(ctx, admin, knowledge.SavePlatformModelRequest{GatewayID: "embedding", GatewayModel: "test/model", DisplayName: "Default embedding", Type: knowledge.DataPlaneModelEmbedding, Default: true}); err != nil {
		t.Fatal(err)
	}
	handler, err := modelbridge.New(modelbridge.Config{Token: "bridge-test", Models: registry, Embeddings: service})
	if err != nil {
		t.Fatal(err)
	}
	return knowledgeEmbeddingIntegration{service: service, registry: registry, handler: handler, ctx: ctx, admin: admin, repository: repository, keys: keys}
}

func (f knowledgeEmbeddingIntegration) create(t *testing.T, scope knowledge.KnowledgeScope) knowledge.KnowledgeBase {
	t.Helper()
	request := knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Scope: scope, Name: "Index"}
	base, err := f.service.CreateKnowledgeBase(f.ctx, f.admin, request)
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func (f knowledgeEmbeddingIntegration) embed(base knowledge.KnowledgeBase, token string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"model": "fusion-kb:" + knowledge.KnowledgeNamespace(base.ID), "input": []string{"document content"}})
	request := httptest.NewRequest(http.MethodPost, modelbridge.EmbeddingPath, strings.NewReader(string(body)))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	return response
}

func TestPlatformDefaultEmbeddingUsesSavedHeaderThroughRealRegistryAndBridge(t *testing.T) {
	var calls atomic.Int64
	var status atomic.Int64
	status.Store(http.StatusOK)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("X-Embedding-Token") != "platform-header-test" || r.Header.Get("Authorization") != "" || r.URL.Path != "/v1/embeddings" {
			t.Error("custom header was not used exclusively")
		}
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2,3,4]}]}`))
	}))
	defer upstream.Close()
	f := newKnowledgeEmbeddingIntegration(t, upstream.URL)
	for _, scope := range []knowledge.KnowledgeScope{knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeScopePublic} {
		base := f.create(t, scope)
		response := f.embed(base, "bridge-test")
		if response.Code != http.StatusOK || base.Embedding.CredentialSource != llmgateway.CredentialSourcePlatform {
			t.Fatalf("platform default failed: %d", response.Code)
		}
		payload, _ := json.Marshal(base)
		if strings.Contains(string(payload), "platform-header-test") || strings.Contains(response.Body.String(), "platform-header-test") {
			t.Fatal("provider secret leaked")
		}
		before := calls.Load()
		if f.embed(base, "wrong").Code != http.StatusUnauthorized || calls.Load() != before {
			t.Fatal("bridge auth failed open")
		}
		for _, upstreamStatus := range []int{http.StatusUnauthorized, http.StatusForbidden} {
			status.Store(int64(upstreamStatus))
			if f.embed(base, "bridge-test").Code != http.StatusBadGateway {
				t.Fatal("upstream auth failure accepted")
			}
		}
		status.Store(http.StatusOK)
	}
	base := f.create(t, knowledge.KnowledgeScopePublic)
	before := calls.Load()
	if _, err := f.registry.DeleteEmbeddingPlatform(f.ctx, llmgateway.DeletePlatformCredentialRequest{GatewayID: "embedding", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if f.embed(base, "bridge-test").Code != http.StatusServiceUnavailable || calls.Load() != before {
		t.Fatal("revoked platform credential reached provider")
	}
	if _, err := f.service.CreateKnowledgeBase(f.ctx, f.admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "Revoked default"}); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		t.Fatal("revoked default fell back", err)
	}
}

func TestLegacyWorkspaceEmbeddingBridgeDoesNotSwitchToPlatformHeader(t *testing.T) {
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// 首次连接保存会探测平台 Header；之后工作区索引只允许工作区 Bearer。
		if calls.Load() > 1 && (r.Header.Get("Authorization") != "Bearer workspace-test" || r.Header.Get("X-Embedding-Token") != "") {
			t.Error("workspace credential source changed")
		}
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2,3,4]}]}`))
	}))
	defer upstream.Close()
	f := newKnowledgeEmbeddingIntegration(t, upstream.URL)
	base := f.create(t, knowledge.KnowledgeScopeWorkspace)
	// 模拟从历史仓储恢复的绑定；新建接口已经不再提供 Workspace 模型选择。
	base.Embedding = &knowledge.WorkspaceEmbeddingBinding{WorkspaceID: "workspace", GatewayID: "embedding", Model: "test/model", ModelID: "test/model", Dimension: 4, CredentialRevision: 1}
	knowledge.GetRepository(f.service).(*knowledgetest.MemoryRepository).SetBaseRaw(base)
	legacy := &embeddingModels{GatewayModelResolver: f.registry, resolved: llmgateway.ResolvedEmbedding{
		ResolvedModel: llmgateway.ResolvedModel{GatewayID: "embedding", Model: "test/model", ModelID: "test/model", BaseURL: upstream.URL + "/v1", Secret: "workspace-test", CredentialRevision: 1, CredentialSource: llmgateway.CredentialSourceWorkspace}, Dimension: 4}}
	knowledge.SetGatewayModels(f.service, legacy)
	if knowledge.CredentialSourceForTest(*base.Embedding) != llmgateway.CredentialSourceWorkspace || f.embed(base, "bridge-test").Code != http.StatusOK {
		t.Fatal("workspace bearer failed")
	}
	before := calls.Load()
	legacy.err = llmgateway.ErrSecretUnavailable
	if f.embed(base, "bridge-test").Code != http.StatusServiceUnavailable || calls.Load() != before {
		t.Fatal("revoked workspace fell back to platform")
	}
}

func TestPlatformKnowledgeEmbeddingSurvivesCatalogSelectionChanges(t *testing.T) {
	for _, change := range []string{"remove previous model", "change previous model dimension"} {
		t.Run(change, func(t *testing.T) {
			var currentDimension atomic.Int64
			currentDimension.Store(4)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Embedding-Token") != "platform-header-test" {
					t.Error("frozen credential changed")
				}
				var request struct {
					Model string `json:"model"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				dimension := int(currentDimension.Load())
				if request.Model == "next/model" {
					dimension = 8
				} else if request.Model != "test/model" {
					t.Error("unexpected model")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"model": request.Model, "data": []any{map[string]any{"index": 0, "embedding": make([]float64, dimension)}}})
			}))
			defer upstream.Close()
			f := newKnowledgeEmbeddingIntegration(t, upstream.URL)
			previous := f.create(t, knowledge.KnowledgeScopeWorkspace)
			frozen := *previous.Embedding
			before := *knowledge.BuildNamespaceEmbedding("fixed", previous.Embedding)
			if frozen.BaseURL != upstream.URL+"/v1" {
				t.Fatal("endpoint snapshot missing")
			}
			gateway, err := f.registry.GetEmbeddingAdmin(f.ctx, "embedding")
			if err != nil {
				t.Fatal(err)
			}
			gateway.Models["next/model"] = llmgateway.Model{ProviderID: "openai", ModelID: "next/model", EmbeddingDimension: 8}
			result, err := f.registry.SaveEmbeddingConnection(f.ctx, llmgateway.SaveEmbeddingConnectionRequest{Gateway: gateway, ExpectedRevision: gateway.Revision})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.service.SavePlatformModel(f.ctx, f.admin, knowledge.SavePlatformModelRequest{GatewayID: "embedding", GatewayModel: "next/model", DisplayName: "Next default", Type: knowledge.DataPlaneModelEmbedding, Default: true}); err != nil {
				t.Fatal(err)
			}
			next := f.create(t, knowledge.KnowledgeScopeWorkspace)
			gateway = result.Gateway
			if change == "remove previous model" {
				delete(gateway.Models, "test/model")
			} else {
				currentDimension.Store(8)
				model := gateway.Models["test/model"]
				model.EmbeddingDimension = 8
				gateway.Models["test/model"] = model
			}
			if _, err = f.registry.SaveEmbeddingConnection(f.ctx, llmgateway.SaveEmbeddingConnectionRequest{Gateway: gateway, ExpectedRevision: gateway.Revision}); err != nil {
				t.Fatal(err)
			}
			currentDimension.Store(4)
			if f.embed(previous, "bridge-test").Code != http.StatusOK || f.embed(next, "bridge-test").Code != http.StatusOK {
				t.Fatal("catalog update broke frozen or new model")
			}
			resolved, err := f.service.ResolveKnowledgeEmbedding(t.Context(), previous.ID)
			if err != nil || resolved.ModelID != "test/model" || resolved.Dimension != 4 || resolved.CredentialRevision != frozen.CredentialRevision {
				t.Fatal("previous index did not use frozen model", err)
			}
			resolved, err = f.service.ResolveKnowledgeEmbedding(t.Context(), next.ID)
			if err != nil || resolved.ModelID != "next/model" || resolved.Dimension != 8 {
				t.Fatal("new index did not use new default", err)
			}
			stored, err := knowledge.GetRepository(f.service).GetKnowledgeBase(t.Context(), previous.ID)
			if err != nil || *stored.Embedding != frozen || *knowledge.BuildNamespaceEmbedding("fixed", stored.Embedding) != before {
				t.Fatal("catalog update changed namespace binding", err)
			}
		})
	}
}

func TestBuiltinDefaultKnowledgeCreationFailsWhenDeploymentConfigurationDisappears(t *testing.T) {
	for _, change := range []string{"restart without bootstrap", "configured URL changed"} {
		t.Run(change, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2,3,4]}]}`))
			}))
			defer upstream.Close()
			f := newKnowledgeEmbeddingIntegration(t, upstream.URL)
			config := llmgateway.BuiltinEmbeddingConfig{BaseURL: "https://builtin.example/v1", APIKey: "builtin-test"}
			if _, err := f.registry.BootstrapBuiltinEmbedding(t.Context(), config); err != nil {
				t.Fatal(err)
			}
			if _, err := f.service.SavePlatformModel(f.ctx, f.admin, knowledge.SavePlatformModelRequest{GatewayID: "builtin-embedding", GatewayModel: "BAAI/bge-m3", DisplayName: "Builtin", Type: knowledge.DataPlaneModelEmbedding, Default: true}); err != nil {
				t.Fatal(err)
			}
			f.create(t, knowledge.KnowledgeScopeWorkspace)
			backend := knowledge.GetBackend(f.service).(*embeddingBackend)
			lastNamespace := backend.request.Namespace
			restarted := llmgateway.NewService(f.repository, f.keys)
			if change == "configured URL changed" {
				config.BaseURL = "https://other-builtin.example/v1"
				if _, err := restarted.BootstrapBuiltinEmbedding(t.Context(), config); err != nil {
					t.Fatal(err)
				}
			}
			knowledge.SetGatewayModels(f.service, restarted)
			_, err := f.service.CreateKnowledgeBase(t.Context(), f.admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "Invalid builtin default"})
			if err == nil || backend.request.Namespace != lastNamespace {
				t.Fatal("invalid builtin default fell back to environment", err)
			}
		})
	}
}
