package knowledge_test

import (
	"context"
	"encoding/json"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"strings"
	"testing"
	"time"
)

func TestMemoryRepositoryPromoteReleaseIsAtomic(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	now := time.Now().UTC()
	base := knowledge.KnowledgeBase{ID: "base", OwnerWorkspaceID: "workspace", Name: "KB", DraftBackendKBID: "draft", Status: knowledge.KnowledgeBaseActive, Revision: 2, CreatedAt: now, UpdatedAt: now}
	release := knowledge.Release{ID: "release", KnowledgeBaseID: base.ID, SourceRevision: 2, Status: knowledge.ReleasePublishing, CreatedAt: now}
	if err := repository.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateRelease(t.Context(), release); err != nil {
		t.Fatal(err)
	}
	release.Status, base.LatestReleaseID = knowledge.ReleaseReady, release.ID
	if err := repository.PromoteRelease(t.Context(), release, base, 1); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("expected CAS conflict, got %v", err)
	}
	stored, err := repository.GetRelease(t.Context(), release.ID)
	if err != nil || stored.Status != knowledge.ReleasePublishing {
		t.Fatalf("release changed despite failed promotion: %#v err=%v", stored, err)
	}
}

func TestConfigureOrganizationRuntimeKeepsCredentialServerSide(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: &testBackend{}, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	binding, err := service.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SubjectID: "admin", SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "internal-secret"})
	if err != nil || binding.OrganizationID != "org-a" {
		t.Fatalf("binding=%#v err=%v", binding, err)
	}
	encoded, _ := json.Marshal(binding)
	if strings.Contains(string(encoded), "apiKey") || strings.Contains(string(encoded), "internal-secret") {
		t.Fatalf("runtime credential escaped browser contract: %s", encoded)
	}
}

func TestPlatformOperatorCanManageOrganizationRuntime(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: &testBackend{}, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	operator := knowledge.Principal{SubjectID: "operations", PlatformOperator: true}
	binding, err := service.ConfigureOrganizationRuntime(t.Context(), operator, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "internal-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.GetOrganizationRuntime(t.Context(), operator, binding.OrganizationID); err != nil {
		t.Fatal(err)
	}
}

func TestCreateKnowledgeBaseRecoversAfterRuntimeConfiguration(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: &testBackend{draftID: "namespace"}, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	principal := knowledge.Principal{SubjectID: "admin", SystemAdmin: true, WorkspaceOrganizations: map[string]string{"workspace-1": "org-1"}}
	request := knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-1", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Lattice Hub"}
	if _, err = service.CreateKnowledgeBase(t.Context(), principal, request); !errors.Is(err, knowledge.ErrRuntimeNotConfigured) {
		t.Fatalf("create without runtime error=%v, want ErrRuntimeNotConfigured", err)
	}
	if bases, err := service.ListWorkspace(t.Context(), principal, "workspace-1"); err != nil || len(bases) != 0 {
		t.Fatalf("failed creation left metadata: bases=%v err=%v", bases, err)
	}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), principal, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-1", BaseURL: "https://lightrag.invalid", APIKey: "test-secret"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), principal, request)
	if err != nil || base.OrganizationID != "org-1" || base.Name != request.Name {
		t.Fatalf("create after runtime configuration: base=%+v err=%v", base, err)
	}
}

type creationCountingRepository struct {
	*knowledgetest.MemoryRepository
	creates int
}

func (r *creationCountingRepository) CreateKnowledgeBase(ctx context.Context, base knowledge.KnowledgeBase) error {
	r.creates++
	return r.MemoryRepository.CreateKnowledgeBase(ctx, base)
}

type creationCountingBackend struct {
	*testBackend
	creates int
}

func (b *creationCountingBackend) CreateDraft(ctx context.Context, target knowledge.BackendTarget, request knowledge.CreateDraftRequest) (knowledge.BackendKnowledgeBase, error) {
	b.creates++
	return b.testBackend.CreateDraft(ctx, target, request)
}

func TestCreateKnowledgeBaseScope(t *testing.T) {
	repository := &creationCountingRepository{MemoryRepository: knowledgetest.NewMemoryRepository()}
	backend := &creationCountingBackend{testBackend: &testBackend{draftID: "namespace"}}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	principal := knowledge.Principal{SubjectID: "owner", SystemAdmin: true, WorkspaceOrganizations: map[string]string{"team": "org"}}
	if _, err := service.ConfigureOrganizationRuntime(t.Context(), principal, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org", BaseURL: "https://lightrag.invalid", APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		input knowledge.KnowledgeScope
		want  knowledge.KnowledgeScope
	}{{"", knowledge.KnowledgeScopeWorkspace}, {knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeScopeWorkspace}, {knowledge.KnowledgeScopePublic, knowledge.KnowledgeScopePublic}} {
		base, err := service.CreateKnowledgeBase(t.Context(), principal, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "team", Scope: test.input, Name: "KB"})
		if err != nil || base.Scope != test.want || base.OwnerSubjectID != "" {
			t.Fatalf("scope %q: base=%+v err=%v", test.input, base, err)
		}
	}
	before, err := repository.ListKnowledgeBases(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	beforeCreates, beforeWrites := backend.creates, repository.creates
	for _, scope := range []knowledge.KnowledgeScope{knowledge.KnowledgeScopeSelf, "unknown"} {
		if _, err := service.CreateKnowledgeBase(t.Context(), principal, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "team", Scope: scope, Name: "rejected"}); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("scope %q: got %v, want ErrInvalid", scope, err)
		}
	}
	after, err := repository.ListKnowledgeBases(t.Context())
	if err != nil || len(after) != len(before) || backend.creates != beforeCreates || repository.creates != beforeWrites {
		t.Fatalf("rejected creation changed backend or repository: before=%d after=%d creates=%d err=%v", len(before), len(after), backend.creates-beforeCreates, err)
	}
}

type testCipher struct{}

func (testCipher) Version() string { return "test-v1" }
func (testCipher) Wrap(_ context.Context, plaintext, aad []byte) (string, error) {
	return string(aad) + "|" + string(plaintext), nil
}
func (testCipher) Unwrap(_ context.Context, _ string, ciphertext string, aad []byte) ([]byte, error) {
	prefix := string(aad) + "|"
	if len(ciphertext) < len(prefix) || ciphertext[:len(prefix)] != prefix {
		return nil, knowledge.ErrForbidden
	}
	return []byte(ciphertext[len(prefix):]), nil
}

type testBackend struct {
	draftID       string
	taskID        string
	release       string
	status        knowledge.BackendOperationStatus
	searches      []knowledge.BackendTarget
	searchedKBIDs []string
	deleted       []string
	listed        []struct {
		target knowledge.BackendTarget
		kbID   string
	}
	readDocumentIDs    []string
	updatedDocumentIDs []string
	updatedDocuments   []knowledge.CreateManualDocumentRequest
}

func (b *testBackend) CreateDraft(context.Context, knowledge.BackendTarget, knowledge.CreateDraftRequest) (knowledge.BackendKnowledgeBase, error) {
	return knowledge.BackendKnowledgeBase{ID: b.draftID}, nil
}
func (b *testBackend) CreateManualDocument(context.Context, knowledge.BackendTarget, string, knowledge.CreateManualDocumentRequest) (knowledge.BackendDocument, error) {
	return knowledge.BackendDocument{ID: "document-1", Title: "Runbook", ParseStatus: "pending"}, nil
}
func (b *testBackend) UpdateManualDocument(_ context.Context, _ knowledge.BackendTarget, id string, input knowledge.CreateManualDocumentRequest) (knowledge.BackendDocument, error) {
	b.updatedDocumentIDs = append(b.updatedDocumentIDs, id)
	b.updatedDocuments = append(b.updatedDocuments, input)
	return knowledge.BackendDocument{ID: id, Title: input.Title, ParseStatus: "pending", Source: "manual", FileType: "manual"}, nil
}
func (b *testBackend) ReadDocumentContent(_ context.Context, _ knowledge.BackendTarget, id string) (string, error) {
	b.readDocumentIDs = append(b.readDocumentIDs, id)
	return "# Existing runbook", nil
}
func (b *testBackend) ListDocuments(_ context.Context, target knowledge.BackendTarget, kbID string) ([]knowledge.BackendDocument, error) {
	b.listed = append(b.listed, struct {
		target knowledge.BackendTarget
		kbID   string
	}{target: target, kbID: kbID})
	return []knowledge.BackendDocument{{ID: "document-1", Title: "Runbook", ParseStatus: "completed", Source: "manual"}}, nil
}
func (b *testBackend) UploadDocument(context.Context, knowledge.BackendTarget, string, knowledge.UploadDocumentRequest) (knowledge.BackendDocument, error) {
	return knowledge.BackendDocument{ID: "upload-1", Title: "guide.pdf", ParseStatus: "pending", Source: "file", FileType: "pdf"}, nil
}
func (b *testBackend) StartRelease(context.Context, knowledge.BackendTarget, string) (knowledge.BackendReleaseOperation, error) {
	return knowledge.BackendReleaseOperation{TaskID: b.taskID, Status: knowledge.BackendOperationPending}, nil
}
func (b *testBackend) GetReleaseOperation(context.Context, knowledge.BackendTarget, string) (knowledge.BackendReleaseOperation, error) {
	return knowledge.BackendReleaseOperation{TaskID: b.taskID, TargetKBID: b.release, Status: b.status}, nil
}
func (b *testBackend) DeleteKnowledgeBase(_ context.Context, _ knowledge.BackendTarget, id string) error {
	b.deleted = append(b.deleted, id)
	return nil
}
func (b *testBackend) Search(_ context.Context, target knowledge.BackendTarget, kbID, _ string, _ int) ([]knowledge.BackendSearchHit, error) {
	b.searches = append(b.searches, target)
	b.searchedKBIDs = append(b.searchedKBIDs, kbID)
	return []knowledge.BackendSearchHit{{DocumentID: "doc-1", ChunkID: "chunk-1", Title: "Runbook", Content: "restart safely", Score: 0.8}}, nil
}

func TestPublishedReleaseGrantAndImmediateRevoke(t *testing.T) {
	now := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	backend.draftID = "draft-kb"
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	systemAdmin := knowledge.Principal{SubjectID: "system", OrganizationIDs: []string{"org-a"}, SystemAdmin: true, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, configureErr := service.ConfigureOrganizationRuntime(t.Context(), owner, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://attacker.invalid", APIKey: "attacker"}); !errors.Is(configureErr, knowledge.ErrForbidden) {
		t.Fatalf("workspace admin configured backend endpoint: %v", configureErr)
	}
	_, err = service.ConfigureOrganizationRuntime(t.Context(), systemAdmin, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime-secret"})
	if err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "Operations"})
	if err != nil {
		t.Fatal(err)
	}
	if base.DraftBackendKBID != "draft-kb" {
		t.Fatalf("unexpected draft backend id %q", base.DraftBackendKBID)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Path: "operations.md", Title: "Operations", Content: "restart safely"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision}); err != nil {
		t.Fatal(err)
	}
	if got, err := service.ListAccessible(t.Context(), viewer); err != nil || len(got) != 0 {
		t.Fatalf("private knowledge leaked before grant: got=%#v err=%v", got, err)
	}
	grant, err := service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := service.GetDetail(t.Context(), viewer, base.ID)
	if err != nil || detail.CanManage || len(detail.Grants) != 0 {
		t.Fatalf("shared release detail failed: detail=%#v err=%v", detail, err)
	}
	hits, err := service.Search(t.Context(), viewer, "restart", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("granted search failed: hits=%#v err=%v", hits, err)
	}
	if len(backend.searches) != 1 || backend.searches[0].APIKey != "runtime-secret" {
		t.Fatalf("search did not use owner retrieve credential: %#v", backend.searches)
	}
	backend.searches = nil
	if scoped, searchErr := service.SearchInBase(t.Context(), viewer, base.ID, "restart", 5); searchErr != nil || len(scoped) != 1 || len(backend.searches) != 1 {
		t.Fatalf("scoped search failed: hits=%#v searches=%d err=%v", scoped, len(backend.searches), searchErr)
	}
	backend.searchHits = []knowledge.BackendSearchHit{
		{DocumentID: draft.ID, ChunkID: "stale", Score: 0.99, Metadata: map[string]any{"indexVersion": "old-revision"}},
		{DocumentID: draft.ID, ChunkID: "missing", Score: 0.95},
		{DocumentID: draft.ID, ChunkID: "invalid", Score: 0.9, Metadata: map[string]any{"indexVersion": 42}},
		{DocumentID: draft.ID, ChunkID: "current", Score: 0.8, Metadata: map[string]any{"indexVersion": backend.publishedVersionID}},
	}
	versioned, searchErr := service.SearchInBase(t.Context(), viewer, base.ID, "restart", 5)
	if searchErr != nil || len(versioned) != 1 || versioned[0].ChunkID != "current" || versioned[0].DocumentRevisionID != backend.publishedVersionID {
		t.Fatalf("search misattributed stale or unversioned chunk: hits=%#v err=%v", versioned, searchErr)
	}
	if err = service.RevokeGrant(t.Context(), owner, base.ID, grant.ID); err != nil {
		t.Fatal(err)
	}
	backend.searches = nil
	if _, searchErr := service.SearchInBase(t.Context(), viewer, base.ID, "restart", 5); !errors.Is(searchErr, knowledge.ErrForbidden) || len(backend.searches) != 0 {
		t.Fatalf("revoked viewer searched base: searches=%d err=%v", len(backend.searches), searchErr)
	}
	if _, err = service.GetDetail(t.Context(), viewer, base.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("revoked viewer retained detail access: %v", err)
	}
	if got, err := service.ListAccessible(t.Context(), viewer); err != nil || len(got) != 0 {
		t.Fatalf("revoked knowledge remained visible: got=%#v err=%v", got, err)
	}
	archived, err := service.Archive(t.Context(), owner, base.ID)
	if err != nil || archived.Status != knowledge.KnowledgeBaseArchived {
		t.Fatalf("archive: %#v %v", archived, err)
	}
	tombstone, err := service.Purge(t.Context(), owner, base.ID)
	if err != nil || tombstone.KnowledgeBaseID != base.ID {
		t.Fatalf("purge: %#v %v", tombstone, err)
	}
	if len(backend.testBackend.deleted) != 1 || backend.testBackend.deleted[0] != "draft-kb" {
		t.Fatalf("unexpected backend deletes %#v", backend.testBackend.deleted)
	}
}

func TestManualDocumentReadAndUpdateRequireOwnerWorkspaceAdmin(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := &testBackend{draftID: "draft-kb"}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", WorkspaceIDs: []string{"workspace-a"}, WorkspaceViewerIDs: []string{"workspace-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "default", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateManualDocument(t.Context(), owner, knowledge.CreateManualDocumentInput{KnowledgeBaseID: base.ID, Title: "Runbook", Content: "# Existing runbook"}); err != nil {
		t.Fatal(err)
	}
	manual, err := service.GetManualDocument(t.Context(), owner, base.ID, "document-1")
	if err != nil || manual.ID != "document-1" || manual.Content != "# Existing runbook" {
		t.Fatalf("read manual document: %#v err=%v", manual, err)
	}
	if _, err = service.GetManualDocument(t.Context(), viewer, base.ID, "document-1"); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("viewer read editable draft content: %v", err)
	}
	updated, err := service.UpdateManualDocument(t.Context(), owner, knowledge.UpdateManualDocumentInput{KnowledgeBaseID: base.ID, DocumentID: "document-1", Title: "Runbook v2", Content: "# Updated runbook"})
	if err != nil || updated.ID != "document-1" || updated.Title != "Runbook v2" {
		t.Fatalf("update manual document: %#v err=%v", updated, err)
	}
	if _, err = service.UpdateManualDocument(t.Context(), viewer, knowledge.UpdateManualDocumentInput{KnowledgeBaseID: base.ID, DocumentID: "document-1", Title: "Forbidden", Content: "no"}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("viewer updated owner draft: %v", err)
	}
	if err = repository.SaveExternalDocument(t.Context(), knowledge.ExternalDocumentBinding{WorkspaceID: "workspace-a", ProjectID: "project-a", Provider: "lark", ExternalDocumentID: "source-doc", KnowledgeBaseID: base.ID, BackendDocumentID: "document-1"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = service.UpdateManualDocument(t.Context(), owner, knowledge.UpdateManualDocumentInput{KnowledgeBaseID: base.ID, DocumentID: "document-1", Title: "Locally changed", Content: "forbidden"}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("external source accepted legacy manual update: %v", err)
	}
}

func TestKnowledgeMaintenanceTiersKeepViewersReadOnly(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := &testBackend{draftID: "draft-kb"}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "default", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	admin := knowledge.Principal{SubjectID: "admin", OrganizationIDs: []string{"default"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}}
	member := knowledge.Principal{SubjectID: "member", OrganizationIDs: []string{"default"}, WorkspaceIDs: []string{"workspace-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"default"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceViewerIDs: []string{"workspace-a"}}

	base, err := service.CreateKnowledgeBase(t.Context(), admin, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateKnowledgeBase(t.Context(), viewer, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "Viewer KB"}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("viewer create = %v, want forbidden", err)
	}
	own, err := service.CreateKnowledgeBase(t.Context(), member, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "Member KB"})
	if err != nil {
		t.Fatalf("member create = %v", err)
	}
	if detail, getErr := service.GetDetail(t.Context(), member, own.ID); getErr != nil || !detail.CanManage {
		t.Fatalf("member own detail = %#v, %v", detail, getErr)
	}
	if detail, getErr := service.GetDetail(t.Context(), member, base.ID); getErr != nil || !detail.CanManage || detail.CanDelete {
		t.Fatalf("member other detail = %#v, %v", detail, getErr)
	}
	if _, err = service.CreateManualDocument(t.Context(), member, knowledge.CreateManualDocumentInput{KnowledgeBaseID: base.ID, Title: "Shared", Content: "edited by member"}); err != nil {
		t.Fatalf("member writes other KB = %v", err)
	}
	if _, err = service.Archive(t.Context(), member, base.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("member archives other KB = %v, want forbidden", err)
	}
	stored, err := repository.GetKnowledgeBase(t.Context(), base.ID)
	if err != nil || stored.CreatedBy != admin.SubjectID || !stored.CreatedAt.Equal(base.CreatedAt) || stored.UpdatedBy != member.SubjectID {
		t.Fatalf("shared KB audit = %#v, %v", stored, err)
	}
	if detail, getErr := service.GetDetail(t.Context(), viewer, base.ID); getErr != nil || detail.CanManage {
		t.Fatalf("viewer detail = %#v, %v", detail, getErr)
	}
	if detail, getErr := service.GetDetail(t.Context(), viewer, own.ID); getErr != nil || detail.CanManage {
		t.Fatalf("viewer own KB detail = %#v, %v", detail, getErr)
	}
}

func TestWorkspaceGrantRequiresAuthoritativeActiveWorkspace(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := &testBackend{draftID: "draft-kb"}
	service, err := knowledge.New(knowledge.Config{
		Repository: repository, Backend: backend, Cipher: testCipher{},
		ValidateWorkspace: func(_ context.Context, workspaceID string) error {
			if workspaceID == "workspace-a" || workspaceID == "workspace-b" {
				return nil
			}
			return knowledge.ErrNotFound
		},
		WorkspaceOrganization: func(_ context.Context, workspaceID string) (string, error) {
			if workspaceID == "workspace-a" || workspaceID == "workspace-b" {
				return "org-a", nil
			}
			return "", knowledge.ErrNotFound
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	admin := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), admin, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "missing-workspace"}); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("nonexistent workspace grant was accepted: %v", err)
	}
	if _, err = service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"}); err != nil {
		t.Fatalf("active workspace grant was rejected: %v", err)
	}
}

func TestExternalDocumentImportWritesOnlyLightRAGAndIsIdempotent(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := &testBackend{draftID: "external-draft"}
	service, _ := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	admin := knowledge.Principal{SubjectID: "admin", WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	if _, err := service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "default", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	input := knowledge.ImportExternalDocumentInput{WorkspaceID: "workspace-a", ProjectID: "project-a", Provider: "lark", ExternalDocumentID: "doc-a", Title: "Spec", Markdown: "# v1", SHA256: strings.Repeat("a", 64)}
	created, err := service.ImportExternalDocument(t.Context(), admin, input)
	if err != nil || created.Status != knowledge.ExternalImportCreated || created.Revision != 1 {
		t.Fatalf("create external: %#v err=%v", created, err)
	}
	unchanged, err := service.ImportExternalDocument(t.Context(), admin, input)
	if err != nil || unchanged.Status != knowledge.ExternalImportUnchanged || unchanged.Revision != 1 {
		t.Fatalf("unchanged external: %#v err=%v", unchanged, err)
	}
	input.Markdown, input.SHA256 = "# v2", strings.Repeat("b", 64)
	updated, err := service.ImportExternalDocument(t.Context(), admin, input)
	if err != nil || updated.Status != knowledge.ExternalImportUpdated || updated.Revision != 2 {
		t.Fatalf("update external: %#v err=%v", updated, err)
	}
	bases, _ := service.ListWorkspace(t.Context(), admin, "workspace-a")
	if len(bases) != 1 || bases[0].ProjectID != "project-a" {
		t.Fatalf("unexpected project KBs %#v", bases)
	}
}

func TestExternalDocumentImportRejectsNonHexDigest(t *testing.T) {
	service, _ := knowledge.New(knowledge.Config{Repository: knowledgetest.NewMemoryRepository(), Backend: &testBackend{}, Cipher: testCipher{}})
	admin := knowledge.Principal{SubjectID: "admin", WorkspaceAdminIDs: []string{"workspace-a"}}
	_, err := service.ImportExternalDocument(t.Context(), admin, knowledge.ImportExternalDocumentInput{
		WorkspaceID:        "workspace-a",
		ProjectID:          "project-a",
		Provider:           "lark",
		ExternalDocumentID: "doc-a",
		Title:              "Spec",
		Markdown:           "# content",
		SHA256:             strings.Repeat("z", 64),
	})
	if !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("expected invalid digest error, got %v", err)
	}
}
