package agentconversation

import (
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeCanceledExecutionDrainsWithoutChangingTerminalState(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("cancel-drain")
	if _, _, err := s.Accept(t.Context(), q, "cancel-drain"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	request := native.RunRequest{WorkspaceID: q.Conversation.WorkspaceID, ConversationID: q.Conversation.ID, TurnID: q.Turn.ID}
	turn, err := s.telemetryTurn(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Cancel(t.Context(), request.WorkspaceID, request.ConversationID, request.TurnID, turn.Revision); err != nil {
		t.Fatal(err)
	}
	events := []native.Event{
		{Sequence: 1, Kind: "message", Text: "取消前已经收到的正文"},
		{Sequence: 2, Kind: "tool", ToolID: "pending", Status: "in_progress"},
		{Sequence: 3, Kind: "completed", Text: "不能覆盖取消终态"},
	}
	if err = s.AppendNativeBatch(t.Context(), request.WorkspaceID, request.ConversationID, request.TurnID, events); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Detail(t.Context(), request.WorkspaceID, request.ConversationID)
	if err != nil || detail.Turns[0].Status != "canceled" || len(detail.Messages) != 1 {
		t.Fatalf("cancel state changed: %+v %v", detail, err)
	}
	history, err := s.NativeTurnEvents(t.Context(), request.WorkspaceID, request.ConversationID, request.TurnID)
	if err != nil || len(history) != len(events) {
		t.Fatalf("drained history=%+v err=%v", history, err)
	}
	if err = s.recordCanceledAfterExit(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNativeBatch(t.Context(), request.WorkspaceID, request.ConversationID, request.TurnID,
		[]native.Event{{Sequence: 4, Kind: "message", Text: "退出后迟到"}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepted event after execution stopped: %v", err)
	}
}
