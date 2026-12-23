package agentconversation

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestJournalAppendSurvivesProjectionCommitFailure(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	s.journal.mu.Lock()
	s.journal.beforeProjectionCommit = func() error { return errors.New("projection unavailable") }
	s.journal.mu.Unlock()
	if _, err := s.db.Exec(`INSERT INTO metadata(key,value) VALUES('pending-after-crash','1')`); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("write error = %v", err)
	}
	if s.journal.failure() == nil {
		t.Fatal("binding was not poisoned")
	}
	if _, err := s.db.Exec(`INSERT INTO metadata(key,value) VALUES('after-poison','1')`); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("poisoned write error = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "conversations.sqlite")); err != nil {
		t.Fatal("rollback removed projection database")
	}
	reopened := openJournalStore(t, root)
	var value string
	if err := reopened.db.QueryRow(`SELECT value FROM metadata WHERE key='pending-after-crash'`).Scan(&value); err != nil || value != "1" {
		t.Fatalf("replayed value=%q err=%v", value, err)
	}
	if err := reopened.db.QueryRow(`SELECT value FROM metadata WHERE key='after-poison'`).Scan(&value); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("poisoned write was replayed: %q %v", value, err)
	}
}

func TestJournalRejectsSecondWriterUntilClose(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	if second, err := Open(root, "owner"); err == nil {
		_ = second.Close()
		t.Fatal("second writer opened")
	} else if !errors.Is(err, sessionjournal.ErrLocked) && !errors.Is(err, ErrUnavailable) {
		t.Fatalf("second writer error = %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO metadata(key,value) VALUES('first-writer','1')`); err != nil {
		t.Fatalf("first writer unusable: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, "owner")
	if err != nil {
		t.Fatalf("reopen after close: %v", err)
	}
	if err = reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestJournalRejectsSymlinkedAuthorityPaths(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(canonicalTemp(t), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{journalFileName, journalLockName, ".session.journal.rewrite-evil"} {
		root := canonicalTemp(t)
		link := filepath.Join(root, name)
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		if s, err := Open(root, "owner"); err == nil {
			_ = s.Close()
			t.Fatalf("symlinked %s accepted", name)
		} else if !errors.Is(err, ErrInvalid) {
			t.Fatalf("symlinked %s error = %v", name, err)
		}
		if raw, err := os.ReadFile(outside); err != nil || string(raw) != "keep" {
			t.Fatalf("outside changed: %s %v", raw, err)
		}
	}
}

func TestJournalOwnerMismatchDoesNotTouchAuthorityFiles(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	foreign := filepath.Join(root, "conversations.sqlite")
	db, err := sql.Open("sqlite", foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE metadata(key TEXT PRIMARY KEY,value TEXT NOT NULL); INSERT INTO metadata(key,value) VALUES('owner','intruder')`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(root, "owner"); err == nil {
		_ = s.Close()
		t.Fatal("foreign database accepted")
	} else if !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign database error = %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, journalFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal created for foreign database: %v", err)
	}

	root = canonicalTemp(t)
	s := openJournalStore(t, root)
	if _, err = s.db.Exec(`INSERT INTO metadata(key,value) VALUES('kept','1')`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, journalFileName))
	if err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	if s, err := Open(root, "intruder"); err == nil {
		_ = s.Close()
		t.Fatal("journal owner mismatch accepted")
	} else if !errors.Is(err, ErrForbidden) {
		t.Fatalf("journal owner mismatch error = %v", err)
	}
	after, err := os.ReadFile(filepath.Join(root, journalFileName))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("journal changed: err=%v equal=%t", err, bytes.Equal(before, after))
	}
	if _, err = os.Stat(filepath.Join(root, "conversations.sqlite")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("database rebuilt for mismatched owner: %v", err)
	}
}

func TestJournalPurgeCompactsDeletedContentAndStaleCheckpointRebuilds(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	p := createProjectFixture(t, s, "journal-purge-project")
	marker := "journal-purge-secret-6d1f"
	p.Instructions = marker
	updated, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: p.WorkspaceID, ProjectID: p.ID,
		ExpectedRevision: p.Revision, IdempotencyKey: "instructions-" + p.ID, Value: encode(p)})
	if err != nil {
		t.Fatal(err)
	}
	p = updated.(api.Project)
	accepted := projectConversationFixture(t, s, p.ID, "journal-purge-conversation")
	if _, err := s.db.Exec(`UPDATE turns SET status='completed' WHERE id=?`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE messages SET document=? WHERE conversation=?`,
		[]byte(`{"text":"`+marker+`"}`), accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	p = archivePurgeFixture(t, s, p)
	stale, err := readJournalCheckpoint(t.Context(), s.db)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.ProjectOperation(t.Context(), purgeRequest(p))
	if err != nil || !raw.(api.ProjectPurgeResult).Purged {
		t.Fatalf("purge %#v %v", raw, err)
	}
	journal, err := os.ReadFile(filepath.Join(root, journalFileName))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(journal, []byte(marker)) || bytes.Contains(journal, []byte(hex.EncodeToString([]byte(marker)))) {
		t.Fatal("compacted journal still contains deleted content")
	}
	// 模拟 Rewrite rename 已完成、SQLite 新水位尚未提交的崩溃窗口。
	if _, err = s.db.Exec(`UPDATE session_journal_state SET generation=?,applied=?,baseline=? WHERE id=1`,
		stale.generation, stale.applied, stale.baseline); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openJournalStore(t, root)
	for _, query := range []string{
		`SELECT count(*) FROM projects WHERE id='` + p.ID + `'`,
		`SELECT count(*) FROM conversations WHERE json_extract(document,'$.projectId')='` + p.ID + `'`,
		`SELECT count(*) FROM messages WHERE conversation='` + accepted.Conversation.ID + `'`,
	} {
		var count int
		if err := reopened.db.QueryRow(query).Scan(&count); err != nil || count != 0 {
			t.Fatalf("deleted content resurrected by %s: %d %v", query, count, err)
		}
	}
	if _, err := reopened.db.Exec(`INSERT INTO metadata(key,value) VALUES('after-rebuild','1')`); err != nil {
		t.Fatalf("store unusable after stale checkpoint rebuild: %v", err)
	}
}
