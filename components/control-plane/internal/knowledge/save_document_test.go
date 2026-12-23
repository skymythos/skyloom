package knowledge_test

import (
	"context"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"sync/atomic"
	"testing"
)

// 在途版本必须挡住下一次保存，避免数据面按请求到达顺序错误地回退索引。
func TestSaveDocumentPublishesAndSerializesPending(t *testing.T) {
	repo := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	backend.publishedStatus, backend.observedStatus = "queued", "queued"
	svc, err := knowledge.New(knowledge.Config{Repository: repo, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, err = svc.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := svc.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"}); err != nil {
		t.Fatal(err)
	}
	first, err := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, Title: "one", Content: "body"})
	if err != nil || first.Revision != 1 || first.CurrentRevisionID == "" || first.IndexStatus != "pending" {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	read, err := svc.GetWorkspaceDocument(t.Context(), viewer, base.ID, first.ID)
	if err != nil || read.Content != "body" || read.IndexStatus == "ready" {
		t.Fatalf("read=%+v err=%v", read, err)
	}
	_, err = svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: first.ID, Title: "two", Content: "new", ExpectedRevision: 1})
	if !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("pending save err=%v", err)
	}
	versions, err := repo.ListDocumentRevisions(t.Context(), first.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions=%+v err=%v", versions, err)
	}
	backend.observedStatus = "ready"
	if _, err = svc.GetWorkspaceDocument(t.Context(), owner, base.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	backend.publishedStatus = "ready"
	second, err := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: first.ID, Title: "two", Content: "new", ExpectedRevision: 1})
	if err != nil || second.Revision != 2 || second.CurrentRevisionID == first.CurrentRevisionID {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	_, err = svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: first.ID, Title: "two", Content: "new", ExpectedRevision: 1})
	if !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("stale retry err=%v", err)
	}
	versions, _ = repo.ListDocumentRevisions(t.Context(), first.ID)
	if len(versions) != 2 {
		t.Fatalf("stale retry created version: %+v", versions)
	}
}

type failingSaveBackend struct {
	*documentWorkspaceTestBackend
	fail     bool
	accepted bool
}

func (b *failingSaveBackend) PublishDocumentRevision(ctx context.Context, target knowledge.BackendTarget, namespace, documentID, versionID, previousVersionID, title string, source knowledge.BackendSource) (knowledge.BackendPublishedRevision, error) {
	if b.fail {
		return knowledge.BackendPublishedRevision{}, knowledge.ErrBackendUnavailable
	}
	b.accepted = true
	return b.documentWorkspaceTestBackend.PublishDocumentRevision(ctx, target, namespace, documentID, versionID, previousVersionID, title, source)
}

func (b *failingSaveBackend) GetDocumentRevisionStatus(ctx context.Context, target knowledge.BackendTarget, documentID, versionID string) (knowledge.BackendPublishedRevision, error) {
	if !b.accepted {
		return knowledge.BackendPublishedRevision{}, knowledge.ErrNotFound
	}
	return b.documentWorkspaceTestBackend.GetDocumentRevisionStatus(ctx, target, documentID, versionID)
}

// 远端请求失败可能已经提交，保留相同版本重试，避免不可知请求与后续版本乱序。
func TestSaveDocumentIndexSubmissionFailureRemainsRecoverable(t *testing.T) {
	repo := knowledgetest.NewMemoryRepository()
	backend := &failingSaveBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), fail: true}
	svc, err := knowledge.New(knowledge.Config{Repository: repo, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	if _, err = svc.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := svc.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, Title: "one", Content: "body"})
	if err != nil || saved.ID == "" || saved.CurrentRevisionID == "" || saved.IndexStatus != "failed" || saved.Indexing == nil || saved.Indexing.FailureReason == "" {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	_, err = svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: saved.ID, Title: "two", Content: "new", ExpectedRevision: 1})
	if !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("save after uncertain submission err=%v", err)
	}
	backend.fail = false
	retry, err := svc.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: saved.ID, ExpectedRevisionID: saved.CurrentRevisionID})
	if err != nil || retry.ID != saved.CurrentRevisionID {
		t.Fatalf("retry=%+v err=%v", retry, err)
	}
	versions, err := repo.ListDocumentRevisions(t.Context(), saved.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions=%+v err=%v", versions, err)
	}
}

// 同一 revision 的并发保存只能有一次提交，失败方不产生历史版本。
func TestSaveDocumentVersionConcurrentCAS(t *testing.T) {
	repo := knowledgetest.NewMemoryRepository()
	doc := knowledge.Document{ID: "doc", KnowledgeBaseID: "base", Path: "doc.md", DraftRevision: 1}
	if err := repo.CreateDocument(t.Context(), doc); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, id := range []string{"one", "two"} {
		go func(id string) {
			<-start
			version := knowledge.DocumentRevision{ID: id, DocumentID: doc.ID, RevisionNumber: 1}
			results <- repo.SaveDocumentVersion(t.Context(), doc, &version, 1, false)
		}(id)
	}
	close(start)
	first, second := <-results, <-results
	if (first == nil) == (second == nil) || first != nil && !errors.Is(first, knowledge.ErrRevisionConflict) || second != nil && !errors.Is(second, knowledge.ErrRevisionConflict) {
		t.Fatalf("results=%v, %v", first, second)
	}
	versions, err := repo.ListDocumentRevisions(t.Context(), doc.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions=%+v err=%v", versions, err)
	}
}

// 后到的旧索引观察不能把已经 ready 的版本改回 queued。
func TestSaveDocumentVersionRejectsStaleObservation(t *testing.T) {
	repo := knowledgetest.NewMemoryRepository()
	doc := knowledge.Document{ID: "doc", KnowledgeBaseID: "base", Path: "doc.md"}
	version := knowledge.DocumentRevision{ID: "revision", DocumentID: doc.ID, RevisionNumber: 1, Status: "queued"}
	if err := repo.SaveDocumentVersion(t.Context(), doc, &version, 0, true); err != nil {
		t.Fatal(err)
	}
	ready := version
	ready.Status = "ready"
	if err := repo.PromoteDocumentRevision(t.Context(), ready, ready.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateDocumentRevision(t.Context(), version); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("stale observation err=%v", err)
	}
	stored, err := repo.GetDocumentRevision(t.Context(), version.ID)
	if err != nil || stored.Status != "ready" {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

type failingPromotionRepository struct {
	knowledge.Repository
	fail bool
}

func (r *failingPromotionRepository) PromoteDocumentRevision(ctx context.Context, revision knowledge.DocumentRevision, expected string) error {
	if r.fail {
		return errors.New("metadata promotion unavailable")
	}
	return r.Repository.PromoteDocumentRevision(ctx, revision, expected)
}

// 远端已接受而本地提升失败时保留已保存 ID 和 pending，不能报告 ready。
func TestSaveDocumentPromotionFailureIsRecoverable(t *testing.T) {
	memory := knowledgetest.NewMemoryRepository()
	repo := &failingPromotionRepository{Repository: memory, fail: true}
	backend := newDocumentWorkspaceTestBackend()
	svc, err := knowledge.New(knowledge.Config{Repository: repo, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	if _, err = svc.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := svc.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, Title: "one", Content: "body"})
	if err != nil || saved.ID == "" || saved.CurrentRevisionID == "" || saved.IndexStatus != "unknown" || saved.Indexing == nil || saved.Indexing.FailureReason == "" {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	stored, err := memory.GetDocument(t.Context(), saved.ID)
	if err != nil || stored.PendingPublishedRevisionID != saved.CurrentRevisionID || stored.PublishedRevisionID != "" {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
	repo.fail = false
	retried, err := svc.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: saved.ID, ExpectedRevisionID: saved.CurrentRevisionID})
	if err != nil || retried.ID != saved.CurrentRevisionID {
		t.Fatalf("retry=%+v err=%v", retried, err)
	}
}

// promotionBarrierRepository 在首次提升提交后暂停回执，允许下一次保存穿插。
type promotionBarrierRepository struct {
	knowledge.Repository
	blocked  atomic.Bool
	promoted chan knowledge.DocumentRevision
	resume   chan struct{}
}

func (r *promotionBarrierRepository) PromoteDocumentRevision(ctx context.Context, revision knowledge.DocumentRevision, expected string) error {
	if err := r.Repository.PromoteDocumentRevision(ctx, revision, expected); err != nil {
		return err
	}
	if r.blocked.CompareAndSwap(false, true) {
		r.promoted <- revision
		<-r.resume
	}
	return nil
}

// 第一份保存提升后、返回前发生第二次保存，两个回执各自保持正文与版本对应。
func TestSaveDocumentReceiptUsesItsOwnVersionDuringConcurrentSave(t *testing.T) {
	repo := &promotionBarrierRepository{Repository: knowledgetest.NewMemoryRepository(), promoted: make(chan knowledge.DocumentRevision, 1), resume: make(chan struct{})}
	backend := newDocumentWorkspaceTestBackend()
	svc, err := knowledge.New(knowledge.Config{Repository: repo, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	if _, err = svc.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := svc.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		detail knowledge.DocumentDetail
		err    error
	}
	done := make(chan result, 1)
	go func() {
		detail, saveErr := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, Title: "first", Content: "first body"})
		done <- result{detail, saveErr}
	}()
	firstVersion := <-repo.promoted
	second, secondErr := svc.SaveDocument(t.Context(), owner, knowledge.SaveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: firstVersion.DocumentID, Title: "second", Content: "second body", ExpectedRevision: 1})
	close(repo.resume)
	first := <-done
	if secondErr != nil || second.Revision != 2 || second.Content != "second body" || second.CurrentRevisionID == firstVersion.ID {
		t.Fatalf("second=%+v err=%v", second, secondErr)
	}
	if first.err != nil || first.detail.Revision != 1 || first.detail.CurrentRevisionID != firstVersion.ID || first.detail.Title != "first" || first.detail.Content != "first body" {
		t.Fatalf("first=%+v err=%v", first.detail, first.err)
	}
}
