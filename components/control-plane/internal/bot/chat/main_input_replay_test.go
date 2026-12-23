package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 当前 root 本身来自一次重试时，补充输入的幂等仍按自己的消息判断，不能误用 root 的 RetrySourceTurnID。
func TestMainInputReplayDoesNotInheritRootRetrySource(t *testing.T) {
	f := newThreadToolFixture(t)
	q := mainInputTestRequest(f, "input-on-retried-root")
	c, _ := f.repo.GetConversationBinding(t.Context(), f.principal.SubjectID, q.ConversationID)
	receipt := &api.MainInputReceipt{ID: "stable-input", MessageID: "input-message", TurnID: "retried-root", State: api.MainInputAccepted}
	stored := workspaceagent.Acceptance{Conversation: c, Message: workspaceagent.Message{ID: receipt.MessageID, ConversationID: c.ID, TurnID: receipt.TurnID, Role: "user", Text: q.Text, MainInput: receipt}, Turn: workspaceagent.Turn{ID: receipt.TurnID, ConversationID: c.ID, RetrySourceTurnID: "prior-failed-root", Model: testModelLock, WorkMode: workspaceagent.WorkModeDefault}, MainInput: receipt}
	f.repo.Mu.Lock()
	f.repo.Acceptances[chattest.AcceptanceKey(c.WorkspaceID, c.UserID, q.IdempotencyKey)] = stored
	f.repo.Mu.Unlock()
	accepted, err := f.app.SubmitMainInput(t.Context(), f.principal, q)
	if err != nil || accepted.MainInput == nil || accepted.Message.ID != receipt.MessageID || accepted.Turn.RetrySourceTurnID != "prior-failed-root" {
		t.Fatalf("same input retry lost its original receipt/root facts: %+v %v", accepted, err)
	}
	q.Text = "different input"
	if _, err = f.app.SubmitMainInput(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("different input reused existing receipt: %v", err)
	}
}
