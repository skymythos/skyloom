package knowledge_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

type embeddingModels struct {
	knowledge.GatewayModelResolver
	resolved llmgateway.ResolvedEmbedding
	revision uint64
	err      error
}

func (m *embeddingModels) ResolveWorkspaceEmbeddingAt(_ context.Context, _ string, _ llmgateway.ModelRef, revision uint64) (llmgateway.ResolvedEmbedding, error) {
	m.revision = revision
	return m.resolved, m.err
}

type embeddingBackend struct {
	*testBackend
	request knowledge.CreateDraftRequest
}

func (b *embeddingBackend) CreateDraft(_ context.Context, _ knowledge.BackendTarget, request knowledge.CreateDraftRequest) (knowledge.BackendKnowledgeBase, error) {
	b.request = request
	return knowledge.BackendKnowledgeBase{ID: request.Namespace}, nil
}

func embeddingFixture(t *testing.T) (*knowledge.Service, *embeddingModels, *embeddingBackend, knowledge.Principal) {
	t.Helper()
	models := &embeddingModels{resolved: llmgateway.ResolvedEmbedding{ResolvedModel: llmgateway.ResolvedModel{GatewayID: "embedding", Model: "embed/model", ModelID: "embed/model", CredentialRevision: 3, CredentialSource: llmgateway.CredentialSourceWorkspace, Secret: "test-only-secret"}, Dimension: 4}}
	backend := &embeddingBackend{testBackend: &testBackend{}}
	service, err := knowledge.New(knowledge.Config{Repository: knowledgetest.NewMemoryRepository(), Backend: backend, Cipher: testCipher{}, GatewayModels: models})
	if err != nil {
		t.Fatal(err)
	}
	admin := knowledge.Principal{SubjectID: "admin", SystemAdmin: true}
	if _, err := service.ConfigureOrganizationRuntime(t.Context(), admin, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "default", BaseURL: "https://runtime.example", APIKey: "test-runtime"}); err != nil {
		t.Fatal(err)
	}
	return service, models, backend, admin
}

func TestExistingWorkspaceEmbeddingKeepsItsFrozenSecretOwnership(t *testing.T) {
	service, models, _, _ := embeddingFixture(t)
	base := knowledge.KnowledgeBase{ID: "legacy-index", OwnerWorkspaceID: "workspace", Scope: knowledge.KnowledgeScopeWorkspace, Status: knowledge.KnowledgeBaseActive,
		Embedding: &knowledge.WorkspaceEmbeddingBinding{WorkspaceID: "workspace", GatewayID: "embedding", Model: "embed/model", ModelID: "embed/model", Dimension: 4, CredentialRevision: 3}}
	if err := knowledge.GetRepository(service).CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(base)
	if string(payload) == "" || strings.Contains(string(payload), "test-only-secret") || strings.Contains(string(payload), `"embedding"`) {
		t.Fatal("internal model binding entered workspace metadata")
	}
	resolved, err := service.ResolveKnowledgeEmbedding(t.Context(), base.ID)
	if err != nil || resolved.Dimension != 4 || models.revision != 3 {
		t.Fatalf("frozen version %v", err)
	}
	models.resolved.ModelID = "different-model"
	if _, err := service.ResolveKnowledgeEmbedding(t.Context(), base.ID); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatal(err)
	}
	models.err = llmgateway.ErrSecretUnavailable
	if _, err := service.ResolveKnowledgeEmbedding(t.Context(), base.ID); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		t.Fatal(err)
	}
}

func TestLegacyKnowledgeBaseWithoutFrozenModelCannotAcquireOne(t *testing.T) {
	service, _, _, admin := embeddingFixture(t)
	base, err := service.CreateKnowledgeBase(t.Context(), admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "Existing default"})
	if err != nil || base.Embedding != nil {
		t.Fatal(err)
	}
	if _, err := service.ResolveKnowledgeEmbedding(t.Context(), base.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatal(err)
	}
	if !knowledge.EmbeddingAcknowledged(nil, nil) || knowledge.EmbeddingAcknowledged(&knowledge.NamespaceEmbedding{Dimension: 4}, nil) {
		t.Fatal("missing runtime attestation accepted")
	}
}

func TestMemoryKnowledgeMetadataCannotMutateFrozenBinding(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	base := knowledge.KnowledgeBase{ID: "index", Name: "Original", Revision: 1, Embedding: &knowledge.WorkspaceEmbeddingBinding{ModelID: "frozen", CredentialRevision: 3}}
	if err := repository.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	base.Embedding.ModelID = "injected"
	stored, err := repository.GetKnowledgeBase(t.Context(), base.ID)
	if err != nil || stored.Embedding.ModelID != "frozen" {
		t.Fatal("create leaked pointer", err)
	}
	stored.Name, stored.Embedding.ModelID = "Renamed", "changed"
	if err := repository.UpdateKnowledgeBase(t.Context(), stored, 1); err != nil {
		t.Fatal(err)
	}
	listed, err := repository.ListKnowledgeBases(t.Context())
	if err != nil || listed[0].Name != "Renamed" || listed[0].Embedding.ModelID != "frozen" {
		t.Fatal("update changed binding", err)
	}
	listed[0].Embedding.CredentialRevision = 9
	stored, err = repository.GetKnowledgeBase(t.Context(), base.ID)
	if err != nil || stored.Embedding.CredentialRevision != 3 {
		t.Fatal("list leaked pointer", err)
	}
}

type platformEmbeddingModelsStub struct {
	*embeddingModels
	platform         llmgateway.ResolvedEmbedding
	platformErr      error
	platformRevision uint64
	workspaceCalls   int
}

func (m *platformEmbeddingModelsStub) ResolvePlatformEmbeddingAt(_ context.Context, ref llmgateway.ModelRef, revision uint64) (llmgateway.ResolvedEmbedding, error) {
	m.platformRevision = revision
	return m.platform, m.platformErr
}

func (m *platformEmbeddingModelsStub) ResolveFrozenPlatformEmbeddingAt(ctx context.Context, ref llmgateway.ModelRef, _ llmgateway.Model, revision uint64) (llmgateway.ResolvedEmbedding, error) {
	return m.ResolvePlatformEmbeddingAt(ctx, ref, revision)
}

func (m *platformEmbeddingModelsStub) ResolveWorkspaceEmbeddingAt(ctx context.Context, workspace string, ref llmgateway.ModelRef, revision uint64) (llmgateway.ResolvedEmbedding, error) {
	m.workspaceCalls++
	return m.embeddingModels.ResolveWorkspaceEmbeddingAt(ctx, workspace, ref, revision)
}

func platformEmbeddingFixture(t *testing.T) (*knowledge.Service, *platformEmbeddingModelsStub, *embeddingBackend, knowledge.Principal) {
	t.Helper()
	service, models, backend, admin := embeddingFixture(t)
	resolver := &platformEmbeddingModelsStub{embeddingModels: models, platform: models.resolved}
	resolver.platform.CredentialSource = llmgateway.CredentialSourcePlatform
	knowledge.SetGatewayModels(service, resolver)
	saveDefaultEmbedding(t, service, "first", "embed/model", 4)
	return service, resolver, backend, admin
}

func saveDefaultEmbedding(t *testing.T, service *knowledge.Service, id, model string, dimension int) {
	t.Helper()
	_, err := knowledge.GetRepository(service).SavePlatformModel(t.Context(), knowledge.PlatformModel{ID: id, GatewayID: "embedding", GatewayModel: model, Type: knowledge.DataPlaneModelEmbedding, Default: true, Parameters: knowledge.DataPlaneModelParameters{EmbeddingDimension: dimension}}, 0)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPlatformDefaultFreezesAllNewKnowledgeScopes(t *testing.T) {
	service, models, backend, admin := platformEmbeddingFixture(t)
	for _, scope := range []knowledge.KnowledgeScope{knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeScopePublic} {
		t.Run(string(scope), func(t *testing.T) {
			base, err := service.CreateKnowledgeBase(t.Context(), admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Scope: scope, Name: "Default index"})
			if err != nil || base.Embedding == nil || base.Embedding.CredentialSource != llmgateway.CredentialSourcePlatform || base.Embedding.WorkspaceID != "workspace" {
				t.Fatalf("platform default binding: %v", err)
			}
			if backend.request.Embedding == nil || backend.request.Embedding.BindingID == "" {
				t.Fatal("default did not enter namespace contract")
			}
			metadata, err := json.Marshal(base)
			if err != nil || strings.Contains(string(metadata), `"embedding"`) {
				t.Fatal("workspace metadata exposed platform model binding", err)
			}
			if _, err = service.ResolveKnowledgeEmbedding(t.Context(), base.ID); err != nil || models.platformRevision != 3 || models.workspaceCalls != 0 {
				t.Fatalf("wrong credential resolver: %v", err)
			}
		})
	}
}

func TestChangingDefaultPreservesExistingBindingAndLegacyFallback(t *testing.T) {
	service, models, _, admin := platformEmbeddingFixture(t)
	old, err := service.CreateKnowledgeBase(t.Context(), admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "First default"})
	if err != nil {
		t.Fatal(err)
	}
	oldNamespace := knowledge.BuildNamespaceEmbedding("fixed", old.Embedding)
	models.platform.Model, models.platform.ModelID, models.platform.Dimension, models.platform.CredentialRevision = "new/model", "new/model", 8, 5
	saveDefaultEmbedding(t, service, "second", "new/model", 8)
	newBase, err := service.CreateKnowledgeBase(t.Context(), admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "Next default"})
	if err != nil || newBase.Embedding.ModelID != "new/model" || newBase.Embedding.Dimension != 8 {
		t.Fatalf("new default: %v", err)
	}
	stored, err := knowledge.GetRepository(service).GetKnowledgeBase(t.Context(), old.ID)
	if err != nil || *knowledge.BuildNamespaceEmbedding("fixed", stored.Embedding) != *oldNamespace {
		t.Fatal("default rewrote old index", err)
	}
	legacy := stored
	legacy.ID, legacy.Embedding = "legacy", nil
	if err := knowledge.GetRepository(service).CreateKnowledgeBase(t.Context(), legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ResolveKnowledgeEmbedding(t.Context(), legacy.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatal("legacy index acquired new binding", err)
	}
}

func TestInvalidPlatformDefaultNeverFallsBackToEnvironment(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*knowledge.Service, *platformEmbeddingModelsStub)
	}{
		{"credential", func(_ *knowledge.Service, m *platformEmbeddingModelsStub) {
			m.platformErr = llmgateway.ErrSecretUnavailable
		}},
		{"source", func(_ *knowledge.Service, m *platformEmbeddingModelsStub) {
			m.platform.CredentialSource = llmgateway.CredentialSourceWorkspace
		}},
		{"revision", func(_ *knowledge.Service, m *platformEmbeddingModelsStub) { m.platform.CredentialRevision = 0 }},
		{"dimension", func(_ *knowledge.Service, m *platformEmbeddingModelsStub) { m.platform.Dimension = 5 }},
		{"missing resolver", func(s *knowledge.Service, m *platformEmbeddingModelsStub) {
			knowledge.SetGatewayModels(s, m.embeddingModels)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, models, backend, admin := platformEmbeddingFixture(t)
			test.mutate(service, models)
			_, err := service.CreateKnowledgeBase(t.Context(), admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "Fail closed"})
			if err == nil || backend.request.Namespace != "" {
				t.Fatal("invalid default reached LightRAG")
			}
		})
	}
}

func TestFrozenPlatformBindingFailsClosedAfterAuthorizationOrCatalogChanges(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*knowledge.Service, *platformEmbeddingModelsStub, *knowledge.KnowledgeBase)
	}{
		{"archived", func(_ *knowledge.Service, _ *platformEmbeddingModelsStub, b *knowledge.KnowledgeBase) {
			b.Status = knowledge.KnowledgeBaseArchived
		}},
		{"cross workspace", func(_ *knowledge.Service, _ *platformEmbeddingModelsStub, b *knowledge.KnowledgeBase) {
			b.OwnerWorkspaceID = "other"
		}},
		{"invalid scope", func(_ *knowledge.Service, _ *platformEmbeddingModelsStub, b *knowledge.KnowledgeBase) {
			b.Scope = "invalid"
		}},
		{"unknown source", func(_ *knowledge.Service, _ *platformEmbeddingModelsStub, b *knowledge.KnowledgeBase) {
			b.Embedding.CredentialSource = "unknown"
		}},
		{"workspace disabled", func(s *knowledge.Service, _ *platformEmbeddingModelsStub, _ *knowledge.KnowledgeBase) {
			knowledge.SetValidateWorkspace(s, func(context.Context, string) error { return knowledge.ErrForbidden })
		}},
		{"revision unavailable", func(_ *knowledge.Service, m *platformEmbeddingModelsStub, _ *knowledge.KnowledgeBase) {
			m.platformErr = llmgateway.ErrSecretUnavailable
		}},
		{"dimension drift", func(_ *knowledge.Service, m *platformEmbeddingModelsStub, _ *knowledge.KnowledgeBase) {
			m.platform.Dimension = 8
		}},
		{"source isolation", func(_ *knowledge.Service, m *platformEmbeddingModelsStub, _ *knowledge.KnowledgeBase) {
			m.platform.CredentialSource = llmgateway.CredentialSourceWorkspace
		}},
		{"wrong revision", func(_ *knowledge.Service, m *platformEmbeddingModelsStub, _ *knowledge.KnowledgeBase) {
			m.platform.CredentialRevision = 99
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, models, _, admin := platformEmbeddingFixture(t)
			base, err := service.CreateKnowledgeBase(t.Context(), admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "Protected"})
			if err != nil {
				t.Fatal(err)
			}
			test.mutate(service, models, &base)
			// 直接修改测试仓库模拟损坏持久化，不提供生产修改冻结绑定的入口。
			repository := knowledge.GetRepository(service).(*knowledgetest.MemoryRepository)
			repository.SetBaseRaw(base)
			if _, err := service.ResolveKnowledgeEmbedding(t.Context(), base.ID); err == nil {
				t.Fatal("invalid binding was authorized")
			}
		})
	}
}

func TestPlatformEmbeddingDefaultPreservesKnowledgeAuthorization(t *testing.T) {
	service, _, _, admin := platformEmbeddingFixture(t)
	stranger := knowledge.Principal{SubjectID: "stranger", OrganizationIDs: []string{"default"}, WorkspaceIDs: []string{"other"}}
	for _, scope := range []knowledge.KnowledgeScope{knowledge.KnowledgeScopeSelf, knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeScopePublic} {
		var base knowledge.KnowledgeBase
		var err error
		if scope == knowledge.KnowledgeScopeSelf {
			base = knowledge.KnowledgeBase{ID: "legacy-self", OrganizationID: "default", OwnerWorkspaceID: "workspace", OwnerSubjectID: admin.SubjectID, Scope: scope, Status: knowledge.KnowledgeBaseActive, Revision: 1}
			if err := knowledge.GetRepository(service).CreateKnowledgeBase(t.Context(), base); err != nil {
				t.Fatal(err)
			}
		} else {
			_, err = service.CreateKnowledgeBase(t.Context(), stranger, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "Unauthorized", Scope: scope})
			if !errors.Is(err, knowledge.ErrForbidden) {
				t.Fatalf("scope %s accepted cross-workspace creation", scope)
			}
			base, err = service.CreateKnowledgeBase(t.Context(), admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace", Name: "Protected", Scope: scope})
			if err != nil {
				t.Fatal(err)
			}
		}
		allowed, err := knowledge.CanReadForTest(t.Context(), service, stranger, base)
		if err != nil || allowed != (scope == knowledge.KnowledgeScopePublic) {
			t.Fatalf("scope %s changed visibility", scope)
		}
		if _, err := knowledge.RequireKnowledgeEditorForTest(t.Context(), service, stranger, base.ID); !errors.Is(err, knowledge.ErrForbidden) {
			t.Fatal("non-owner gained management rights", err)
		}
		foreign := stranger
		foreign.OrganizationIDs = []string{"foreign"}
		if allowed, err = knowledge.CanReadForTest(t.Context(), service, foreign, base); err != nil || allowed {
			t.Fatal("cross-organization gained access", err)
		}
	}
}

func TestLegacyWorkspaceEmbeddingBindingKeepsNamespaceHash(t *testing.T) {
	var binding knowledge.WorkspaceEmbeddingBinding
	if err := json.Unmarshal([]byte(`{"workspaceId":"workspace","gatewayId":"embedding","model":"embed/model","modelId":"embed/model","dimension":4,"credentialRevision":3}`), &binding); err != nil {
		t.Fatal(err)
	}
	value := knowledge.BuildNamespaceEmbedding("kb_legacy", &binding)
	if value.BindingID != "ebf09a07c679458ca5cd57bde7ce67081fac25516b72f6927f801c808fd3bed1" || knowledge.CredentialSourceForTest(binding) != llmgateway.CredentialSourceWorkspace {
		t.Fatal("legacy workspace binding changed")
	}
}
