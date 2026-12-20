package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	connectorbroker "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/broker"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

func TestEmployeeCultivationPlannerRequiresConfigurationAndRealModelOutput(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	request := employee.CultivationPlanRequest{Employee: employee.Instance{Configuration: &employee.Configuration{Instructions: "原步骤"}}, WorkspaceID: "ws", Guidance: "补充来源"}
	publisher := employeeCultivationPlanner{analysis: employeeAnalysis{runtime: &platformAssistantRuntimeFixture{}, models: platformAssistantModelsFixture{model: modelconfig.FrozenModel{Model: "model"}}}}
	request.Employee.Configuration = nil
	if _, err := publisher.PlanCultivation(t.Context(), principal, request); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("nil configuration error = %v", err)
	}

	request.Employee.Configuration = &employee.Configuration{Instructions: "原步骤"}
	runtime := &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: `{"changes":[{"target":"skill","title":"核对来源","after":"先列来源。","sources":["m1"]}]}`}}
	publisher.analysis.runtime = runtime
	changes, err := publisher.PlanCultivation(t.Context(), principal, request)
	if err != nil || len(changes) != 1 || changes[0].Title != "核对来源" {
		t.Fatalf("changes=%#v err=%v", changes, err)
	}
	if !strings.Contains(runtime.request.SystemPrompt, "不补造事实") || !strings.Contains(runtime.request.UserMessage, `"guidance":"补充来源"`) {
		t.Fatalf("request = %#v", runtime.request)
	}

	for _, raw := range []string{"", `{}`, `{"changes":null}`, `{"changes":[],"unexpected":true}`} {
		publisher.analysis.runtime = &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: raw}}
		if _, err := publisher.PlanCultivation(t.Context(), principal, request); err == nil {
			t.Fatalf("malformed output %q accepted", raw)
		}
	}
	publisher.analysis.runtime = &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: `{"changes":[]}`}}
	if changes, err := publisher.PlanCultivation(t.Context(), principal, request); err != nil || changes == nil || len(changes) != 0 {
		t.Fatalf("empty changes=%#v err=%v", changes, err)
	}
	publisher.analysis.runtime = &platformAssistantRuntimeFixture{err: errors.New("provider failed")}
	if _, err := publisher.PlanCultivation(t.Context(), principal, request); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("provider failure = %v", err)
	}
}

func TestCultivationMaterialsDefaultAndMissingKnowledge(t *testing.T) {
	t.Parallel()
	materials := employeeCultivationMaterials{}
	content, reason := materials.ReadCultivationMaterial(t.Context(), iam.Principal{}, employee.CultivationMaterial{Content: "内联资料"}, employee.ExecutionScope{})
	if content != "内联资料" || reason != "" {
		t.Fatalf("inline content=%q reason=%q", content, reason)
	}
	content, reason = materials.ReadCultivationMaterial(t.Context(), iam.Principal{}, employee.CultivationMaterial{Kind: employee.CultivationMaterialKnowledge}, employee.ExecutionScope{})
	if content != "" || reason != "knowledge_unavailable" {
		t.Fatalf("missing knowledge content=%q reason=%q", content, reason)
	}
	for err, want := range map[error]string{
		knowledge.ErrForbidden: "knowledge_forbidden",
		knowledge.ErrNotFound:  "knowledge_not_found",
		knowledge.ErrConflict:  "knowledge_not_published",
		errors.New("other"):    "knowledge_unavailable",
	} {
		if got := knowledgeMaterialReason(err); got != want {
			t.Fatalf("reason(%v) = %q, want %q", err, got, want)
		}
	}
}

type cultivationKnowledgeBackend struct {
	knowledge.Backend
	knowledge.DocumentWorkspaceBackend
	content []byte
	err     error
}

func (b cultivationKnowledgeBackend) ReadDocumentSource(context.Context, knowledge.BackendTarget, knowledge.BackendSource) ([]byte, error) {
	return b.content, b.err
}

type cultivationKnowledgeCipher struct{}

func (cultivationKnowledgeCipher) Version() string { return "test" }
func (cultivationKnowledgeCipher) Wrap(context.Context, []byte, []byte) (string, error) {
	return "", nil
}
func (cultivationKnowledgeCipher) Unwrap(context.Context, string, string, []byte) ([]byte, error) {
	return []byte("runtime-key"), nil
}

func cultivationKnowledgeService(t *testing.T, backend cultivationKnowledgeBackend) *knowledge.Service {
	t.Helper()
	return cultivationKnowledgeServiceWithStatus(t, backend, knowledge.KnowledgeBaseActive)
}

func cultivationKnowledgeServiceWithStatus(t *testing.T, backend cultivationKnowledgeBackend, status knowledge.KnowledgeBaseStatus) *knowledge.Service {
	t.Helper()
	ctx := t.Context()
	repository := knowledgetest.NewMemoryRepository()
	if _, err := repository.SaveOrganizationRuntime(ctx, knowledge.OrganizationRuntimeBinding{OrganizationID: "org-1", BaseURL: "http://lightrag"}, knowledge.RuntimeCredential{APIKey: knowledge.SecretEnvelope{Ciphertext: "ciphertext", KeyVersion: "v1"}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateKnowledgeBase(ctx, knowledge.KnowledgeBase{ID: "kb-1", OrganizationID: "org-1", OwnerWorkspaceID: "ws", Scope: knowledge.KnowledgeScopeWorkspace, Name: "团队库", DraftBackendKBID: "namespace", Status: status}); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateDocument(ctx, knowledge.Document{ID: "doc-1", KnowledgeBaseID: "kb-1", Path: "/doc.md", Title: "资料", Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceManual, ContentType: "text/markdown", DraftRevision: 1, DraftSource: knowledge.BackendSource{ObjectKey: "org/knowledge/doc-1/source", SHA256: "sha", ContentType: "text/markdown"}, CreatedBy: "owner"}); err != nil {
		t.Fatal(err)
	}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: cultivationKnowledgeCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestCultivationKnowledgeMaterialReadsPersistedContentAndRejectsEmpty(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "owner", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin, WorkspaceIDs: []string{"ws"}}
	material := employee.CultivationMaterial{Kind: employee.CultivationMaterialKnowledge, KnowledgeBaseID: "kb-1", DocumentID: "doc-1"}
	service := cultivationKnowledgeService(t, cultivationKnowledgeBackend{content: []byte("# 团队资料")})
	content, reason := (employeeCultivationMaterials{knowledge: service}).ReadCultivationMaterial(t.Context(), principal, material, employee.ExecutionScope{WorkspaceID: "ws"})
	if content != "# 团队资料" || reason != "" {
		t.Fatalf("content=%q reason=%q", content, reason)
	}
	service = cultivationKnowledgeService(t, cultivationKnowledgeBackend{content: []byte(" \n\t")})
	content, reason = (employeeCultivationMaterials{knowledge: service}).ReadCultivationMaterial(t.Context(), principal, material, employee.ExecutionScope{WorkspaceID: "ws"})
	if content != "" || reason != "knowledge_non_text" {
		t.Fatalf("empty content=%q reason=%q", content, reason)
	}
}

func TestCultivationKnowledgeMaterialReportsMissingDocument(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "owner", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin, WorkspaceIDs: []string{"ws"}}
	service := cultivationKnowledgeService(t, cultivationKnowledgeBackend{content: []byte("unused")})
	content, reason := (employeeCultivationMaterials{knowledge: service}).ReadCultivationMaterial(t.Context(), principal, employee.CultivationMaterial{Kind: employee.CultivationMaterialKnowledge, KnowledgeBaseID: "kb-1", DocumentID: "missing"}, employee.ExecutionScope{WorkspaceID: "ws"})
	if content != "" || reason != "knowledge_not_found" {
		t.Fatalf("content=%q reason=%q", content, reason)
	}
}

func TestCultivationKnowledgeMaterialHonorsRealAuthorization(t *testing.T) {
	t.Parallel()
	material := employee.CultivationMaterial{Kind: employee.CultivationMaterialKnowledge, KnowledgeBaseID: "kb-1", DocumentID: "doc-1"}
	outsider := iam.Principal{SubjectID: "outsider", Status: iam.UserActive, WorkspaceIDs: []string{"other"}, Memberships: []iam.Membership{{WorkspaceID: "other", OrganizationID: "org-1"}}}
	service := cultivationKnowledgeService(t, cultivationKnowledgeBackend{content: []byte("# 团队资料")})
	content, reason := (employeeCultivationMaterials{knowledge: service}).ReadCultivationMaterial(t.Context(), outsider, material, employee.ExecutionScope{WorkspaceID: "other"})
	if content != "" || reason != "knowledge_forbidden" {
		t.Fatalf("outsider content=%q reason=%q", content, reason)
	}
	archived := cultivationKnowledgeServiceWithStatus(t, cultivationKnowledgeBackend{content: []byte("# 团队资料")}, knowledge.KnowledgeBaseArchived)
	admin := iam.Principal{SubjectID: "owner", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin, WorkspaceIDs: []string{"ws"}}
	content, reason = (employeeCultivationMaterials{knowledge: archived}).ReadCultivationMaterial(t.Context(), admin, material, employee.ExecutionScope{WorkspaceID: "ws"})
	if content != "" || reason != "knowledge_not_published" {
		t.Fatalf("archived content=%q reason=%q", content, reason)
	}
}

func TestCultivationSkillPublisherCreatesExactIdempotentReleases(t *testing.T) {
	t.Parallel()
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	publisher := employeeCultivationSkills{capabilities: registry}
	principal := profilePrincipal("owner")
	value := employee.Instance{EmployeeID: "emp-123456789", AuthoringWorkspaceID: "ws"}
	change := employee.CultivationChange{ID: "chg_sources", Title: "核对来源", After: "# 核对来源\n\n先列出引用。"}
	scope := employee.ExecutionScope{WorkspaceID: "ws"}
	ref, err := publisher.PublishCultivationSkill(t.Context(), principal, value, change, scope)
	if err != nil {
		t.Fatal(err)
	}
	if ref.Kind != "skill" || ref.Version != "1.0.0" || !strings.HasPrefix(ref.Digest, "sha256:") || ref.AssetID == "" {
		t.Fatalf("ref = %#v", ref)
	}
	replayed, err := publisher.PublishCultivationSkill(t.Context(), principal, value, change, scope)
	if err != nil || replayed != ref {
		t.Fatalf("replay = %#v err=%v", replayed, err)
	}
	changed := change
	changed.After = "# 核对来源\n\n先列出引用和日期。"
	if _, err = publisher.PublishCultivationSkill(t.Context(), principal, value, changed, scope); !errors.Is(err, employee.ErrIdempotencyConflict) {
		t.Fatalf("changed content error = %v", err)
	}
	if _, err = (employeeCultivationSkills{}).PublishCultivationSkill(t.Context(), principal, value, change, scope); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("nil registry error = %v", err)
	}
}

func TestCultivationSkillResolverChecksWorkspaceAndRegistryPresence(t *testing.T) {
	t.Parallel()
	ref := employee.CapabilityRef{Kind: "skill", Name: "cite", Version: "1.0.0"}
	if available, err := (employeeCultivationSkills{}).ResolveCultivationSkill(t.Context(), profilePrincipal("owner"), employee.ExecutionScope{WorkspaceID: "ws"}, ref); available || !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("nil registry available=%v err=%v", available, err)
	}
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	if available, err := (employeeCultivationSkills{capabilities: registry}).ResolveCultivationSkill(t.Context(), profilePrincipal("owner"), employee.ExecutionScope{}, ref); available || !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("missing workspace available=%v err=%v", available, err)
	}
}

func TestCultivationLarkReasonMapsEveryConnectorFailure(t *testing.T) {
	t.Parallel()
	cases := map[error]string{
		enterpriseconnector.ErrScopeMissing:         "lark_scope_missing",
		enterpriseconnector.ErrAuthorizationExpired: "lark_authorization_expired",
		enterpriseconnector.ErrAuthorizationDenied:  "lark_authorization_denied",
		enterpriseconnector.ErrConnectionRevoked:    "lark_connection_revoked",
		enterpriseconnector.ErrAuthorization:        "lark_authorization_required",
		enterpriseconnector.ErrForbidden:            "lark_forbidden",
		connectorbroker.ErrNotFound:                 "lark_connection_not_found",
		enterpriseconnector.ErrNotFound:             "lark_connection_not_found",
		enterpriseconnector.ErrInvalid:              "lark_invalid_url",
		enterpriseconnector.ErrProviderUnavailable:  "lark_provider_unavailable",
		enterpriseconnector.ErrSecretUnavailable:    "lark_provider_unavailable",
		errors.New("other"):                         "lark_unavailable",
	}
	for err, want := range cases {
		if got := cultivationLarkReason(err); got != want {
			t.Fatalf("reason(%v) = %q, want %q", err, got, want)
		}
	}
}

type cultivationStoreFailureMetadata struct {
	capabilityregistry.MetadataRepository
	failPublish bool
}

func (f cultivationStoreFailureMetadata) Store(ctx context.Context, value capabilityregistry.Capability, revisions capabilityregistry.ExpectedRevisions) error {
	if f.failPublish && len(value.Releases) == 0 {
		return f.MetadataRepository.Store(ctx, value, revisions)
	}
	return errors.New("capability store failed")
}

func TestCultivationSkillPublicationMapsDraftAndPublishFailures(t *testing.T) {
	t.Parallel()
	principal := profilePrincipal("owner")
	value := employee.Instance{EmployeeID: "emp-123456789", AuthoringWorkspaceID: "ws"}
	change := employee.CultivationChange{ID: "chg_sources", Title: "核对来源", After: "# 核对来源"}
	for _, tc := range []struct {
		name string
		fail cultivationStoreFailureMetadata
	}{
		{name: "draft"},
		{name: "publish", fail: cultivationStoreFailureMetadata{failPublish: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := tc.fail
			metadata.MetadataRepository = capabilityregistry.NewMemory()
			registry, err := capabilityregistry.New(metadata, &managedAssetBlobs{values: map[string][]byte{}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = (employeeCultivationSkills{capabilities: registry}).PublishCultivationSkill(t.Context(), principal, value, change, employee.ExecutionScope{WorkspaceID: "ws"}); !errors.Is(err, employee.ErrUnavailable) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestCultivationSkillNameKeepsDeterministicBoundedIdentity(t *testing.T) {
	t.Parallel()
	if got := cultivationSkillName("employee-identifier", "change_identifier_long"); got != "employee-employee-cultivation-changeidenti" {
		t.Fatalf("name = %q", got)
	}
	if got := cultivationSkillName("short", "id"); got != "employee-short-cultivation-id" {
		t.Fatalf("short name = %q", got)
	}
}

func TestCultivationSkillHelpersCoverScopeAndReleaseMatching(t *testing.T) {
	t.Parallel()
	current := capabilityregistry.Capability{ID: "cap-1", Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: "digest"}}}
	if ref, found, err := existingCultivationSkill(current, "name", "1.0.0", "digest"); err != nil || !found || ref.AssetID != "cap-1" || ref.Digest != "sha256:digest" {
		t.Fatalf("matching release = %#v found=%v err=%v", ref, found, err)
	}
	if _, found, err := existingCultivationSkill(current, "name", "1.0.0", "other"); !found || !errors.Is(err, employee.ErrIdempotencyConflict) {
		t.Fatalf("conflicting release found=%v err=%v", found, err)
	}
	if _, found, err := existingCultivationSkill(current, "name", "2.0.0", "digest"); found || err != nil {
		t.Fatalf("missing release found=%v err=%v", found, err)
	}
	if _, err := publishedCultivationSkill(capabilityregistry.Capability{}, "name", "1.0.0"); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("missing published release = %v", err)
	}
	if ref, err := publishedCultivationSkill(current, "name", "1.0.0"); err != nil || ref.Digest != "sha256:digest" {
		t.Fatalf("published release = %#v err=%v", ref, err)
	}
}

type cultivationFailingMetadata struct {
	capabilityregistry.MetadataRepository
	err error
}

func (f cultivationFailingMetadata) Load(context.Context, string) (capabilityregistry.Capability, error) {
	return capabilityregistry.Capability{}, f.err
}

func TestCultivationSkillLookupAndResolveFailuresAreDistinct(t *testing.T) {
	t.Parallel()
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	publisher := employeeCultivationSkills{capabilities: registry}
	if _, err := publisher.findCultivationCapability(t.Context(), iam.Principal{}, "ws", "name"); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("list failure = %v", err)
	}
	down := errors.New("capability metadata unavailable")
	failing, err := capabilityregistry.New(cultivationFailingMetadata{MetadataRepository: capabilityregistry.NewMemory(), err: down}, &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	if available, err := (employeeCultivationSkills{capabilities: failing}).ResolveCultivationSkill(t.Context(), profilePrincipal("owner"), employee.ExecutionScope{WorkspaceID: "ws"}, employee.CapabilityRef{Kind: "skill", Name: "cite", Version: "1.0.0"}); available || !errors.Is(err, down) {
		t.Fatalf("registry failure available=%v err=%v", available, err)
	}
}
