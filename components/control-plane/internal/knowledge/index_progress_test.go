package knowledge_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"github.com/google/uuid"
)

type progressTestBackend struct {
	*documentWorkspaceTestBackend
	mu           sync.Mutex
	observations map[string]int
	checkedAt    map[string]time.Time
	reads        int
	wrongVersion bool
}

func (b *progressTestBackend) GetDocumentRevisionStatus(ctx context.Context, target knowledge.BackendTarget, documentID, versionID string) (knowledge.BackendPublishedRevision, error) {
	b.mu.Lock()
	b.observations[versionID]++
	b.mu.Unlock()
	status, err := b.documentWorkspaceTestBackend.GetDocumentRevisionStatus(ctx, target, documentID, versionID)
	if checked, ok := b.checkedAt[versionID]; ok {
		status.CheckedAt = &checked
	}
	if b.wrongVersion {
		status.VersionID = "another-version"
	}
	return status, err
}

func (b *progressTestBackend) countObservations(versionID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.observations[versionID]
}

func (b *progressTestBackend) totalObservations() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	total := 0
	for _, count := range b.observations {
		total += count
	}
	return total
}

func (b *progressTestBackend) ReadDocumentSource(ctx context.Context, target knowledge.BackendTarget, source knowledge.BackendSource) ([]byte, error) {
	b.reads++
	return b.documentWorkspaceTestBackend.ReadDocumentSource(ctx, target, source)
}

type progressFixture struct {
	service *knowledge.Service
	backend *progressTestBackend
	owner   knowledge.Principal
	reader  knowledge.Principal
	base    knowledge.KnowledgeBase
}

func newProgressFixture(t *testing.T, scope knowledge.KnowledgeScope) progressFixture {
	t.Helper()
	backend := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	backend.observedStatuses = map[string]string{}
	backend.publishedStatus = "indexing"
	service, err := knowledge.New(knowledge.Config{Repository: knowledgetest.NewMemoryRepository(), Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org"}, WorkspaceIDs: []string{"team"}, WorkspaceAdminIDs: []string{"team"}, WorkspaceOrganizations: map[string]string{"team": "org", "other": "org"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	var base knowledge.KnowledgeBase
	if scope == knowledge.KnowledgeScopeSelf {
		// 模拟升级前已有的个人知识库，不能通过新建入口扩大或重建权限。
		id := "a3ed4f96-05ca-43eb-84bf-2b8246fa2421"
		namespace := knowledge.KnowledgeNamespace(id)
		target := knowledge.BackendTarget{OrganizationID: "org", Namespace: namespace, KnowledgeBaseID: knowledge.CanonicalKnowledgeBaseID(id), Scope: scope, OwnerID: owner.SubjectID, WorkspaceID: "team"}
		draft, err := backend.CreateDraft(t.Context(), target, knowledge.CreateDraftRequest{Namespace: namespace, Scope: scope, OwnerID: owner.SubjectID, WorkspaceID: "team", Name: "Progress"})
		if err != nil {
			t.Fatal(err)
		}
		base = knowledge.KnowledgeBase{ID: id, OrganizationID: "org", OwnerWorkspaceID: "team", OwnerSubjectID: owner.SubjectID, Scope: scope, Name: "Progress", DraftBackendKBID: draft.ID, Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: owner.SubjectID}
		if err := knowledge.GetRepository(service).CreateKnowledgeBase(t.Context(), base); err != nil {
			t.Fatal(err)
		}
	} else {
		base, err = service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "team", Scope: scope, Name: "Progress"})
		if err != nil {
			t.Fatal(err)
		}
	}
	return progressFixture{service: service, backend: backend, owner: owner, reader: knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org"}, WorkspaceIDs: []string{"team"}, WorkspaceViewerIDs: []string{"team"}}, base: base}
}

func (f progressFixture) add(t *testing.T, state string) (knowledge.DocumentDetail, knowledge.DocumentRevision) {
	t.Helper()
	if state == "unpublished" {
		now := time.Now().UTC()
		id := uuid.NewString()
		source, err := f.backend.StoreDocumentSource(t.Context(), knowledge.BackendTarget{OrganizationID: "org"}, id, uuid.NewString(), id+".md", []byte("# body unpublished"), "text/markdown")
		if err != nil {
			t.Fatal(err)
		}
		document := knowledge.Document{ID: id, KnowledgeBaseID: f.base.ID, Path: id + ".md", Title: "Secret unpublished", Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceManual, ContentType: "text/markdown", DraftSource: source, DraftRevision: 1, CreatedBy: f.owner.SubjectID, CreatedAt: now, UpdatedBy: f.owner.SubjectID, UpdatedAt: now}
		if err = knowledge.GetRepository(f.service).CreateDocument(t.Context(), document); err != nil {
			t.Fatal(err)
		}
		f.backend.observations = map[string]int{}
		return knowledge.DocumentDetail{DocumentSummary: knowledge.DocumentSummary{ID: id, DraftRevision: 1}}, knowledge.DocumentRevision{}
	}
	f.backend.observedStatus = "indexing"
	document, err := f.service.SaveDocumentDraft(t.Context(), f.owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: f.base.ID, Title: "Secret " + state, Content: "# body " + state})
	if err != nil {
		t.Fatal(err)
	}
	revision, err := knowledge.GetRepository(f.service).GetDocumentRevision(t.Context(), document.CurrentRevisionID)
	if err != nil {
		t.Fatal(err)
	}
	f.backend.observedStatuses[revision.ID] = state
	f.backend.observations = map[string]int{}
	return document, revision
}

func TestIndexProgressOwnerWorkspaceSeesCountsWithoutDraftAccess(t *testing.T) {
	f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
	ready, revision := f.add(t, "ready")
	f.add(t, "queued")
	f.add(t, "indexing")
	f.add(t, "failed")
	draft, _ := f.add(t, "unpublished")
	oldest := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	f.backend.checkedAt[revision.ID] = oldest
	detail, err := f.service.GetDetail(t.Context(), f.reader, f.base.ID)
	if err != nil || detail.CanManage || detail.IndexProgress == nil {
		t.Fatalf("readonly reader detail=%#v err=%v", detail, err)
	}
	progress := detail.IndexProgress
	if progress.Total != 5 || progress.Ready != 1 || progress.Pending != 1 || progress.Processing != 1 || progress.Failed != 1 || progress.Unpublished != 1 || progress.Unknown != 0 || progress.CheckedAt == nil || !progress.CheckedAt.Equal(oldest) {
		t.Fatalf("progress=%#v", progress)
	}
	if f.backend.reads != 0 {
		t.Fatalf("detail read %d source bodies", f.backend.reads)
	}
	for version, count := range f.backend.observations {
		if count != 1 {
			t.Fatalf("version %s observed %d times", version, count)
		}
	}
	assertProgressReaderAccess(t, f, ready.ID, draft.ID)
}

func assertProgressReaderAccess(t *testing.T, f progressFixture, readyID, draftID string) {
	t.Helper()
	listed, err := f.service.ListWorkspaceDocuments(t.Context(), f.reader, f.base.ID)
	if err != nil || len(listed) != 5 {
		t.Fatalf("readonly list=%#v err=%v", listed, err)
	}
	if legacy, readErr := f.service.GetWorkspaceDocument(t.Context(), f.reader, f.base.ID, draftID); readErr != nil || legacy.Content != "# body unpublished" {
		t.Fatalf("legacy body=%+v err=%v", legacy, readErr)
	}
	if _, err = f.service.SaveDocumentDraft(t.Context(), f.reader, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: f.base.ID, Title: "not allowed", Content: "secret"}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("readonly reader gained write access: %v", err)
	}
	read, err := f.service.GetWorkspaceDocument(t.Context(), f.reader, f.base.ID, readyID)
	if err != nil || read.Content != "# body ready" {
		t.Fatalf("ready body=%#v err=%v", read, err)
	}
}

func TestIndexProgressGetDetailReconcilesReadyBeforeReaderList(t *testing.T) {
	f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
	document, revision := f.add(t, "queued")
	detail, err := f.service.GetDetail(t.Context(), f.reader, f.base.ID)
	if err != nil || detail.IndexProgress.Pending != 1 {
		t.Fatalf("pending detail=%#v err=%v", detail, err)
	}
	f.backend.observedStatuses[revision.ID] = "ready"
	f.backend.observations = map[string]int{}
	detail, err = f.service.GetDetail(t.Context(), f.reader, f.base.ID)
	if err != nil || detail.IndexProgress.Ready != 1 || f.backend.observations[revision.ID] != 1 {
		t.Fatalf("ready detail=%#v observations=%v err=%v", detail, f.backend.observations, err)
	}
	stored, err := knowledge.GetRepository(f.service).GetDocument(t.Context(), document.ID)
	if err != nil || stored.PublishedRevisionID != revision.ID || stored.PendingPublishedRevisionID != "" {
		t.Fatalf("not promoted=%#v err=%v", stored, err)
	}
	listed, err := f.service.ListWorkspaceDocuments(t.Context(), f.reader, f.base.ID)
	if err != nil || len(listed) != 1 || listed[0].ID != document.ID {
		t.Fatalf("reader list=%#v err=%v", listed, err)
	}
	hits, err := f.service.SearchInBase(t.Context(), f.reader, f.base.ID, "body", 10)
	if err != nil || len(hits) != 1 || hits[0].DocumentID != document.ID {
		t.Fatalf("promoted revision not searchable: %#v err=%v", hits, err)
	}
}

func TestIndexProgressReadonlyListReconcilesFirstReadyVersion(t *testing.T) {
	f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
	document, revision := f.add(t, "ready")
	listed, err := f.service.ListWorkspaceDocuments(t.Context(), f.reader, f.base.ID)
	if err != nil || len(listed) != 1 || listed[0].ID != document.ID || listed[0].PublishedRevisionID != revision.ID || f.backend.observations[revision.ID] != 1 {
		t.Fatalf("reader list=%#v observations=%v err=%v", listed, f.backend.observations, err)
	}
}

func TestIndexProgressIsHiddenFromExternalReaders(t *testing.T) {
	for _, scope := range []knowledge.KnowledgeScope{knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeScopePublic, knowledge.KnowledgeScopeSelf} {
		t.Run(string(scope), func(t *testing.T) {
			f := newProgressFixture(t, scope)
			f.add(t, "unpublished")
			external := knowledge.Principal{SubjectID: "external", OrganizationIDs: []string{"org"}, WorkspaceIDs: []string{"other"}}
			if _, err := f.service.SaveGrant(t.Context(), f.owner, knowledge.SaveGrantRequest{KnowledgeBaseID: f.base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "other"}); err != nil {
				t.Fatal(err)
			}
			assertProgressHidden(t, f, external)
			if scope == knowledge.KnowledgeScopeSelf {
				assertProgressHidden(t, f, f.reader)
			}
		})
	}
}

func assertProgressHidden(t *testing.T, f progressFixture, reader knowledge.Principal) {
	t.Helper()
	if f.base.Scope == knowledge.KnowledgeScopeSelf && reader.SubjectID == f.reader.SubjectID {
		reader.WorkspaceIDs = append(reader.WorkspaceIDs, "other")
	}
	detail, err := f.service.GetDetail(t.Context(), reader, f.base.ID)
	if err != nil || detail.IndexProgress != nil || detail.CanManage || len(detail.Documents) != 0 || len(f.backend.observations) != 0 || f.backend.reads != 0 {
		t.Fatalf("external detail leaked drafts=%#v observations=%v err=%v", detail, f.backend.observations, err)
	}
	listed, err := f.service.ListWorkspaceDocuments(t.Context(), reader, f.base.ID)
	if err != nil || len(listed) != 1 {
		t.Fatalf("external list=%#v err=%v", listed, err)
	}
}

func TestIndexProgressUnverifiedStatesAreUnknown(t *testing.T) {
	for _, failure := range []string{"unavailable", "missing runtime", "missing timestamp", "wrong version", "unrecognized status"} {
		t.Run(failure, func(t *testing.T) {
			f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
			f.add(t, "ready")
			switch failure {
			case "unavailable":
				f.backend.statusError = errors.New("upstream unavailable")
			case "missing runtime":
				knowledge.SetRepository(f.service, progressRuntimeUnavailableRepository{Repository: knowledge.GetRepository(f.service)})
			case "missing timestamp":
				f.backend.omitCheckedAt = true
			case "wrong version":
				f.backend.wrongVersion = true
			case "unrecognized status":
				for version := range f.backend.observedStatuses {
					f.backend.observedStatuses[version] = "future-state"
				}
			}
			detail, err := f.service.GetDetail(t.Context(), f.reader, f.base.ID)
			if err != nil || detail.IndexProgress.Unknown != 1 || detail.IndexProgress.Ready != 0 || detail.IndexProgress.CheckedAt != nil {
				t.Fatalf("unverified detail=%#v err=%v", detail, err)
			}
		})
	}
}

func TestIndexProgressUnauthorizedNeverObservesUpstream(t *testing.T) {
	f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
	f.add(t, "ready")
	for _, principal := range []knowledge.Principal{{}, {SubjectID: "outsider", OrganizationIDs: []string{"different"}, WorkspaceIDs: []string{"other"}}} {
		if _, err := f.service.GetDetail(t.Context(), principal, f.base.ID); !errors.Is(err, knowledge.ErrForbidden) {
			t.Fatalf("unauthorized detail err=%v", err)
		}
	}
	if len(f.backend.observations) != 0 || f.backend.reads != 0 {
		t.Fatalf("unauthorized triggered upstream reads: %#v", f.backend)
	}
}

func TestIndexProgressManagersAndOwnerWorkspaceViewersReceiveCounts(t *testing.T) {
	for _, scope := range []knowledge.KnowledgeScope{knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeScopeSelf} {
		t.Run(string(scope), func(t *testing.T) {
			f := newProgressFixture(t, scope)
			f.add(t, "unpublished")
			for _, principal := range []knowledge.Principal{f.owner, {SubjectID: "platform", SystemAdmin: true}} {
				detail, err := f.service.GetDetail(t.Context(), principal, f.base.ID)
				if err != nil || !detail.CanManage || detail.IndexProgress == nil || detail.IndexProgress.Unpublished != 1 {
					t.Fatalf("manager detail=%#v err=%v", detail, err)
				}
			}
			if scope != knowledge.KnowledgeScopeWorkspace {
				return
			}
			viewer := f.reader
			viewer.SubjectID = "viewer"
			detail, err := f.service.GetDetail(t.Context(), viewer, f.base.ID)
			if err != nil || detail.CanManage || detail.IndexProgress == nil || detail.IndexProgress.Unpublished != 1 {
				t.Fatalf("workspace viewer detail=%#v err=%v", detail, err)
			}
		})
	}
}

func TestIndexProgressEmptyAndAttachmentDoNotInventCheckedAt(t *testing.T) {
	f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
	detail, err := f.service.GetDetail(t.Context(), f.reader, f.base.ID)
	if err != nil || detail.IndexProgress == nil || *detail.IndexProgress != (knowledge.IndexProgress{}) {
		t.Fatalf("empty detail=%#v err=%v", detail, err)
	}
	asset, err := f.service.UploadDocument(t.Context(), f.owner, knowledge.UploadDocumentInput{KnowledgeBaseID: f.base.ID, FileName: "diagram.svg", ContentType: "image/svg+xml", Content: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.service.PublishWorkspaceDocument(t.Context(), f.owner, knowledge.PublishDocumentInput{KnowledgeBaseID: f.base.ID, DocumentID: asset.ID, ExpectedDraftRevision: 1}); err != nil {
		t.Fatal(err)
	}
	detail, err = f.service.GetDetail(t.Context(), f.reader, f.base.ID)
	if err != nil || detail.IndexProgress.Total != 1 || detail.IndexProgress.Ready != 1 || detail.IndexProgress.CheckedAt != nil || len(f.backend.observations) != 0 {
		t.Fatalf("attachment detail=%#v observations=%v err=%v", detail, f.backend.observations, err)
	}
}

// Runtime lookup failure must degrade status evidence without reading a source.
type progressRuntimeUnavailableRepository struct{ knowledge.Repository }

func (progressRuntimeUnavailableRepository) GetOrganizationRuntime(context.Context, string) (knowledge.OrganizationRuntimeBinding, knowledge.RuntimeCredential, error) {
	return knowledge.OrganizationRuntimeBinding{}, knowledge.RuntimeCredential{}, knowledge.ErrRuntimeNotConfigured
}

// 恢复共享编辑工作树后，Member 仍保留原维护权；只读隔离由 Viewer 覆盖。
func TestIndexProgressWorkspaceMemberKeepsSharedEditingPermission(t *testing.T) {
	f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
	document, _ := f.add(t, "unpublished")
	member := f.reader
	member.SubjectID = "member"
	member.WorkspaceViewerIDs = nil
	detail, err := f.service.GetDetail(t.Context(), member, f.base.ID)
	if err != nil || !detail.CanManage || detail.CanDelete || detail.IndexProgress == nil || detail.IndexProgress.Unpublished != 1 {
		t.Fatalf("shared member detail=%#v err=%v", detail, err)
	}
	draft, err := f.service.GetWorkspaceDocument(t.Context(), member, f.base.ID, document.ID)
	if err != nil || !draft.CanManage || draft.Content != "# body unpublished" {
		t.Fatalf("shared member lost existing draft access=%#v err=%v", draft, err)
	}
}
