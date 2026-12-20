package agentconversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

func insertMessageFixture(t *testing.T, s *Store, convID, msgID, text string, ordinal int) {
	t.Helper()
	doc := encode(api.Message{
		ID:             msgID,
		ConversationID: convID,
		Role:           "user",
		Text:           text,
		CreatedAt:      time.Now().UTC(),
	})
	if _, err := s.db.ExecContext(t.Context(), `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?)`, msgID, convID, doc, ordinal); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveConversationLifecycleAndListPagePreview(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	var stopped []string
	s.stopSidecars = func(_ context.Context, ws, conv string) error {
		stopped = append(stopped, ws+"/"+conv)
		return nil
	}

	insertDirectoryConversation(t, s, "qc-active", "workspace", "2026-11-15T01:00:00Z")
	insertDirectoryConversation(t, s, "qc-arch", "workspace", "2026-11-15T02:00:00Z")
	longText := "  第一行\n\t第二段  " + strings.Repeat("字", 130)
	insertMessageFixture(t, s, "qc-arch", "msg-1", longText, 1)
	insertMessageFixture(t, s, "qc-arch", "msg-empty", "   ", 2)

	archived, err := s.Archive(t.Context(), "workspace", "qc-arch", true)
	if err != nil {
		t.Fatalf("archive failed: %v", err)
	}
	if !archived.Archived || !strings.HasSuffix(archived.LastMessagePreview, "…") {
		t.Fatalf("unexpected archived result: %+v", archived)
	}
	if len([]rune(archived.LastMessagePreview)) != conversationPreviewMaxRunes {
		t.Fatalf("preview rune len=%d want=%d", len([]rune(archived.LastMessagePreview)), conversationPreviewMaxRunes)
	}
	if len(stopped) != 1 || stopped[0] != "workspace/qc-arch" {
		t.Fatalf("sidecar stops=%v, want [workspace/qc-arch]", stopped)
	}

	// Idempotent archive keeps state valid and calls stopClosedSidecars again cleanly.
	if again, err := s.Archive(t.Context(), "workspace", "qc-arch", true); err != nil || !again.Archived {
		t.Fatalf("idempotent archive failed: %+v %v", again, err)
	}

	// Ensure lastMessagePreview is NOT stored inside SQLite conversations.document.
	var storedRaw []byte
	if err := s.db.QueryRowContext(t.Context(), `SELECT document FROM conversations WHERE id='qc-arch'`).Scan(&storedRaw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(storedRaw), "lastMessagePreview") {
		t.Fatalf("transient preview leaked into conversations.document: %s", storedRaw)
	}

	onlyActive, onlyArchived := false, true
	activePage, err := s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 20, Archived: &onlyActive})
	if err != nil || activePage.Total != 1 || len(activePage.Items) != 1 || activePage.Items[0].ID != "qc-active" {
		t.Fatalf("active page=%+v err=%v", activePage, err)
	}
	archivedPage, err := s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 20, Archived: &onlyArchived})
	if err != nil || archivedPage.Total != 1 || len(archivedPage.Items) != 1 || archivedPage.Items[0].ID != "qc-arch" {
		t.Fatalf("archived page=%+v err=%v", archivedPage, err)
	}
	if !archivedPage.Items[0].Archived || archivedPage.Items[0].LastMessagePreview != archived.LastMessagePreview {
		t.Fatalf("archived page item mismatch: %+v", archivedPage.Items[0])
	}

	restored, err := s.Archive(t.Context(), "workspace", "qc-arch", false)
	if err != nil || restored.Archived {
		t.Fatalf("restore failed: %+v %v", restored, err)
	}
	archivedPage, err = s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 20, Archived: &onlyArchived})
	if err != nil || archivedPage.Total != 0 || len(archivedPage.Items) != 0 {
		t.Fatalf("archived page after restore=%+v err=%v", archivedPage, err)
	}

	// Re-archive then delete: deleted items disappear from archived list.
	if _, err := s.Archive(t.Context(), "workspace", "qc-arch", true); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), "workspace", "qc-arch"); err != nil {
		t.Fatalf("delete archived failed: %v", err)
	}
	archivedPage, err = s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 20, Archived: &onlyArchived})
	if err != nil || archivedPage.Total != 0 {
		t.Fatalf("deleted item leaked into archived page: %+v %v", archivedPage, err)
	}
}

func TestArchiveRejectsNonQuickChatAndBlocksNewTurns(t *testing.T) {
	t.Parallel()
	s := openTest(t)

	projDoc := encode(api.Project{
		ID: "proj-1", UserID: "owner", WorkspaceID: "workspace", Name: "Proj 1", Kind: "project", Revision: 1,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	})
	if _, err := s.db.ExecContext(t.Context(), `INSERT INTO projects(id,workspace,document,archived) VALUES(?,?,?,0)`, "proj-1", "workspace", projDoc); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		doc     api.Conversation
		wantErr error
	}{
		{
			doc:     api.Conversation{ID: "proj-conv", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", ProjectID: "proj-1", UpdatedAt: time.Now().UTC()},
			wantErr: ErrConflict,
		},
		{
			doc:     api.Conversation{ID: "thread-conv", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", ProjectID: "proj-1", ThreadID: "th-1", ParentConversationID: "proj-conv", UpdatedAt: time.Now().UTC()},
			wantErr: ErrConflict,
		},
		{
			doc:     api.Conversation{ID: "assistant-conv", UserID: "owner", WorkspaceID: "workspace", Type: "assistant_chat", UpdatedAt: time.Now().UTC()},
			wantErr: ErrForbidden,
		},
	} {
		if _, err := s.db.ExecContext(t.Context(), `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, tc.doc.ID, tc.doc.WorkspaceID, encode(tc.doc)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Archive(t.Context(), "workspace", tc.doc.ID, true); !errors.Is(err, tc.wantErr) {
			t.Fatalf("%s archive err=%v want %v", tc.doc.ID, err, tc.wantErr)
		}
	}

	prepared, err := s.Prepare(t.Context(), api.Conversation{
		ID: "qc-prepared", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session",
		RuntimeID: "pi", ActionMode: "confirm_each", ActionModeRevision: 1, EnvironmentGeneration: 1,
		Title: "新会话", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Archive(t.Context(), "workspace", prepared.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prepare(t.Context(), prepared); !errors.Is(err, ErrConflict) {
		t.Fatalf("prepare on archived err=%v want ErrConflict", err)
	}

	sum := sha256.Sum256([]byte("archived-turn"))
	_, _, err = s.Accept(t.Context(), api.Accept{
		Conversation: prepared,
		Message:      api.Message{ID: "msg-1", ConversationID: prepared.ID, Role: "user", Text: "hello", TurnID: "turn-1"},
		Turn: api.Turn{
			ID: "turn-1", UserID: "owner", WorkspaceID: "workspace", ConversationID: prepared.ID,
			MessageID: "msg-1", RequestSHA256: hex.EncodeToString(sum[:]),
		},
	}, "key-1")
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("accept on archived err=%v want ErrConflict", err)
	}
}

func TestArchiveConversationRPCRoundTrip(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	insertDirectoryConversation(t, s, "qc-rpc", "workspace", "2026-11-15T00:00:00Z")
	server, err := NewServer(t.Context(), s, 7, localRunner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))

	reply, err := server.Call(ctx, &api.Request{
		Operation:      "archive",
		WorkspaceID:    "workspace",
		ConversationID: "qc-rpc",
		Value:          encode(map[string]any{"archived": true}),
	})
	if err != nil || reply.Error != "" {
		t.Fatalf("archive RPC failed: %+v %v", reply, err)
	}
	var got api.Conversation
	if err := json.Unmarshal(reply.Data, &got); err != nil || !got.Archived {
		t.Fatalf("unexpected RPC reply: %s err=%v", reply.Data, err)
	}

	invalidReply, err := server.Call(ctx, &api.Request{
		Operation:      "archive",
		WorkspaceID:    "workspace",
		ConversationID: "qc-rpc",
		Value:          json.RawMessage(`{}`),
	})
	if err != nil || invalidReply.Error != "invalid" {
		t.Fatalf("expected invalid RPC error, got %+v %v", invalidReply, err)
	}
}

func TestArchiveForkedQuickChatAndRejectProjectFork(t *testing.T) {
	t.Parallel()
	s := openTest(t)

	insertDirectoryConversation(t, s, "qc-parent", "workspace", "2026-11-15T01:00:00Z")
	insertMessageFixture(t, s, "qc-parent", "msg-parent", "父会话初始消息", 1)

	now := time.Date(2026, 11, 15, 2, 0, 0, 0, time.UTC)
	forkedChild := api.Conversation{
		ID:                   "chat-fork-quick-1",
		UserID:               "owner",
		WorkspaceID:          "workspace",
		Type:                 "agent_session",
		ParentConversationID: "qc-parent",
		ParentMessageID:      "msg-parent",
		Title:                "侧聊 · 父会话初始消息",
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	forkedMsg := api.Message{
		ID:             "chat-fork-quick-1-0",
		ConversationID: forkedChild.ID,
		Role:           "user",
		Text:           "分叉消息摘要",
		CreatedAt:      now,
	}
	if _, err := s.Fork(t.Context(), "workspace", encode(map[string]any{
		"child":    forkedChild,
		"messages": []api.Message{forkedMsg},
	})); err != nil {
		t.Fatalf("fork quick chat failed: %v", err)
	}

	archived, err := s.Archive(t.Context(), "workspace", forkedChild.ID, true)
	if err != nil {
		t.Fatalf("archive forked quick chat failed: %v", err)
	}
	if !archived.Archived || archived.ParentConversationID != "qc-parent" || archived.LastMessagePreview != "分叉消息摘要" {
		t.Fatalf("unexpected archived forked quick chat: %+v", archived)
	}

	onlyActive, onlyArchived := false, true
	activePage, err := s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 20, Archived: &onlyActive})
	if err != nil || activePage.Total != 1 || len(activePage.Items) != 1 || activePage.Items[0].ID != "qc-parent" {
		t.Fatalf("active page=%+v err=%v", activePage, err)
	}
	archivedPage, err := s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 20, Archived: &onlyArchived})
	if err != nil || archivedPage.Total != 1 || len(archivedPage.Items) != 1 || archivedPage.Items[0].ID != forkedChild.ID {
		t.Fatalf("archived page=%+v err=%v", archivedPage, err)
	}

	restored, err := s.Archive(t.Context(), "workspace", forkedChild.ID, false)
	if err != nil || restored.Archived {
		t.Fatalf("restore forked quick chat failed: %+v %v", restored, err)
	}
	archivedPage, err = s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 20, Archived: &onlyArchived})
	if err != nil || archivedPage.Total != 0 || len(archivedPage.Items) != 0 {
		t.Fatalf("expected 0 archived after restore, got %+v err=%v", archivedPage, err)
	}

	projDoc := encode(api.Project{
		ID: "proj-1", UserID: "owner", WorkspaceID: "workspace", Name: "Proj 1", Kind: "project", Revision: 1,
		CreatedAt: now, UpdatedAt: now,
	})
	if _, err := s.db.ExecContext(t.Context(), `INSERT INTO projects(id,workspace,document,archived) VALUES(?,?,?,0)`, "proj-1", "workspace", projDoc); err != nil {
		t.Fatal(err)
	}
	projMain := api.Conversation{
		ID: "proj-main", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session",
		ProjectID: "proj-1", CreatedAt: now, UpdatedAt: now,
	}
	if _, err := s.db.ExecContext(t.Context(), `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, projMain.ID, projMain.WorkspaceID, encode(projMain)); err != nil {
		t.Fatal(err)
	}
	projFork := api.Conversation{
		ID:                   "chat-fork-proj-1",
		UserID:               "owner",
		WorkspaceID:          "workspace",
		Type:                 "agent_session",
		ProjectID:            "proj-1",
		ProjectRole:          "discussion",
		ParentConversationID: "proj-main",
		ParentMessageID:      "msg-proj",
		Title:                "侧聊 · 项目消息",
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	if _, err := s.Fork(t.Context(), "workspace", encode(map[string]any{
		"child":    projFork,
		"messages": []api.Message{},
	})); err != nil {
		t.Fatalf("fork project conversation failed: %v", err)
	}
	if _, err := s.Archive(t.Context(), "workspace", projFork.ID, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("project fork archive err=%v want ErrConflict", err)
	}
}
