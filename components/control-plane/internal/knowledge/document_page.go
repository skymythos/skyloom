package knowledge

import (
	"context"
	"sync"
)

const knowledgeObservationConcurrency = 8

// forEachBounded applies fn to every index with a bounded worker pool. It
// stops scheduling new work after the first error or cancellation and returns
// that error once all workers have exited.
func forEachBounded(ctx context.Context, length int, fn func(context.Context, int) error) error {
	if length <= 0 {
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var once sync.Once
	var firstErr error
	fail := func(err error) { once.Do(func() { firstErr = err; cancel() }) }
	jobs := make(chan int)
	var wait sync.WaitGroup
	wait.Add(min(knowledgeObservationConcurrency, length))
	for range min(knowledgeObservationConcurrency, length) {
		go func() {
			defer wait.Done()
			for index := range jobs {
				if err := fn(runCtx, index); err != nil {
					fail(err)
					return
				}
			}
		}()
	}
	scheduleIndexes(runCtx, jobs, length)
	close(jobs)
	wait.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

func scheduleIndexes(ctx context.Context, jobs chan<- int, length int) {
	for index := range length {
		select {
		case jobs <- index:
		case <-ctx.Done():
			return
		}
	}
}

// ListWorkspaceDocumentsPage returns one page of authorized document
// summaries and the exact total for the same live snapshot. Only the returned
// page is reconciled with the data plane; pending revisions are still promoted
// first so a document that becomes ready for the first time is visible on the
// request that observes it.
func (s *Service) ListWorkspaceDocumentsPage(ctx context.Context, principal Principal, knowledgeBaseID string, page, size int) ([]DocumentSummary, int, error) {
	base, canManage, err := s.requireKnowledgeRead(ctx, principal, knowledgeBaseID)
	if err != nil {
		return nil, 0, err
	}
	if page < 1 || size < 1 {
		return nil, 0, ErrInvalid
	}
	visible, err := s.repository.ListWorkspaceDocuments(ctx, base.ID)
	if err != nil {
		return nil, 0, err
	}
	total := len(visible)
	start, end := pageWindow(total, page, size)
	if start >= end {
		return []DocumentSummary{}, total, nil
	}
	values, err := s.summarizePageWindow(ctx, principal, base, visible, canManage, start, end)
	if err != nil {
		return nil, 0, err
	}
	return values, total, nil
}

func (s *Service) summarizePageWindow(ctx context.Context, principal Principal, base KnowledgeBase, visible []Document, canManage bool, start, end int) ([]DocumentSummary, error) {
	selected := visible[start:end]
	observations, err := s.observePendingDocuments(ctx, base, selected)
	if err != nil {
		return nil, err
	}
	return s.summarizeDocuments(ctx, principal, base, selected, canManage, observations)
}

// observePendingDocuments promotes ready pending revisions before summaries
// are built. Refresh failures degrade a document's index evidence to unknown,
// matching the existing list contract, so only context cancellation aborts.
func (s *Service) observePendingDocuments(ctx context.Context, base KnowledgeBase, documents []Document) ([]*documentIndexObservation, error) {
	observations := make([]*documentIndexObservation, len(documents))
	err := forEachBounded(ctx, len(documents), func(ctx context.Context, index int) error {
		if documents[index].PendingPublishedRevisionID == "" {
			return nil
		}
		observations[index], _ = s.refreshPendingDocumentRevisionObserved(ctx, base, &documents[index])
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	return observations, nil
}

func (s *Service) summarizeDocuments(ctx context.Context, principal Principal, base KnowledgeBase, documents []Document, canManage bool, observations []*documentIndexObservation) ([]DocumentSummary, error) {
	values := make([]DocumentSummary, len(documents))
	err := forEachBounded(ctx, len(documents), func(ctx context.Context, index int) error {
		summary, err := s.documentSummaryObserved(ctx, principal, base, documents[index], canManage, observations[index])
		if err != nil {
			return err
		}
		values[index] = summary
		return nil
	})
	if err != nil {
		return nil, err
	}
	return values, nil
}

func pageWindow(total, page, size int) (int, int) {
	if page > total/size+1 {
		return total, total
	}
	start := (page - 1) * size
	if start >= total {
		return total, total
	}
	end := min(start+size, total)
	return start, end
}
