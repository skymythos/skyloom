package agentconversation

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestStoreImportConversationAndIdempotency(t *testing.T) {
	t.Parallel()
	s := openTest(t)

	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	conv := api.Conversation{
		ID:                    "chat-import-001",
		UserID:                s.owner,
		WorkspaceID:           "workspace",
		Type:                  "agent_session",
		Title:                 "排查登录异常",
		ActionMode:            "smart_approval",
		ActionModeRevision:    1,
		AgentBotID:            "assistant",
		AgentBotRevision:      1,
		EnvironmentGeneration: 1,
		RuntimeID:             "codex",
		CreatedAt:             now.Add(-time.Minute),
		UpdatedAt:             now,
	}
	msgs := []api.Message{
		{ID: "chat-import-001-0", ConversationID: conv.ID, Role: "user", Text: "排查 500 错误", CreatedAt: now.Add(-time.Minute)},
		{ID: "chat-import-001-1", ConversationID: conv.ID, Role: "assistant", Text: "已定位为空指针。", CreatedAt: now},
	}
	payload, _ := json.Marshal(struct {
		Conversation api.Conversation
		Messages     []api.Message
	}{conv, msgs})

	got, err := s.Import(t.Context(), "workspace", payload)
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if got.ID != conv.ID || got.Title != "排查登录异常" {
		t.Fatalf("unexpected imported conversation: %+v", got)
	}
	replayed, err := s.Import(t.Context(), "workspace", payload)
	if err != nil || replayed.ID != conv.ID {
		t.Fatalf("idempotent Import failed: got=%+v err=%v", replayed, err)
	}
	detail, err := s.Detail(t.Context(), "workspace", conv.ID)
	if err != nil || len(detail.Messages) != 2 || detail.Messages[0].Text != "排查 500 错误" || detail.Messages[1].Text != "已定位为空指针。" {
		t.Fatalf("Get imported detail=%+v err=%v", detail, err)
	}

	// Missing project must be rejected cleanly.
	projConv := conv
	projConv.ID = "chat-import-002"
	projConv.ProjectID = "missing-proj"
	projMsgs := []api.Message{{ID: "chat-import-002-0", ConversationID: projConv.ID, Role: "user", Text: "hi"}}
	badProjPayload, _ := json.Marshal(struct {
		Conversation api.Conversation
		Messages     []api.Message
	}{projConv, projMsgs})
	if _, err := s.Import(t.Context(), "workspace", badProjPayload); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing project, got %v", err)
	}
}
