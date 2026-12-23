package knowledge_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type documentWorkspaceTestBackend struct {
	*testBackend
	sources             map[string][]byte
	deleted             []string
	publishedDocumentID string
	publishedVersionID  string
	searchHits          []knowledge.BackendSearchHit
	statusError         error
	observedStatus      string
	observedStatuses    map[string]string
	omitCheckedAt       bool
	publishedStatus     string
	retryBuildID        string
	retryErr            error
	retries             int
}

func TestReadonlyDocumentAndFoldersUseLatestSavedMetadata(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: newDocumentWorkspaceTestBackend(), Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Metadata"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateFolder(t.Context(), owner, knowledge.CreateFolderInput{KnowledgeBaseID: base.ID, Path: "published"}); err != nil {
		t.Fatal(err)
	}
	initial, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, ParentPath: "published", Title: "Published title", Content: "# published"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: initial.ID, ExpectedDraftRevision: initial.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateFolder(t.Context(), owner, knowledge.CreateFolderInput{KnowledgeBaseID: base.ID, Path: "draft"}); err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: initial.ID, Title: "Secret draft title", Content: "# secret", ContentType: "text/plain", ExpectedDraftRevision: initial.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	draft, err = service.MoveWorkspaceDocument(t.Context(), owner, knowledge.MoveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: initial.ID, Path: "draft/secret.md", ExpectedDraftRevision: draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	ownerDetail, err := service.GetWorkspaceDocument(t.Context(), owner, base.ID, initial.ID)
	if err != nil || ownerDetail.Title != "Secret draft title" || ownerDetail.Path != "draft/secret.md" || ownerDetail.ContentType != "text/plain" {
		t.Fatalf("owner draft=%#v err=%v", ownerDetail, err)
	}
	readonly, err := service.GetWorkspaceDocument(t.Context(), viewer, base.ID, initial.ID)
	if err != nil || readonly.Content != "# secret" || readonly.Path != "draft/secret.md" || readonly.Title != "Secret draft title" {
		t.Fatalf("readonly latest=%#v err=%v", readonly, err)
	}
	listed, err := service.ListWorkspaceDocuments(t.Context(), viewer, base.ID)
	if err != nil || len(listed) != 1 || listed[0].Path != "draft/secret.md" {
		t.Fatalf("readonly list=%#v err=%v", listed, err)
	}
	folders, err := service.ListFolders(t.Context(), viewer, base.ID)
	if err != nil || len(folders) != 2 {
		t.Fatalf("readonly folders=%#v err=%v", folders, err)
	}

}

func (b *documentWorkspaceTestBackend) RetryDocumentRevision(_ context.Context, _ knowledge.BackendTarget, documentID, versionID string) (knowledge.BackendPublishedRevision, error) {
	b.retries++
	if b.retryErr != nil {
		return knowledge.BackendPublishedRevision{}, b.retryErr
	}
	build := b.retryBuildID
	if build == "" {
		build = "retry-" + versionID
	}
	return knowledge.BackendPublishedRevision{DocumentID: documentID, VersionID: versionID, BuildID: build, Status: "indexing"}, nil
}

func newDocumentWorkspaceTestBackend() *documentWorkspaceTestBackend {
	return &documentWorkspaceTestBackend{testBackend: &testBackend{draftID: "kb_namespace"}, sources: map[string][]byte{}}
}

func (b *documentWorkspaceTestBackend) StoreDocumentSource(_ context.Context, target knowledge.BackendTarget, documentID, sourceID, name string, content []byte, contentType string) (knowledge.BackendSource, error) {
	key := "org/" + target.OrganizationID + "/knowledge/" + documentID + "/" + sourceID + "/" + name
	b.sources[key] = append([]byte(nil), content...)
	return knowledge.BackendSource{ObjectKey: key, SHA256: digestKnowledgeTestContent(content), ContentType: contentType}, nil
}

func (b *documentWorkspaceTestBackend) ReadDocumentSource(_ context.Context, _ knowledge.BackendTarget, source knowledge.BackendSource) ([]byte, error) {
	value, ok := b.sources[source.ObjectKey]
	if !ok {
		return nil, knowledge.ErrNotFound
	}
	return append([]byte(nil), value...), nil
}

func (b *documentWorkspaceTestBackend) PublishDocumentRevision(_ context.Context, _ knowledge.BackendTarget, _ string, documentID, versionID, _ string, _ string, _ knowledge.BackendSource) (knowledge.BackendPublishedRevision, error) {
	b.publishedDocumentID = documentID
	b.publishedVersionID = versionID
	status := b.publishedStatus
	if status == "" {
		status = "ready"
	}
	return knowledge.BackendPublishedRevision{DocumentID: documentID, VersionID: versionID, BuildID: "build-" + versionID, Status: status}, nil
}

func (b *documentWorkspaceTestBackend) Search(_ context.Context, target knowledge.BackendTarget, knowledgeBaseID string, _ string, _ int) ([]knowledge.BackendSearchHit, error) {
	b.searches = append(b.searches, target)
	b.searchedKBIDs = append(b.searchedKBIDs, knowledgeBaseID)
	if b.searchHits != nil {
		return b.searchHits, nil
	}
	return []knowledge.BackendSearchHit{{DocumentID: b.publishedDocumentID, ChunkID: "chunk-1", Title: "Runbook", Content: "restart safely", Score: 0.8, Metadata: map[string]any{"indexVersion": b.publishedVersionID}}}, nil
}

func (b *documentWorkspaceTestBackend) GetDocumentRevisionStatus(_ context.Context, _ knowledge.BackendTarget, documentID, versionID string) (knowledge.BackendPublishedRevision, error) {
	if b.statusError != nil {
		return knowledge.BackendPublishedRevision{}, b.statusError
	}
	status := b.observedStatus
	if value := b.observedStatuses[versionID]; value != "" {
		status = value
	}
	if status == "" {
		status = "ready"
	}
	checkedAt := time.Date(2026, 9, 11, 0, 0, 0, 0, time.UTC)
	if b.omitCheckedAt {
		return knowledge.BackendPublishedRevision{DocumentID: documentID, VersionID: versionID, BuildID: "build-" + versionID, Status: status}, nil
	}
	return knowledge.BackendPublishedRevision{DocumentID: documentID, VersionID: versionID, BuildID: "build-" + versionID, Status: status, CheckedAt: &checkedAt}, nil
}

func (b *documentWorkspaceTestBackend) DeleteDocumentRevision(_ context.Context, _ knowledge.BackendTarget, documentID, versionID string) error {
	b.deleted = append(b.deleted, documentID+":"+versionID)
	return nil
}

func digestKnowledgeTestContent(value []byte) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}

func TestCreateFolderCreatesMissingHierarchy(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: newDocumentWorkspaceTestBackend(), Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateFolder(t.Context(), owner, knowledge.CreateFolderInput{KnowledgeBaseID: base.ID, Path: "test"}); err != nil {
		t.Fatalf("create existing ancestor: %v", err)
	}

	created, err := service.CreateFolder(t.Context(), owner, knowledge.CreateFolderInput{KnowledgeBaseID: base.ID, Path: "test/dir1/dir2"})
	if err != nil {
		t.Fatalf("create nested folder: %v", err)
	}
	if created.Path != "test/dir1/dir2" {
		t.Fatalf("created path=%q, want test/dir1/dir2", created.Path)
	}
	folders, err := service.ListFolders(t.Context(), owner, base.ID)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0, len(folders))
	for _, folder := range folders {
		paths = append(paths, folder.Path)
	}
	if got, want := strings.Join(paths, ","), "test,test/dir1,test/dir1/dir2"; got != want {
		t.Fatalf("folder paths=%q, want %q", got, want)
	}
	if _, err = service.CreateFolder(t.Context(), owner, knowledge.CreateFolderInput{KnowledgeBaseID: base.ID, Path: "test/dir1/dir2"}); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("duplicate nested folder err=%v, want ErrConflict", err)
	}
}

func TestMemoryRepositoryCreateFolderHierarchyIsAtomic(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	now := time.Now().UTC()
	existing := knowledge.Folder{ID: "existing", KnowledgeBaseID: "base", Path: "duplicate", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := repository.CreateFolderHierarchy(t.Context(), []knowledge.Folder{existing}); err != nil {
		t.Fatal(err)
	}
	err := repository.CreateFolderHierarchy(t.Context(), []knowledge.Folder{
		{ID: "new-parent", KnowledgeBaseID: "base", Path: "new", Revision: 1, CreatedAt: now, UpdatedAt: now},
		{ID: "duplicate-final", KnowledgeBaseID: "base", Path: "duplicate", Revision: 1, CreatedAt: now, UpdatedAt: now},
	})
	if !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("hierarchy conflict err=%v, want ErrConflict", err)
	}
	folders, err := repository.ListFolders(t.Context(), "base")
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 1 || folders[0].Path != "duplicate" {
		t.Fatalf("failed hierarchy left partial folders: %#v", folders)
	}
}

func TestDocumentWorkspaceLifecycleIsDocumentScopedAndRechecksGrants(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	folder, err := service.CreateFolder(t.Context(), owner, knowledge.CreateFolderInput{KnowledgeBaseID: base.ID, Path: "architecture"})
	if err != nil {
		t.Fatal(err)
	}
	draftV1, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, ParentPath: "architecture", Title: "Overview", Content: "# v1"})
	if err != nil || draftV1.PublishedRevisionID == "" || draftV1.DraftDirty || draftV1.SourceKind != knowledge.DocumentSourceManual {
		t.Fatalf("save initial draft=%#v err=%v", draftV1, err)
	}
	if draftV1.Path != "architecture/"+draftV1.ID+".md" {
		t.Fatalf("generated internal path=%q, want document-id based path", draftV1.Path)
	}
	whitespaceID, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: "   ", ParentPath: "architecture", Title: "Whitespace ID", Content: "# generated"})
	if err != nil || whitespaceID.ID == "" || whitespaceID.Path != "architecture/"+whitespaceID.ID+".md" {
		t.Fatalf("whitespace document id should create with a generated identity: draft=%#v err=%v", whitespaceID, err)
	}
	publishedV1, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draftV1.ID, ExpectedDraftRevision: draftV1.DraftRevision})
	if err != nil || publishedV1.Status != "ready" {
		t.Fatalf("publish v1=%#v err=%v", publishedV1, err)
	}
	verified, err := service.GetWorkspaceDocument(t.Context(), owner, base.ID, draftV1.ID)
	if err != nil || verified.Indexing == nil || verified.Indexing.Status != "ready" || verified.Indexing.CheckedAt == nil || !verified.Indexing.CurrentRevision {
		t.Fatalf("published revision lacks authoritative indexing evidence: detail=%#v err=%v", verified, err)
	}
	backend.omitCheckedAt = true
	legacyUnverified, err := service.GetWorkspaceDocument(t.Context(), owner, base.ID, draftV1.ID)
	if err != nil || legacyUnverified.IndexStatus != "unknown" || legacyUnverified.Indexing == nil || legacyUnverified.Indexing.Status != "unknown" {
		t.Fatalf("legacy ready without checked_at was trusted: detail=%#v err=%v", legacyUnverified, err)
	}
	backend.omitCheckedAt = false
	backend.statusError = knowledge.ErrBackendUnavailable
	unverified, err := service.GetWorkspaceDocument(t.Context(), owner, base.ID, draftV1.ID)
	if err != nil || unverified.IndexStatus != "unknown" || unverified.Indexing == nil || unverified.Indexing.Status != "unknown" || unverified.Indexing.CheckedAt != nil {
		t.Fatalf("status read failure reused stale ready state: detail=%#v err=%v", unverified, err)
	}
	backend.statusError = nil
	draftV2, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: draftV1.ID, Title: "Renamed Overview", Content: "# v2", ExpectedDraftRevision: draftV1.DraftRevision})
	if err != nil || draftV2.DraftDirty || draftV2.PublishedRevisionID == publishedV1.ID || draftV2.ID != draftV1.ID || draftV2.Path != draftV1.Path || draftV2.Title != "Renamed Overview" {
		t.Fatalf("save v2 draft=%#v err=%v", draftV2, err)
	}
	if _, err = service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: draftV1.ID, Path: "architecture/renamed.md", Title: "Renamed Overview", Content: "# v2", ExpectedDraftRevision: draftV2.DraftRevision}); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("path mutation through SaveDraft err=%v, want ErrInvalid", err)
	}
	publishedV2, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draftV1.ID, ExpectedDraftRevision: draftV2.DraftRevision, ExpectedPublishedRevisionID: publishedV1.ID})
	if err != nil || publishedV2.Status != "ready" || publishedV2.ID == publishedV1.ID {
		t.Fatalf("publish v2=%#v err=%v", publishedV2, err)
	}
	history, err := service.ListDocumentHistory(t.Context(), owner, base.ID, draftV1.ID)
	if err != nil || len(history) != 2 || history[0].ID != publishedV2.ID || history[1].ID != publishedV1.ID {
		t.Fatalf("history=%#v err=%v", history, err)
	}
	restored, err := service.RestoreDocumentRevision(t.Context(), owner, knowledge.RestoreDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draftV1.ID, RevisionID: publishedV1.ID, ExpectedDraftRevision: draftV2.DraftRevision})
	if err != nil || restored.Content != "# v1" || restored.PublishedRevisionID == publishedV2.ID || restored.DraftDirty {
		t.Fatalf("restore=%#v err=%v", restored, err)
	}

	grant, err := service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"})
	if err != nil {
		t.Fatal(err)
	}
	readonly, err := service.GetWorkspaceDocument(t.Context(), viewer, base.ID, draftV1.ID)
	if err != nil || readonly.CanManage || readonly.Content != "# v1" {
		t.Fatalf("shared document=%#v err=%v", readonly, err)
	}
	if _, err = service.SaveDocumentDraft(t.Context(), viewer, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: draftV1.ID, Path: "architecture/overview.md", Title: "Forbidden", Content: "no", ExpectedDraftRevision: restored.DraftRevision}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("viewer draft save=%v, want ErrForbidden", err)
	}
	if err = service.RevokeGrant(t.Context(), owner, base.ID, grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.GetWorkspaceDocument(t.Context(), viewer, base.ID, draftV1.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("revoked viewer retained read access: %v", err)
	}

	if _, err = service.MoveFolder(t.Context(), owner, knowledge.MoveFolderInput{KnowledgeBaseID: base.ID, FolderID: folder.ID, Path: "docs", ExpectedRevision: 0}); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("folder CAS conflict=%v, want ErrRevisionConflict", err)
	}
	moved, err := service.MoveFolder(t.Context(), owner, knowledge.MoveFolderInput{KnowledgeBaseID: base.ID, FolderID: folder.ID, Path: "docs", ExpectedRevision: folder.Revision})
	if err != nil || moved.Path != "docs" || moved.Revision != folder.Revision+1 {
		t.Fatalf("move folder=%#v err=%v", moved, err)
	}
	if err = service.ArchiveFolder(t.Context(), owner, knowledge.ArchiveFolderInput{KnowledgeBaseID: base.ID, FolderID: folder.ID, ExpectedRevision: moved.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.GetWorkspaceDocument(t.Context(), owner, base.ID, draftV1.ID); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("folder archive retained document=%v", err)
	}
}

func TestDocumentPathsAreIsolatedPerKnowledgeBase(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	ownerA := knowledge.Principal{SubjectID: "owner-a", WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}}
	ownerB := knowledge.Principal{SubjectID: "owner-b", WorkspaceIDs: []string{"workspace-b"}, WorkspaceAdminIDs: []string{"workspace-b"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "default", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	baseA, err := service.CreateKnowledgeBase(t.Context(), ownerA, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "A"})
	if err != nil {
		t.Fatal(err)
	}
	baseB, err := service.CreateKnowledgeBase(t.Context(), ownerB, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-b", Name: "B"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.SaveDocumentDraft(t.Context(), ownerA, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: baseA.ID, Path: "overview.md", Title: "Overview", Content: "# A"})
	if err != nil {
		t.Fatal(err)
	}
	// 已知路径冲突不得产生新的源对象或历史版本。
	beforeSources, publishedID := len(backend.sources), backend.publishedVersionID
	_, err = service.SaveDocument(t.Context(), ownerA, knowledge.SaveDocumentInput{KnowledgeBaseID: baseA.ID, Path: "overview.md", Title: "Duplicate", Content: "duplicate"})
	if !errors.Is(err, knowledge.ErrConflict) || len(backend.sources) != beforeSources || backend.publishedVersionID != publishedID {
		t.Fatalf("duplicate err=%v sources=%d published=%s", err, len(backend.sources), backend.publishedVersionID)
	}
	history, err := repository.ListDocumentRevisions(t.Context(), first.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("duplicate history=%+v err=%v", history, err)
	}
	second, err := service.SaveDocumentDraft(t.Context(), ownerB, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: baseB.ID, Path: "overview.md", Title: "Overview", Content: "# B"})
	if err != nil || first.ID == second.ID {
		t.Fatalf("same paths must have isolated document identities: first=%#v second=%#v err=%v", first, second, err)
	}
	if _, err = service.GetWorkspaceDocument(t.Context(), ownerA, baseA.ID, second.ID); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("cross-base document id read=%v, want ErrNotFound", err)
	}
}

func TestExternalWorkspaceDocumentRejectsLocalWrites(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: newDocumentWorkspaceTestBackend(), Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SubjectID: "system", SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "default", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "External"})
	if err != nil {
		t.Fatal(err)
	}
	document := knowledge.Document{ID: "external-doc", KnowledgeBaseID: base.ID, Path: "external.md", Title: "External", Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceLark, DraftRevision: 1}
	if err = repository.CreateDocument(t.Context(), document); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: document.ID, Title: "Edited", Content: "local", ExpectedDraftRevision: 1}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("external draft edit err=%v, want forbidden", err)
	}
	if _, err = service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: document.ID, ExpectedDraftRevision: 1}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("external publish err=%v, want forbidden", err)
	}
	if _, err = service.RestoreDocumentRevision(t.Context(), owner, knowledge.RestoreDocumentInput{KnowledgeBaseID: base.ID, DocumentID: document.ID, RevisionID: "old", ExpectedDraftRevision: 1}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("external restore err=%v, want forbidden", err)
	}
}

func TestFailedPublishEvidenceSurvivesPendingPointerCleanup(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Title: "Versioned", Content: "# v1"})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	backend.observedStatuses = map[string]string{published.ID: "ready"}
	grant, err := service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"})
	if err != nil || grant.ID == "" {
		t.Fatalf("grant=%#v err=%v", grant, err)
	}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	backend.publishedStatus = "failed"
	draftV2, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, Title: "Versioned", Content: "# v2", ExpectedDraftRevision: draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draftV2.DraftRevision, ExpectedPublishedRevisionID: published.ID})
	if err != nil || failed.Status != "failed" {
		t.Fatalf("failed publish=%#v err=%v", failed, err)
	}
	backend.observedStatuses[failed.ID] = "failed"
	detail, err := service.GetWorkspaceDocument(t.Context(), owner, base.ID, draft.ID)
	if err != nil || detail.PublishedRevisionID != published.ID || detail.Indexing == nil || detail.Indexing.RevisionID != failed.ID || detail.Indexing.Status != "failed" || detail.Indexing.CurrentRevision || detail.Indexing.CheckedAt == nil || detail.Indexing.FailureReason == "" {
		t.Fatalf("failed evidence lost after pending cleanup: detail=%#v err=%v", detail, err)
	}
	readonly, err := service.GetWorkspaceDocument(t.Context(), viewer, base.ID, draft.ID)
	if err != nil || readonly.Indexing == nil || readonly.Indexing.RevisionID != failed.ID || readonly.Indexing.Status != "failed" || readonly.Content != "# v2" {
		t.Fatalf("viewer observed unpublished failure revision: detail=%#v err=%v", readonly, err)
	}
	ownerList, ownerErr := service.ListWorkspaceDocuments(t.Context(), owner, base.ID)
	viewerList, viewerErr := service.ListWorkspaceDocuments(t.Context(), viewer, base.ID)
	if ownerErr != nil || len(ownerList) != 1 || ownerList[0].Indexing == nil || ownerList[0].Indexing.RevisionID != failed.ID {
		t.Fatalf("owner list lost failed revision: values=%#v err=%v", ownerList, ownerErr)
	}
	if viewerErr != nil || len(viewerList) != 1 || viewerList[0].Indexing == nil || viewerList[0].Indexing.RevisionID != failed.ID {
		t.Fatalf("viewer list exposed unpublished revision: values=%#v err=%v", viewerList, viewerErr)
	}
	viewerPage, viewerTotal, viewerPageErr := service.ListWorkspaceDocumentsPage(t.Context(), viewer, base.ID, 1, 20)
	if viewerPageErr != nil || viewerTotal != 1 || len(viewerPage) != 1 || viewerPage[0].Indexing == nil || viewerPage[0].Indexing.RevisionID != failed.ID {
		t.Fatalf("failed pending revision hid the published page: total=%d values=%#v err=%v", viewerTotal, viewerPage, viewerPageErr)
	}
}

func TestRetryWorkspaceDocumentIndexResumesLatestFailedVersion(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Title: "v1", Content: "# v1"})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	backend.publishedStatus = "failed"
	draft, err = service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, Title: "v2", Content: "# v2", ExpectedDraftRevision: draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision, ExpectedPublishedRevisionID: published.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedRevisionID: published.ID}); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("stale expected err=%v", err)
	}
	reader := knowledge.Principal{SubjectID: "reader", WorkspaceIDs: []string{"workspace-a"}, WorkspaceViewerIDs: []string{"workspace-a"}}
	if _, err = service.RetryWorkspaceDocumentIndex(t.Context(), reader, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedRevisionID: failed.ID}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("reader err=%v", err)
	}
	first, err := service.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedRevisionID: failed.ID})
	if err != nil || first.ID != failed.ID || first.BackendBuildID != "retry-"+failed.ID {
		t.Fatalf("retry=%#v err=%v", first, err)
	}
	second, err := service.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedRevisionID: failed.ID})
	if err != nil || second.BackendBuildID != first.BackendBuildID || backend.retries != 2 {
		t.Fatalf("duplicate retry=%#v calls=%d err=%v", second, backend.retries, err)
	}
	backend.retryErr = errors.New("backend down")
	if _, err = service.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedRevisionID: failed.ID}); err == nil {
		t.Fatal("expected backend error")
	}
	document, err := repository.GetDocument(t.Context(), draft.ID)
	revision, revisionErr := repository.GetDocumentRevision(t.Context(), failed.ID)
	if err != nil || revisionErr != nil || document.PendingPublishedRevisionID != failed.ID || revision.Status != "failed" || revision.Failure != "index_retry_failed" {
		t.Fatalf("retry cleanup document=%#v revision=%#v err=%v/%v", document, revision, err, revisionErr)
	}
}

func TestRetryFirstFailedPublicationWithoutPublishedRevision(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	backend.publishedStatus = "failed"
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Title: "first", Content: "# fixed source"})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision})
	if err != nil || failed.Status != "failed" {
		t.Fatalf("first failed=%#v err=%v", failed, err)
	}
	sourceHash := failed.Source.SHA256
	retried, err := service.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedRevisionID: failed.ID})
	if err != nil {
		t.Fatal(err)
	}
	document, err := repository.GetDocument(t.Context(), draft.ID)
	history, historyErr := repository.ListDocumentRevisions(t.Context(), draft.ID)
	if err != nil || historyErr != nil || document.PublishedRevisionID != "" || document.PendingPublishedRevisionID != failed.ID || len(history) != 1 || retried.ID != failed.ID || retried.Source.SHA256 != sourceHash || history[0].Source.SHA256 != sourceHash {
		t.Fatalf("first retry altered lifecycle doc=%#v retry=%#v history=%#v err=%v/%v", document, retried, history, err, historyErr)
	}
}

func TestTaskRecallUsesPublishedDocumentRevisionAndRechecksGrant(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Path: "restart.md", Title: "Restart", Content: "# restart"})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision})
	if err != nil || published.Status != "ready" {
		t.Fatalf("publish document=%#v err=%v", published, err)
	}
	grant, err := service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"})
	if err != nil {
		t.Fatal(err)
	}
	signer, err := knowledge.NewTaskAccessSigner([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	binding, err := service.BindTaskAccess(t.Context(), signer, viewer, "task-document-recall", "workspace-b", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := knowledge.NewTaskRecallHandler(signer, service)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/internal/knowledge/search", strings.NewReader(`{"query":"restart","limit":5}`))
	request.Header.Set("Authorization", "Bearer "+binding.AccessToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("published document recall status=%d body=%s", response.Code, response.Body.String())
	}
	var recalled knowledge.TaskRecallResult
	if err = json.Unmarshal(response.Body.Bytes(), &recalled); err != nil {
		t.Fatal(err)
	}
	evidence, _ := repository.RecallEvidenceByID(recalled.EvidenceID)
	if len(evidence.Hits) != 1 || evidence.Hits[0].KnowledgeBaseID != base.ID || evidence.Hits[0].IndexVersion != published.ID {
		t.Fatalf("recall evidence must bind document revision: %#v", evidence)
	}
	if err = service.RevokeGrant(t.Context(), owner, base.ID, grant.ID); err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/internal/knowledge/search", strings.NewReader(`{"query":"restart","limit":5}`))
	request.Header.Set("Authorization", "Bearer "+binding.AccessToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("revoked task token retained document recall: status=%d body=%s", response.Code, response.Body.String())
	}
}
