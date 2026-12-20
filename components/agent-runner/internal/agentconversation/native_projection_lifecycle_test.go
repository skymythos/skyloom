package agentconversation

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestNativeProjectionPurgeCascadeCompactionAndJournalRebuild(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	p := createProjectFixture(t, s, "projection-purge-project")
	q := projectConversationFixture(t, s, p.ID, "projection-purge-conversation")
	secret := "projection-private-body-b8a9d1"
	if _, err := s.db.Exec(`INSERT INTO native_projections(turn,document) VALUES(?,?)`, q.Turn.ID, []byte(secret)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE turns SET status='completed' WHERE id=?`, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	p = archivePurgeFixture(t, s, p)
	value, err := s.ProjectOperation(t.Context(), purgeRequest(p))
	if err != nil || !value.(api.ProjectPurgeResult).Purged {
		t.Fatalf("purge=%+v %v", value, err)
	}
	assertNoNativeProjection(t, s, q.Turn.ID)
	journal, err := os.ReadFile(filepath.Join(root, journalFileName))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(journal, []byte(secret)) || bytes.Contains(journal, []byte(hex.EncodeToString([]byte(secret)))) {
		t.Fatal("purged projection body survived journal compaction")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	assertNoNativeProjection(t, openJournalStore(t, root), q.Turn.ID)
}

func assertNoNativeProjection(t *testing.T, s *Store, turn string) {
	t.Helper()
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM native_projections WHERE turn=?`, turn).Scan(&count); err != nil || count != 0 {
		t.Fatalf("projection survived turn deletion: %d %v", count, err)
	}
}
