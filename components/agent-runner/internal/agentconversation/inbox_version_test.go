package agentconversation

import (
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func readVersionedInbox(t *testing.T, s *Store, query api.InboxQuery) api.InboxBatch {
	t.Helper()
	page, err := s.Inbox(t.Context(), "workspace", query)
	if err != nil || page.SnapshotVersion == "" {
		t.Fatalf("expected stable snapshot, got %+v %v", page, err)
	}
	return page
}

func TestInboxSnapshotFollowsCommitsAcrossPages(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()
	query := api.InboxQuery{Source: "skybot", Limit: 1}
	older := createQuestionFixture(t, s, "older", nil)
	newer := createQuestionFixture(t, s, "newer", nil)
	older.CreatedAt = newer.CreatedAt.Add(-time.Hour)
	if _, err := s.db.ExecContext(ctx, `UPDATE user_questions SET created_at=?,document=? WHERE id=?`, older.CreatedAt.UnixNano(), encode(older), older.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM user_question_commands WHERE question=?`, older.ID); err != nil {
		t.Fatal(err)
	}
	head := readVersionedInbox(t, s, query)
	if len(head.Items) != 1 || !head.HasMore || head.Items[0].SourceRef.ResourceID != newer.ID {
		t.Fatalf("unexpected first page %+v", head)
	}
	next := query
	next.Before = &api.InboxCursor{CreatedAt: head.Items[0].CreatedAt, ID: head.Items[0].ID}
	tail := readVersionedInbox(t, s, next)
	if len(tail.Items) != 1 || tail.Items[0].SourceRef.ResourceID != older.ID || head.SnapshotVersion != tail.SnapshotVersion {
		t.Fatalf("inconsistent tail %+v", tail)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM user_questions WHERE id=?`, older.ID); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if page := readVersionedInbox(t, s, query); page.SnapshotVersion != head.SnapshotVersion {
		t.Fatal("rolled-back deletion changed snapshot")
	}

	older.Message = "new detail"
	if _, err = s.db.ExecContext(ctx, `UPDATE user_questions SET document=? WHERE id=?`, encode(older), older.ID); err != nil {
		t.Fatal(err)
	}
	updated := readVersionedInbox(t, s, next)
	if updated.SnapshotVersion == head.SnapshotVersion || len(updated.Items) != 1 || updated.Items[0].Summary != older.Message {
		t.Fatalf("missed edit between pages: %+v", updated)
	}
	if page := readVersionedInbox(t, s, query); page.Items[0].ID != head.Items[0].ID || page.SnapshotVersion != updated.SnapshotVersion {
		t.Fatal("unchanged first item masked deep edit")
	}
	for _, stmt := range []string{
		`DELETE FROM user_questions WHERE conversation='older'`,
		`UPDATE turns SET status='canceled' WHERE conversation='newer'`,
		`UPDATE conversations SET deleted=1 WHERE id='newer'`,
	} {
		if _, err = s.db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
		current := readVersionedInbox(t, s, query)
		if current.SnapshotVersion == updated.SnapshotVersion {
			t.Fatalf("snapshot did not advance for %s", stmt)
		}
		updated = current
	}
}

func TestInboxSnapshotWithheldOnReadSideMigrationAndTracking(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := createQuestionFixture(t, s, "migrating", nil)
	q.State, q.WaitState = uq.StateTimedOut, uq.WaitReturned
	if _, err := s.db.ExecContext(t.Context(), `UPDATE user_questions SET state=?,wait_state=?,document=? WHERE id=?`, q.State, q.WaitState, encode(q), q.ID); err != nil {
		t.Fatal(err)
	}
	query := api.InboxQuery{Source: "skybot", Kind: "question", Limit: 1}
	page, err := s.Inbox(t.Context(), "workspace", query)
	if err != nil || len(page.Items) != 1 || page.Items[0].SourceStatus != uq.StatePending || page.SnapshotVersion != "" {
		t.Fatalf("migration must not certify a mixed snapshot: %+v %v", page, err)
	}
	stable := readVersionedInbox(t, s, query)
	query.ItemIDs = []string{stable.Items[0].ID}
	if tracked, err := s.Inbox(t.Context(), "workspace", query); err != nil || len(tracked.Items) != 1 || tracked.SnapshotVersion != "" {
		t.Fatalf("tracking must not certify a list: %+v %v", tracked, err)
	}
}

func TestInboxSnapshotChangesOnRewriteReopenAndRebuild(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	q := createQuestionFixture(t, s, "persistent", nil)
	query := api.InboxQuery{Source: "skybot", Limit: 10}
	original := readVersionedInbox(t, s, query)
	if err := s.CompactJournal(t.Context()); err != nil {
		t.Fatal(err)
	}
	compacted := readVersionedInbox(t, s, query)
	if compacted.SnapshotVersion == original.SnapshotVersion {
		t.Fatal("journal generation change retained snapshot")
	}
	for _, rebuild := range []bool{false, true} {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if rebuild {
			removeSQLiteProjection(t, root)
		}
		s = openJournalStore(t, root)
		page := readVersionedInbox(t, s, query)
		if page.SnapshotVersion == compacted.SnapshotVersion || len(page.Items) != 1 || page.Items[0].SourceRef.ResourceID != q.ID {
			t.Fatalf("rebuild=%v: stale snapshot or lost question: %+v", rebuild, page)
		}
		compacted = page
	}
}
