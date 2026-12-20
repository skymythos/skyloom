package knowledge_test

import (
	"context"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"sync"
	"testing"
)

func TestSynchronizedDocumentFailedBuildReusesVersion(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newSynchronizedTestBackend()
	backend.publishedStatus, backend.retryStatus = "failed", "failed"
	svc, owner, base := synchronizedFixture(t, repository, backend)
	input := synchronizedInput(base.ID)
	first, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || first.IndexStatus != "failed" {
		t.Fatalf("failed=%+v err=%v", first, err)
	}
	for _, want := range []string{"failed", "processing"} {
		if want == "processing" {
			backend.retryStatus = "indexing"
		}
		retry, retryErr := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
		if retryErr != nil || retry.IndexStatus != want || retry.CurrentRevisionID != first.CurrentRevisionID {
			t.Fatalf("retry=%+v wanted=%s err=%v", retry, want, retryErr)
		}
	}
	assertSynchronizedHistory(t, repository, first.ID, 1)
	if backend.stores != 1 || backend.publishes != 1 || backend.retries != 2 {
		t.Fatalf("stores=%d publishes=%d retries=%d", backend.stores, backend.publishes, backend.retries)
	}
}

func TestSynchronizedDocumentRecoveryRejectsUnknownEvidence(t *testing.T) {
	for _, mode := range []string{"submission", "observation", "invalid-retry", "retry-unavailable"} {
		t.Run(mode, func(t *testing.T) {
			repository := &failingPromotionRepository{Repository: knowledgetest.NewMemoryRepository(), fail: mode == "observation"}
			backend := newSynchronizedTestBackend()
			backend.fail = mode == "submission"
			if mode == "invalid-retry" || mode == "retry-unavailable" {
				backend.publishedStatus = "failed"
			}
			svc, owner, base := synchronizedFixture(t, repository, backend)
			input := synchronizedInput(base.ID)
			first, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
			if err != nil || first.IndexStatus == "ready" {
				t.Fatalf("first=%+v err=%v", first, err)
			}
			backend.omitCheckedAt = mode == "observation"
			backend.invalidRetry = mode == "invalid-retry"
			if mode == "retry-unavailable" {
				backend.retryErr = knowledge.ErrBackendUnavailable
			}
			retry, retryErr := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
			if retryErr == nil && retry.IndexStatus != "unknown" {
				t.Fatalf("unknown evidence reported success: %+v err=%v", retry, retryErr)
			}
			assertSynchronizedHistory(t, repository, first.ID, 1)
			if backend.stores != 1 {
				t.Fatalf("recovery wrote another source: %d", backend.stores)
			}
		})
	}
}

func TestSynchronizedDocumentRejectsInactiveAndPersonalBases(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	svc, owner, base := synchronizedFixture(t, repository, newSynchronizedTestBackend())
	base.Status = knowledge.KnowledgeBaseArchived
	if err := repository.UpdateKnowledgeBase(t.Context(), base, base.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertSynchronizedDocument(t.Context(), owner, synchronizedInput(base.ID)); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("inactive base err=%v", err)
	}
	// 现有服务只创建工作区/公开库；直接保留一个历史 personal 元数据来验证同步入口拒绝它。
	personal := base
	personal.ID, personal.Scope, personal.Status = "legacy-personal", knowledge.KnowledgeScopeSelf, knowledge.KnowledgeBaseActive
	if err := repository.CreateKnowledgeBase(t.Context(), personal); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertSynchronizedDocument(t.Context(), owner, synchronizedInput(personal.ID)); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("personal base err=%v", err)
	}
}

type synchronizedCreateBarrier struct {
	knowledge.Repository
	entered chan struct{}
	release chan struct{}
}

func (r *synchronizedCreateBarrier) GetDocument(ctx context.Context, id string) (knowledge.Document, error) {
	value, err := r.Repository.GetDocument(ctx, id)
	if errors.Is(err, knowledge.ErrNotFound) {
		r.entered <- struct{}{}
		select {
		case <-r.release:
		case <-ctx.Done():
			return knowledge.Document{}, ctx.Err()
		}
	}
	return value, err
}

type synchronizedConcurrentBackend struct {
	*synchronizedTestBackend
	mu sync.Mutex
}

func (b *synchronizedConcurrentBackend) StoreDocumentSource(ctx context.Context, target knowledge.BackendTarget, documentID, sourceID, name string, content []byte, contentType string) (knowledge.BackendSource, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.synchronizedTestBackend.StoreDocumentSource(ctx, target, documentID, sourceID, name, content, contentType)
}

func (b *synchronizedConcurrentBackend) PublishDocumentRevision(ctx context.Context, target knowledge.BackendTarget, namespace, documentID, versionID, previousVersionID, title string, source knowledge.BackendSource) (knowledge.BackendPublishedRevision, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.synchronizedTestBackend.PublishDocumentRevision(ctx, target, namespace, documentID, versionID, previousVersionID, title, source)
}

func TestSynchronizedDocumentConcurrentCreateRemainsRecoverable(t *testing.T) {
	repository := &synchronizedCreateBarrier{Repository: knowledgetest.NewMemoryRepository(), entered: make(chan struct{}, 2), release: make(chan struct{})}
	backend := &synchronizedConcurrentBackend{synchronizedTestBackend: newSynchronizedTestBackend()}
	svc, owner, base := synchronizedFixture(t, repository, backend)
	input := synchronizedInput(base.ID)
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
			results <- err
		}()
	}
	for range 2 {
		<-repository.entered
	}
	close(repository.release)
	succeeded, conflicted := 0, 0
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, knowledge.ErrRevisionConflict):
			conflicted++
		default:
			t.Fatal(err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("success=%d conflict=%d", succeeded, conflicted)
	}
	retry, err := svc.UpsertSynchronizedDocument(t.Context(), owner, input)
	if err != nil || retry.IndexStatus != "ready" {
		t.Fatalf("retry=%+v err=%v", retry, err)
	}
	assertSynchronizedHistory(t, repository, retry.ID, 1)
	documents, err := repository.ListWorkspaceDocuments(t.Context(), base.ID)
	if err != nil || len(documents) != 1 {
		t.Fatalf("documents=%+v err=%v", documents, err)
	}
}
