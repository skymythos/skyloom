package agentconversation

import (
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeTerminalBatchConflictDoesNotPublishPartialReply(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("terminal-atomic")
	if _, _, err := s.Accept(t.Context(), q, "terminal-key"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, []native.Event{
		{Sequence: 1, Kind: "completed", Text: "必须与批次一起回滚"},
		{Sequence: 2, Kind: "message", Text: "终态之后不能继续正文"},
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("post-terminal conflict: %v", err)
	}
	detail, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil || len(detail.Messages) != 1 || detail.Turns[0].Status != "running" {
		t.Fatalf("terminal escaped failed batch: %+v %v", detail, err)
	}
	events, err := s.NativeTurnEvents(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID)
	if err != nil || len(events) != 0 {
		t.Fatalf("terminal native event escaped: %+v %v", events, err)
	}
}

func TestNativeBatchRejectsInvalidInputAndCrossWorkspaceHistory(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("batch-authorization")
	if _, _, err := s.Accept(t.Context(), q, "authorization-key"); err != nil {
		t.Fatal(err)
	}
	for _, events := range [][]native.Event{nil, {{Sequence: 0, Kind: "message"}}, make([]native.Event, 257)} {
		if err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, events); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid batch accepted: %v", err)
		}
	}
	if _, err := s.NativeTurnEvents(t.Context(), "another-workspace", q.Conversation.ID, q.Turn.ID); err == nil {
		t.Fatal("history exposed across workspace")
	}
}
