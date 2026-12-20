package knowledge_test

import (
	"context"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"strings"
	"testing"
)

type synchronizedTestBackend struct {
	*failingSaveBackend
	stores, publishes int
	retryStatus       string
	invalidRetry      bool
}

func newSynchronizedTestBackend() *synchronizedTestBackend {
	return &synchronizedTestBackend{failingSaveBackend: &failingSaveBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend()}}
}

func (b *synchronizedTestBackend) StoreDocumentSource(ctx context.Context, target knowledge.BackendTarget, documentID, sourceID, name string, content []byte, contentType string) (knowledge.BackendSource, error) {
	b.stores++
	return b.documentWorkspaceTestBackend.StoreDocumentSource(ctx, target, documentID, sourceID, name, content, contentType)
}

func (b *synchronizedTestBackend) PublishDocumentRevision(ctx context.Context, target knowledge.BackendTarget, namespace, documentID, versionID, previousVersionID, title string, source knowledge.BackendSource) (knowledge.BackendPublishedRevision, error) {
	b.publishes++
	return b.failingSaveBackend.PublishDocumentRevision(ctx, target, namespace, documentID, versionID, previousVersionID, title, source)
}

func (b *synchronizedTestBackend) RetryDocumentRevision(ctx context.Context, target knowledge.BackendTarget, documentID, versionID string) (knowledge.BackendPublishedRevision, error) {
	status, err := b.documentWorkspaceTestBackend.RetryDocumentRevision(ctx, target, documentID, versionID)
	if b.retryStatus != "" {
		status.Status = b.retryStatus
	}
	if b.invalidRetry {
		status.VersionID = "wrong-version"
	}
	return status, err
}

func synchronizedFixture(t *testing.T, repository knowledge.Repository, backend knowledge.Backend) (*knowledge.Service, knowledge.Principal, knowledge.KnowledgeBase) {
	t.Helper()
	svc, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "sync-owner", OrganizationIDs: []string{"sync-org"}, WorkspaceIDs: []string{"sync-workspace"}, WorkspaceAdminIDs: []string{"sync-workspace"}, WorkspaceOrganizations: map[string]string{"sync-workspace": "sync-org"}}
	_, err = svc.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SubjectID: "platform-admin", SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "sync-org", BaseURL: "https://lightrag.invalid", APIKey: "test-runtime"})
	if err != nil {
		t.Fatal(err)
	}
	base := synchronizedBase(t, svc, owner)
	return svc, owner, base
}

func synchronizedBase(t *testing.T, svc *knowledge.Service, owner knowledge.Principal) knowledge.KnowledgeBase {
	t.Helper()
	base, err := svc.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "sync-workspace", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Synchronized knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func synchronizedInput(baseID string) knowledge.SynchronizedDocumentInput {
	return knowledge.SynchronizedDocumentInput{KnowledgeBaseID: baseID, SourceKey: "connection\x00root\x00document", Path: "guides/setup/index.md", Title: "Setup", Content: "# Setup", ContentType: "text/markdown", SourceKind: knowledge.DocumentSourceGitHubWiki}
}

// 共享生命周期同时用于内存与真实 Postgres，覆盖重试、发布历史和目录移动。
func testSynchronizedLifecycle(t *testing.T, repository knowledge.Repository) (*knowledge.Service, knowledge.Principal, knowledge.KnowledgeBase) {
	t.Helper()
	backend := newSynchronizedTestBackend()
	svc, owner, base := synchronizedFixture(t, repository, backend)
	input := synchronizedInput(base.ID)
	first, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || first.IndexStatus != "ready" || first.Revision != 1 || first.SourceKind != knowledge.DocumentSourceGitHubWiki {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	repeated, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || repeated.ID != first.ID || repeated.CurrentRevisionID != first.CurrentRevisionID || backend.stores != 1 || backend.publishes != 1 {
		t.Fatalf("repeat=%+v stores=%d publishes=%d err=%v", repeated, backend.stores, backend.publishes, err)
	}
	assertSynchronizedHistory(t, repository, first.ID, 1)
	input.Path, input.Title, input.ContentType = "renamed/deeper/plain.txt", "Renamed", "text/plain"
	second, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || second.ID != first.ID || second.Revision != 2 || second.Path != input.Path || second.CurrentRevisionID == first.CurrentRevisionID {
		t.Fatalf("moved=%+v err=%v", second, err)
	}
	input.Content = "updated body"
	third, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || third.Revision != 3 || third.PublishedRevisionID != third.CurrentRevisionID {
		t.Fatalf("updated=%+v err=%v", third, err)
	}
	assertSynchronizedHistory(t, repository, first.ID, 3)
	history, _ := repository.ListDocumentRevisions(t.Context(), first.ID)
	old, err := svc.GetDocumentRevision(t.Context(), owner, base.ID, first.ID, history[2].ID)
	if err != nil || old.Content != "# Setup" || old.Path != "guides/setup/index.md" {
		t.Fatalf("immutable history=%+v err=%v", old, err)
	}
	folders, err := repository.ListFolders(t.Context(), base.ID)
	if err != nil || len(folders) != 4 || len(backend.deleted) != 0 {
		t.Fatalf("folders=%+v deleted=%v err=%v", folders, backend.deleted, err)
	}
	otherBase := synchronizedBase(t, svc, owner)
	input.KnowledgeBaseID = otherBase.ID
	other, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || other.ID == first.ID {
		t.Fatalf("cross-base=%+v err=%v", other, err)
	}
	input.KnowledgeBaseID, input.SourceKey, input.Path = base.ID, "different source", "other.md"
	other, err = svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || other.ID == first.ID {
		t.Fatalf("cross-source=%+v err=%v", other, err)
	}
	return svc, owner, base
}

func assertSynchronizedHistory(t *testing.T, repository knowledge.Repository, documentID string, count int) {
	t.Helper()
	values, err := repository.ListDocumentRevisions(t.Context(), documentID)
	if err != nil || len(values) != count {
		t.Fatalf("history=%+v wanted=%d err=%v", values, count, err)
	}
}

func TestSynchronizedDocumentLifecycle(t *testing.T) {
	testSynchronizedLifecycle(t, knowledgetest.NewMemoryRepository())
}

func TestSynchronizedDocumentAllSourcesRemainReadonly(t *testing.T) {
	for _, kind := range []knowledge.DocumentSourceKind{knowledge.DocumentSourceFeishu, knowledge.DocumentSourceLark, knowledge.DocumentSourceGitHubWiki, knowledge.DocumentSourceAPI} {
		t.Run(string(kind), func(t *testing.T) {
			repository := knowledgetest.NewMemoryRepository()
			svc, owner, base := synchronizedFixture(t, repository, newSynchronizedTestBackend())
			input := synchronizedInput(base.ID)
			input.SourceKind = kind
			doc, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
			if err != nil {
				t.Fatal(err)
			}
			_, saveErr := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: doc.ID, Title: "Manual overwrite", Content: "overwrite", ExpectedRevision: doc.Revision})
			_, moveErr := svc.MoveWorkspaceDocument(t.Context(), owner, knowledge.MoveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: doc.ID, Path: "overwrite.md", ExpectedDraftRevision: doc.Revision})
			_, restoreErr := svc.RestoreDocumentRevision(t.Context(), owner, knowledge.RestoreDocumentInput{KnowledgeBaseID: base.ID, DocumentID: doc.ID, RevisionID: doc.CurrentRevisionID, ExpectedDraftRevision: doc.Revision})
			_, publishErr := svc.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: doc.ID, ExpectedDraftRevision: doc.Revision})
			_, retryErr := svc.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: doc.ID, ExpectedRevisionID: doc.CurrentRevisionID})
			for _, forbidden := range []error{saveErr, moveErr, restoreErr, publishErr, retryErr} {
				if !errors.Is(forbidden, knowledge.ErrForbidden) {
					t.Errorf("readonly operation err=%v", forbidden)
				}
			}
			assertSynchronizedHistory(t, repository, doc.ID, 1)
		})
	}
}

func TestSynchronizedDocumentProtectsPathsAndIdentity(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	svc, owner, base := synchronizedFixture(t, repository, newSynchronizedTestBackend())
	manual, err := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, Path: "manual.md", Title: "Manual", Content: "preserve me"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.CreateFolder(t.Context(), owner, knowledge.CreateFolderInput{KnowledgeBaseID: base.ID, Path: "folder"}); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{"manual.md", "manual.md/child.md", "folder"} {
		input := synchronizedInput(base.ID)
		input.Path = candidate
		if _, err = svc.UpsertSynchronizedDocument(t.Context(), owner, input); !errors.Is(err, knowledge.ErrConflict) {
			t.Errorf("path=%q err=%v", candidate, err)
		}
	}
	read, err := svc.GetWorkspaceDocument(t.Context(), owner, base.ID, manual.ID)
	if err != nil || read.Content != "preserve me" || read.SourceKind != knowledge.DocumentSourceManual {
		t.Fatalf("manual=%+v err=%v", read, err)
	}
	input := synchronizedInput(base.ID)
	doc, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil {
		t.Fatal(err)
	}
	input.SourceKind = knowledge.DocumentSourceAPI
	if _, err = svc.UpsertSynchronizedDocument(t.Context(), owner, input); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("source identity changed err=%v", err)
	}
	stored, _ := repository.GetDocument(t.Context(), doc.ID)
	now := knowledge.Now(svc)
	stored.ArchivedAt = &now
	if err = repository.ArchiveDocument(t.Context(), stored, stored.DraftRevision); err != nil {
		t.Fatal(err)
	}
	input.SourceKind = knowledge.DocumentSourceGitHubWiki
	if _, err = svc.UpsertSynchronizedDocument(t.Context(), owner, input); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("archived identity resurrected err=%v", err)
	}
}

func TestSynchronizedDocumentRequiresOwningWorkspaceAdmin(t *testing.T) {
	svc, owner, base := synchronizedFixture(t, knowledgetest.NewMemoryRepository(), newSynchronizedTestBackend())
	member := owner
	member.WorkspaceAdminIDs = nil
	viewer := owner
	viewer.WorkspaceViewerIDs = []string{"sync-workspace"}
	foreign := owner
	foreign.WorkspaceAdminIDs = []string{"foreign-workspace"}
	for _, principal := range []knowledge.Principal{member, viewer, foreign, {SystemAdmin: true}, {PlatformOperator: true, SubjectID: "operator"}} {
		if _, err := svc.UpsertSynchronizedDocument(t.Context(), principal, synchronizedInput(base.ID)); !errors.Is(err, knowledge.ErrForbidden) {
			t.Errorf("principal=%+v err=%v", principal, err)
		}
	}
	if _, err := svc.UpsertSynchronizedDocument(t.Context(), knowledge.Principal{SubjectID: "real-platform-admin", SystemAdmin: true}, synchronizedInput(base.ID)); err != nil {
		t.Fatal(err)
	}
}

func TestSynchronizedDocumentValidatesInput(t *testing.T) {
	svc, owner, base := synchronizedFixture(t, knowledgetest.NewMemoryRepository(), newSynchronizedTestBackend())
	cases := []func(*knowledge.SynchronizedDocumentInput){
		func(v *knowledge.SynchronizedDocumentInput) { v.Path = "../escape" },
		func(v *knowledge.SynchronizedDocumentInput) { v.Path = "/absolute" },
		func(v *knowledge.SynchronizedDocumentInput) { v.Path = "trailing/" },
		func(v *knowledge.SynchronizedDocumentInput) { v.Title = " " },
		func(v *knowledge.SynchronizedDocumentInput) { v.Content = "" },
		func(v *knowledge.SynchronizedDocumentInput) {
			v.Content = strings.Repeat("x", knowledge.MaxKnowledgeTextBytes+1)
		},
		func(v *knowledge.SynchronizedDocumentInput) { v.Content = "\xff" },
		func(v *knowledge.SynchronizedDocumentInput) { v.Content = "nul\x00byte" },
		func(v *knowledge.SynchronizedDocumentInput) { v.ContentType = "text/html" },
		func(v *knowledge.SynchronizedDocumentInput) { v.SourceKey = "" },
		func(v *knowledge.SynchronizedDocumentInput) { v.SourceKey = strings.Repeat("x", (16<<10)+1) },
		func(v *knowledge.SynchronizedDocumentInput) { v.SourceKind = knowledge.DocumentSourceManual },
	}
	for index, mutate := range cases {
		input := synchronizedInput(base.ID)
		mutate(&input)
		if _, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input); !errors.Is(err, knowledge.ErrInvalid) {
			t.Errorf("case=%d err=%v", index, err)
		}
	}
	input := synchronizedInput(base.ID)
	input.KnowledgeBaseID = "missing"
	if _, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("missing base err=%v", err)
	}
}

func TestSynchronizedDocumentPendingAndFailureRecovery(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newSynchronizedTestBackend()
	backend.publishedStatus, backend.observedStatus = "queued", "queued"
	svc, owner, base := synchronizedFixture(t, repository, backend)
	input := synchronizedInput(base.ID)
	first, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || first.IndexStatus != "pending" {
		t.Fatalf("pending=%+v err=%v", first, err)
	}
	repeated, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || repeated.IndexStatus != "pending" || repeated.CurrentRevisionID != first.CurrentRevisionID || backend.publishes != 1 {
		t.Fatalf("repeated=%+v publishes=%d err=%v", repeated, backend.publishes, err)
	}
	input.Content = "cannot overtake pending"
	if _, err = svc.UpsertSynchronizedDocument(t.Context(), owner, input); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("pending update err=%v", err)
	}
	input.Content = "# Setup"
	backend.observedStatus = "ready"
	ready, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || ready.IndexStatus != "ready" || ready.PublishedRevisionID != first.CurrentRevisionID {
		t.Fatalf("settled=%+v err=%v", ready, err)
	}
	assertSynchronizedHistory(t, repository, first.ID, 1)
}

func TestSynchronizedDocumentSubmissionAndPromotionRetry(t *testing.T) {
	for _, promotionFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "submission", true: "promotion"}[promotionFailure], func(t *testing.T) {
			testSynchronizedFailureRecovery(t, knowledgetest.NewMemoryRepository(), promotionFailure)
		})
	}
}

func testSynchronizedFailureRecovery(t *testing.T, backing knowledge.Repository, promotionFailure bool) {
	t.Helper()
	repository := &failingPromotionRepository{Repository: backing, fail: promotionFailure}
	backend := newSynchronizedTestBackend()
	backend.fail = !promotionFailure
	svc, owner, base := synchronizedFixture(t, repository, backend)
	input := synchronizedInput(base.ID)
	first, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || first.IndexStatus == "ready" || first.CurrentRevisionID == "" {
		t.Fatalf("failed receipt=%+v err=%v", first, err)
	}
	backend.fail, repository.fail = false, false
	recovered, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || recovered.ID != first.ID || recovered.CurrentRevisionID != first.CurrentRevisionID || recovered.IndexStatus != "ready" || backend.stores != 1 {
		t.Fatalf("recovered=%+v stores=%d err=%v", recovered, backend.stores, err)
	}
	assertSynchronizedHistory(t, backing, first.ID, 1)
	wantedPublishes := 2
	if promotionFailure {
		wantedPublishes = 1
	}
	if backend.publishes != wantedPublishes {
		t.Fatalf("publishes=%d wanted=%d", backend.publishes, wantedPublishes)
	}
}
