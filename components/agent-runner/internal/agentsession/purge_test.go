package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPurgeConversationRemovesHotArchivedMetadataAndLogs(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	hot := &turn{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "hot", Status: "completed"}
	archived := &turn{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "old", Status: "completed"}
	m.state.Turns[turnKey(hot.WorkspaceID, hot.ConversationID, hot.TurnID, "")] = hot
	m.state.Conversations[key("workspace", "conversation")] = &conversation{WorkspaceID: "workspace", ConversationID: "conversation"}
	raw, _ := json.Marshal(archived)
	if _, err = m.metadataArchive.Exec(`INSERT INTO archived_metadata(kind,identity,payload) VALUES('turn','old',?)`, raw); err != nil {
		t.Fatal(err)
	}
	for _, turn := range []*turn{hot, archived} {
		if err = os.WriteFile(m.turnEventPath(turn), []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = m.PurgeConversation(t.Context(), "workspace", "conversation"); err == nil {
		t.Fatal("unreserved purge accepted")
	}
	release, err := m.QuiesceConversation(t.Context(), "workspace", "conversation")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = m.PurgeConversation(t.Context(), "workspace", "conversation"); err != nil {
		t.Fatal(err)
	}
	if len(m.state.Turns) != 0 || len(m.state.Conversations) != 0 {
		t.Fatal("metadata retained")
	}
	var n int
	if err = m.metadataArchive.QueryRow(`SELECT count(*) FROM archived_metadata`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("archive retained %d %v", n, err)
	}
	for _, turn := range []*turn{hot, archived} {
		if _, err = os.Stat(m.turnEventPath(turn)); !os.IsNotExist(err) {
			t.Fatalf("log retained %v", err)
		}
	}
	metadata, err := os.ReadFile(filepath.Join(m.cfg.Root, ".agent-sessions", "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state diskState
	if err = json.Unmarshal(metadata, &state); err != nil || len(state.Turns) != 0 || len(state.Conversations) != 0 {
		t.Fatal("disk metadata retained")
	}
	if err = m.PurgeConversation(t.Context(), "workspace", "conversation"); err != nil {
		t.Fatalf("replay %v", err)
	}
}

func TestPurgeConversationRecoversColdMetadataDeletionFailure(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	cold := &turn{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "cold", Status: "completed"}
	raw, _ := json.Marshal(cold)
	if _, err = m.metadataArchive.Exec(`INSERT INTO archived_metadata(kind,identity,payload) VALUES('turn','cold',?)`, raw); err != nil {
		t.Fatal(err)
	}
	log := m.turnEventPath(cold)
	if err = os.WriteFile(log, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	release, err := m.QuiesceConversation(t.Context(), "workspace", "conversation")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err = m.metadataArchive.Exec(`CREATE TRIGGER block_purge BEFORE DELETE ON archived_metadata BEGIN SELECT RAISE(ABORT,'injected cold archive deletion failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = m.PurgeConversation(t.Context(), "workspace", "conversation"); err == nil {
		t.Fatal("archive cleanup failure ignored")
	}
	if _, err = os.Stat(log); err != nil {
		t.Fatal("log deleted before metadata commit")
	}
	if _, err = m.metadataArchive.Exec(`DROP TRIGGER block_purge`); err != nil {
		t.Fatal(err)
	}
	if err = m.PurgeConversation(t.Context(), "workspace", "conversation"); err != nil {
		t.Fatalf("receipt recovery %v", err)
	}
	if _, err = os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("recovered log retained %v", err)
	}
}
func TestPurgeLogsRejectCorruptReceiptsAndUnsafePendingFile(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, body := range []string{"not json", `{"metadata.json":true}`} {
		if err = root.WriteFile("receipt", []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err = mergePurgeLogs(root, "receipt", map[string]bool{}); err == nil {
			t.Fatal("corrupt receipt accepted")
		}
	}
	outside := filepath.Join(t.TempDir(), "keep")
	if err = os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(root.Name(), "marker.new")); err != nil {
		t.Fatal(err)
	}
	if err = savePurgeLogs(root, "marker", map[string]bool{}); err == nil {
		t.Fatal("symlink pending receipt accepted")
	}
	if err = root.Close(); err != nil {
		t.Fatal(err)
	}
	if err = mergePurgeLogs(root, "receipt", map[string]bool{}); err == nil {
		t.Fatal("closed receipt store accepted")
	}
	if err = savePurgeLogs(root, "marker", map[string]bool{}); err == nil {
		t.Fatal("closed receipt store written")
	}
	if err = syncAgentPurgeDirectory(root); err == nil {
		t.Fatal("closed receipt store synced")
	}
}
func TestPurgeConversationChecksRuntimeAdmissionAndMetadataCorruption(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = m.CanPurgeConversation(ctx, "workspace", "conversation"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	m.conversationRuns = map[string]int{key("workspace", "conversation"): 1}
	if err = m.CanPurgeConversation(t.Context(), "workspace", "conversation"); err == nil {
		t.Fatal("active reservation accepted")
	}
	delete(m.conversationRuns, key("workspace", "conversation"))
	m.live["busy"] = &runtime{workspaceID: "workspace", conversationID: "conversation", busy: true}
	if err = m.CanPurgeConversation(t.Context(), "workspace", "conversation"); err == nil {
		t.Fatal("active runtime accepted")
	}
	delete(m.live, "busy")
	if _, err = m.metadataArchive.Exec(`INSERT INTO archived_metadata(kind,identity,payload) VALUES('turn','corrupt','{"WorkspaceID":"workspace","ConversationID":"conversation","TurnID":42}')`); err != nil {
		t.Fatal(err)
	}
	release, err := m.QuiesceConversation(t.Context(), "workspace", "conversation")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = m.PurgeConversation(t.Context(), "workspace", "conversation"); err == nil {
		t.Fatal("corrupt metadata accepted")
	}
}
