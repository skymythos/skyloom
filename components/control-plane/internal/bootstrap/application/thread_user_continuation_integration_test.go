package application

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

// TestManagedThreadUserContinuationRealWire 覆盖 HTTP、Application、PG、gRPC 和 SQLite；模型执行使用受控替身。
func TestManagedThreadUserContinuationRealWire(t *testing.T) {
	w := newDispatchRunnerWire(t)
	q := w.request("user-continuation")
	w.call(http.MethodPost, "project-thread-dispatch", q, 200, nil)
	op := w.drive(q)
	var accepted chat.ConversationDetail
	w.call(http.MethodPost, "send", map[string]any{
		"workspaceId": "workspace", "conversationId": op.ThreadID, "text": "继续处理",
	}, http.StatusAccepted, &accepted)
	if len(accepted.Turns) != 2 {
		t.Fatalf("user continuation did not create one new turn: %d", len(accepted.Turns))
	}
	turn := accepted.Turns[1]
	if turn.ID == op.TurnID || turn.ThreadSourceTurnID != "" {
		t.Fatalf("user continuation reused dispatch identity: %#v", turn)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var detail chat.ConversationDetail
		w.call(http.MethodGet, "conversation-get?workspaceId=workspace&conversationId="+url.QueryEscape(op.ThreadID), nil, 200, &detail)
		if len(detail.Turns) == 2 && detail.Turns[1].Status == chat.TurnSucceeded {
			return
		}
		poll := time.NewTimer(10 * time.Millisecond)
		<-poll.C
	}
	t.Fatal("user continuation did not complete through the real Runner")
}
