package documentsync

import (
	"context"
	"fmt"
	"time"
)

type syncSession struct {
	coordinator  *Coordinator
	guard        *leaseHeartbeat
	root         SourceRoot
	run          SyncRun
	history      []SyncRun
	memberships  map[string]SourceMembership
	documents    map[string]SourceDocument
	seen         map[string]struct{}
	seenExternal map[string]struct{}
}

func (c *Coordinator) openSession(ctx context.Context, root SourceRoot, guard *leaseHeartbeat) (*syncSession, error) {
	memberships, err := c.repository.ListRootMemberships(ctx, root.ID)
	if err != nil {
		return nil, err
	}
	documents, err := c.repository.ListDocuments(ctx, root.ID)
	if err != nil {
		return nil, err
	}
	history, err := c.repository.ListRuns(ctx, root.ID)
	if err != nil {
		return nil, err
	}
	session := &syncSession{coordinator: c, guard: guard, root: cloneRoot(root), history: history, memberships: map[string]SourceMembership{}, documents: map[string]SourceDocument{}, seen: map[string]struct{}{}, seenExternal: map[string]struct{}{}}
	for _, value := range memberships {
		session.memberships[value.DocumentID] = value
	}
	for _, value := range documents {
		session.documents[value.ID] = value
	}
	if err = session.initializeRun(); err != nil {
		return nil, err
	}
	return session, nil
}

func (s *syncSession) initializeRun() error {
	c := s.coordinator
	s.run = SyncRun{ID: c.newID("document-sync"), RootID: s.root.ID, Status: RunRunning, CursorBefore: s.root.Cursor, CheckpointBefore: s.root.Checkpoint, StartedAt: c.now().UTC(), Items: []SyncItem{}}
	if s.root.Task != nil {
		s.root.Cursor = ""
		s.run.CursorBefore = ""
	} else if s.root.Cursor != "" && s.root.ScanRunID != "" {
		if err := s.resumeRun(); err != nil {
			return err
		}
	}
	s.root.ScanRunID = s.run.ID
	for _, value := range s.memberships {
		if value.LastSeenRunID == s.run.ID {
			s.seen[value.DocumentID] = struct{}{}
		}
	}
	for _, item := range s.run.Items {
		if item.ExternalDocumentID != "" {
			s.seenExternal[item.ExternalDocumentID] = struct{}{}
		}
	}
	return nil
}

func (s *syncSession) resumeRun() error {
	for _, previous := range s.history {
		if previous.ID != s.root.ScanRunID {
			continue
		}
		s.run = cloneRun(previous)
		s.run.Status, s.run.Failure, s.run.FinishedAt = RunRunning, "", time.Time{}
		return nil
	}
	return fmt.Errorf("%w: source cursor has no matching run", ErrInvalid)
}

func (s *syncSession) current(ctx context.Context) error {
	current, err := s.coordinator.currentRoot(ctx, s.root)
	if err != nil {
		return err
	}
	if current.Revision != s.root.Revision {
		return fmt.Errorf("%w: source revision changed", ErrStopped)
	}
	return nil
}

func (s *syncSession) execute(ctx context.Context) error {
	if s.root.Task != nil {
		if err := s.persistStart(ctx); err != nil {
			return err
		}
	}
	for {
		complete, err := s.executePage(ctx)
		if err != nil {
			return err
		}
		if complete {
			return nil
		}
	}
}

func (s *syncSession) executePage(ctx context.Context) (bool, error) {
	if err := s.current(ctx); err != nil {
		return false, err
	}
	if err := s.guard.renew(ctx); err != nil {
		return false, err
	}
	page, err := s.coordinator.provider.ListDocuments(ctx, ListRequest{Root: cloneRoot(s.root), Cursor: s.root.Cursor, Checkpoint: s.root.Checkpoint})
	if err != nil {
		return false, err
	}
	if page.Complete && page.NextCursor != "" || !page.Complete && page.NextCursor == "" {
		return false, fmt.Errorf("%w: invalid provider page boundary", ErrInvalid)
	}
	return page.Complete, s.processPage(ctx, page)
}

func (s *syncSession) persistStart(ctx context.Context) error {
	for _, previous := range s.history {
		if previous.Status != RunRunning {
			continue
		}
		previous.Status, previous.Failure = RunStopped, "previous synchronization lease ended"
		previous.FinishedAt = s.finishedTime(previous)
		if err := s.commit(ctx, previous, nil, nil); err != nil {
			return err
		}
	}
	return s.commit(ctx, s.run, nil, nil)
}

func (s *syncSession) commit(ctx context.Context, run SyncRun, documents []SourceDocument, memberships []SourceMembership) error {
	if err := s.guard.renew(ctx); err != nil {
		return err
	}
	var saved SourceRoot
	write := func(scoped context.Context) error {
		if err := s.current(scoped); err != nil {
			return err
		}
		var err error
		saved, err = s.coordinator.repository.Commit(scoped, CommitRequest{Root: s.root, Documents: documents, Memberships: memberships, Run: run, Expected: s.root.Revision, Lease: s.guard.snapshot()})
		return err
	}
	if repository, ok := s.coordinator.repository.(TaskRepository); ok {
		if err := repository.WithRootWrite(ctx, s.root.ID, write); err != nil {
			return err
		}
	} else if err := write(ctx); err != nil {
		return err
	}
	s.root = saved
	return nil
}

func (s *syncSession) finishedTime(run SyncRun) time.Time {
	finished := s.coordinator.now().UTC()
	if finished.Before(run.StartedAt) {
		return run.StartedAt
	}
	return finished
}
