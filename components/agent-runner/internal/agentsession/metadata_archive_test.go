package agentsession

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// 用超过保留窗口的真实元数据验证压缩与重启；旧 Turn 必须仍去重，旧会话仍可恢复原生身份。
func TestMetadataCompactionPreservesReplayAndConversationAcrossRestart(t *testing.T) {
	cfg := Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"sh", "-c", "exit 99"}}}
	m, err := newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for n := range 1200 {
		conversationID := fmt.Sprintf("conversation-%04d", n)
		ck := key("workspace", conversationID)
		m.state.Conversations[ck] = &conversation{WorkspaceID: "workspace", ConversationID: conversationID, RuntimeID: "codex", NativeSessionID: "native-" + conversationID, Home: filepath.Join(cfg.Root, conversationID), Generation: 1}
		m.state.Turns[turnKey("workspace", conversationID, "turn")] = &turn{WorkspaceID: "workspace", ConversationID: conversationID, TurnID: "turn", Status: "completed", UpdatedUnix: int64(n)}
	}
	m.pruneTurnLogsLocked(t.Context())
	if len(m.state.Turns) != maxRetainedTurnLogs || len(m.state.Conversations) > maxRetainedConversations {
		t.Fatalf("hot metadata still grows: turns=%d conversations=%d", len(m.state.Turns), len(m.state.Conversations))
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	var events []agentbotv1.Event
	err = restarted.Run(t.Context(), "owner", 1, agentbotv1.RunRequest{
		WorkspaceID: "workspace", ConversationID: "conversation-0000", TurnID: "turn", RuntimeID: "codex", RuntimeGeneration: 1,
		Prompt: "must never execute", ActionMode: "automatic", Model: agentbotv1.Model{Protocol: "openai-responses", ModelID: "model", BaseURL: "http://127.0.0.1:8080/v1", APIKey: "secret"},
	}, func(event agentbotv1.Event) error { events = append(events, event); return nil })
	if err != nil || len(events) != 1 || events[0].ErrorCode != "replay_expired" {
		t.Fatalf("expired Turn was rerun: events=%+v err=%v", events, err)
	}
	conversation, err := restarted.lookupConversationLocked(t.Context(), key("workspace", "conversation-0000"))
	if err != nil || conversation == nil || conversation.NativeSessionID != "native-conversation-0000" {
		t.Fatalf("native session identity lost: %+v %v", conversation, err)
	}
	metadata, err := os.ReadFile(restarted.statePath())
	if err != nil || strings.Contains(string(metadata), "secret") {
		t.Fatalf("unsafe metadata: %v", err)
	}
}

func TestArchiveFailureDoesNotForgetIdempotency(t *testing.T) {
	t.Parallel()
	cfg := Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}}
	m, err := newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	identity := turnKey("workspace", "conversation", "turn")
	m.state.Turns[identity] = &turn{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "turn", Status: "pruned"}
	if err = m.metadataArchive.Close(); err != nil {
		t.Fatal(err)
	}
	if err = m.persistLocked(t.Context()); err == nil || m.state.Turns[identity] == nil {
		t.Fatalf("archive failure discarded deduplication record: %v", err)
	}
}

func TestMetadataArchiveRejectsSymlinksAndCorruptRecords(t *testing.T) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		t.Run(suffix, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, ".agent-sessions"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(root, "target"), filepath.Join(root, ".agent-sessions", "metadata-archive.sqlite3"+suffix)); err != nil {
				t.Fatal(err)
			}
			if db, err := openMetadataArchive(t.Context(), root); err == nil {
				_ = db.Close()
				t.Fatal("accepted unsafe archive")
			}
		})
	}
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"sh"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if _, err = m.metadataArchive.Exec("INSERT INTO archived_metadata(kind,identity,payload) VALUES('turn','broken','invalid-json')"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.lookupTurnLocked(t.Context(), "broken"); err == nil {
		t.Fatal("corrupt history was treated as an unseen Turn")
	}
}

func TestJSONWriteFailureAfterArchivingStillPreservesDeduplication(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"sh"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	identity := turnKey("workspace", "conversation", "turn")
	m.state.Turns[identity] = &turn{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "turn", Status: "pruned"}
	if err = os.Mkdir(m.statePath()+".new", 0700); err != nil {
		t.Fatal(err)
	}
	if err = m.persistLocked(t.Context()); err == nil {
		t.Fatal("expected JSON snapshot write failure")
	}
	expired, err := m.lookupTurnLocked(t.Context(), identity)
	if err != nil || expired == nil || len(expired.Events) != 1 || expired.Events[0].ErrorCode != "replay_expired" {
		t.Fatalf("archive commit lost Turn identity after JSON failure: %+v %v", expired, err)
	}
}

func TestRunFailsClosedWhenArchivedIdentityIsCorrupt(t *testing.T) {
	for _, kind := range []string{"turn", "conversation"} {
		t.Run(kind, func(t *testing.T) {
			m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"sh", "-c", "exit 99"}}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = m.Close() })
			identity := key("workspace", "conversation")
			if kind == "turn" {
				identity = turnKey("workspace", "conversation", "turn")
			}
			if _, err = m.metadataArchive.Exec("INSERT INTO archived_metadata(kind,identity,payload) VALUES(?,?,?)", kind, identity, "invalid-json"); err != nil {
				t.Fatal(err)
			}
			err = m.Run(t.Context(), "owner", 1, agentbotv1.RunRequest{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "turn", RuntimeID: "codex", RuntimeGeneration: 1, Prompt: "must never execute", ActionMode: "automatic", Model: agentbotv1.Model{Protocol: "openai-responses", ModelID: "model", BaseURL: "http://127.0.0.1:8080/v1", APIKey: "secret"}}, func(agentbotv1.Event) error {
				t.Fatal("corrupt archive started a native Turn")
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), kind+" history unavailable") {
				t.Fatalf("archive corruption was not rejected: %v", err)
			}
		})
	}
}
