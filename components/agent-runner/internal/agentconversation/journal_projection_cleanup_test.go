package agentconversation

import (
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPurgeClearsManagedCrashJournalProjectionAndPreservesOtherPaths(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "journal-crash-project"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	stale := filepath.Join(s.root, ".events-123456789.ndjson")
	if err := os.WriteFile(stale, []byte(`{"conversationId":"private-project-conversation","event":"private"}`), 0600); err != nil {
		t.Fatal(err)
	}
	keep := []string{".events-not-numeric.ndjson", ".events-.ndjson", ".events-123.ndjson.backup", "events.ndjson.backup", "other.txt"}
	for _, name := range keep {
		if err := os.WriteFile(filepath.Join(s.root, name), []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	directory := filepath.Join(s.root, ".events-456.ndjson")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "keep")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(s.root, ".events-789.ndjson")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	raw, err := s.ProjectOperation(t.Context(), purgeRequest(p))
	if err != nil || !raw.(api.ProjectPurgeResult).Purged {
		t.Fatalf("purge %#v %v", raw, err)
	}
	if _, err = os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale journal retained %v", err)
	}
	for _, name := range keep {
		if _, err = os.Stat(filepath.Join(s.root, name)); err != nil {
			t.Fatalf("non-target %s touched %v", name, err)
		}
	}
	if info, e := os.Lstat(directory); e != nil || !info.IsDir() {
		t.Fatalf("directory touched %v", e)
	}
	if info, e := os.Lstat(link); e != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink touched %v", e)
	}
	if raw, e := os.ReadFile(outside); e != nil || string(raw) != "keep" {
		t.Fatalf("outside touched %s %v", raw, e)
	}
}
func TestConcurrentJournalExportsSerializeCleanupAndPublish(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	a := fixture("journal-conversation")
	if _, _, err := s.Accept(t.Context(), a, "journal-accept"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".events-1.ndjson", ".events-2.ndjson"} {
		if err := os.WriteFile(filepath.Join(s.root, name), []byte("old private snapshot"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var group sync.WaitGroup
	failures := make(chan error, 12)
	for range 12 {
		group.Go(func() { failures <- s.ExportJournal(t.Context()) })
	}
	group.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if managedJournalProjection(entry.Name()) {
			t.Fatalf("temporary journal retained %s", entry.Name())
		}
	}
	body, err := os.ReadFile(filepath.Join(s.root, "events.ndjson"))
	if err != nil || len(body) == 0 {
		t.Fatalf("published journal missing %v", err)
	}
}
func TestJournalProjectionMatcherAndMissingRootFailClosed(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{".events-0.ndjson": true, ".events-1234567890.ndjson": true, ".events-１２.ndjson": false, ".events--1.ndjson": false, ".events-1.ndjson/x": false, ".events-1.ndjson": true, ".events-1.txt": false} {
		if got := managedJournalProjection(name); got != want {
			t.Fatalf("matcher %q=%v", name, got)
		}
	}
	s := openTest(t)
	old := s.root
	s.root = filepath.Join(t.TempDir(), "missing")
	if err := s.ExportJournal(t.Context()); err == nil {
		t.Fatal("missing root export acknowledged")
	}
	s.root = old
}

func TestUnifiedJournalSkipsPerTurnFullNDJSONExportWhilePreservingCrashRecovery(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if s.journalHandle == nil {
		_ = s.Close()
		t.Fatal("expected unified session.journal to be enabled")
	}
	a := fixture("no-per-turn-ndjson")
	if _, _, err := s.Accept(t.Context(), a, "accept-key"); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), "workspace", a.Conversation.ID, a.Turn.ID); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	if err := s.AppendNative(t.Context(), "workspace", a.Conversation.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "fast"}); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	if err := s.exportLegacyJournalIfNeeded(t.Context()); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "events.ndjson")); !errors.Is(err, os.ErrNotExist) {
		_ = s.Close()
		t.Fatalf("expected events.ndjson not to be written per turn when session.journal is active, err=%v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	detail, err := reopened.Detail(t.Context(), "workspace", a.Conversation.ID)
	if err != nil || len(detail.Messages) != 2 || detail.Messages[1].Text != "fast" {
		t.Fatalf("reopened detail mismatch: %+v err=%v", detail, err)
	}
}
