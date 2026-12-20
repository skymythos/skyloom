package documentsync

import (
	"context"
	"errors"
	"fmt"
)

func (s *syncSession) processPage(ctx context.Context, page ProviderPage) error {
	documents := map[string]SourceDocument{}
	memberships := map[string]SourceMembership{}
	for _, candidate := range page.Documents {
		if err := s.current(ctx); err != nil {
			return err
		}
		if err := candidate.validate(); err != nil {
			return err
		}
		if _, duplicate := s.seenExternal[candidate.ExternalID]; duplicate {
			return fmt.Errorf("%w: duplicate provider document %q", ErrInvalid, candidate.ExternalID)
		}
		s.seenExternal[candidate.ExternalID] = struct{}{}
		item, document, membership, err := s.processDocument(ctx, candidate)
		if fatalDocumentError(err) {
			return err
		}
		s.run.Items = append(s.run.Items, item)
		if document.ID != "" {
			documents[document.ID] = document
			s.documents[document.ID] = document
		}
		if membership.DocumentID == "" {
			continue
		}
		memberships[membership.DocumentID] = membership
		s.memberships[membership.DocumentID] = membership
		s.seen[membership.DocumentID] = struct{}{}
	}
	s.root.Cursor, s.run.CursorAfter = page.NextCursor, page.NextCursor
	if page.Complete {
		s.completePage(ctx, page, documents, memberships)
	}
	sortItems(s.run.Items)
	return s.commit(ctx, s.run, documentValues(documents), membershipValues(memberships))
}

func fatalDocumentError(err error) bool {
	return errors.Is(err, ErrAuthorization) || errors.Is(err, ErrStopped) || errors.Is(err, ErrLeaseLost) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (s *syncSession) completePage(ctx context.Context, page ProviderPage, documents map[string]SourceDocument, memberships map[string]SourceMembership) {
	s.run.FullScan = !page.Incremental
	s.root.Cursor, s.root.Checkpoint, s.root.ScanRunID = "", page.Checkpoint, ""
	s.run.CursorAfter, s.run.CheckpointAfter = "", page.Checkpoint
	if !page.Incremental {
		s.finalizeMissing(ctx, documents, memberships)
	}
	s.run.FinishedAt = s.finishedTime(s.run)
	s.root.LastSyncAt = timePointer(s.run.FinishedAt)
	if s.run.HasFailures() || s.taskHasQuarantined() {
		s.run.Status, s.root.Status, s.root.LastError = RunPartial, RootActive, "one or more documents failed to synchronize"
		return
	}
	s.run.Status, s.root.Status, s.root.LastError = RunSucceeded, RootActive, ""
	s.root.LastSuccessAt = timePointer(s.run.FinishedAt)
}

func (s *syncSession) taskHasQuarantined() bool {
	if s.root.Task == nil {
		return false
	}
	for _, item := range s.run.Items {
		if item.Status == ItemQuarantined {
			return true
		}
	}
	return false
}
