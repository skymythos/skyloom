package application

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 真正走 HTTP/PG/Runner SQLite，受控原生事件证明 B 已消费；主轮结束后才登记派发。
func TestProjectRecallDurableDispatchKeepsConsumedInputBSourceAfterMainCompleted(t *testing.T) {
	t.Setenv("FUSION_MAIN_INPUT_FIXTURE", "1")
	t.Setenv("FUSION_THREAD_WORK_BARRIERS", "1")
	w := newDispatchRunnerWire(t)
	var started workspaceagent.ConversationDetail
	w.call(http.MethodPost, "main-input-send", map[string]any{"workspaceId": "workspace", "conversationId": w.parent.ID, "text": "[main-input:hold] root-only-A"}, 202, &started)
	turn := started.Turns[len(started.Turns)-1]
	release := filepath.Join(w.runner.data, "barriers", turn.ID+".release")
	defer func() { _ = os.WriteFile(release, nil, 0o600) }()
	waitMainInputWire(t, w, func(workspaceagent.ConversationDetail) bool {
		_, err := os.Stat(filepath.Join(w.runner.data, "barriers", turn.ID+".started"))
		return err == nil
	})
	const body = "consumed-input-B: 调查新的明确问题并保留来源"
	w.call(http.MethodPost, "main-input-send", map[string]any{"workspaceId": "workspace", "conversationId": w.parent.ID, "text": body}, 202, nil)
	delivered := waitMainInputWire(t, w, func(d workspaceagent.ConversationDetail) bool {
		return deliveredWireInput(d, body).ID != ""
	})
	input := deliveredWireInput(delivered, body)
	if input.TurnID != turn.ID || input.MainInput.ID == "" {
		t.Fatalf("fixture input is not bound to the active main turn: %+v", input)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitMainInputWire(t, w, func(d workspaceagent.ConversationDetail) bool {
		return d.Turns[len(d.Turns)-1].ID == turn.ID && d.Turns[len(d.Turns)-1].Status == workspaceagent.TurnSucceeded
	})
	assertCompletedMainInputDispatch(t, w, turn, input)
}

func assertCompletedMainInputDispatch(t *testing.T, w *dispatchRunnerWire, turn workspaceagent.Turn, input workspaceagent.Message) {
	t.Helper()
	q := w.request("consumed-input-b-work")
	q.SourceTurnID = turn.ID
	op, err := w.runner.app.DispatchProjectThread(t.Context(), w.runner.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.runner.app.ReconcileProjectDispatches(t.Context()); err != nil {
		t.Fatal(err)
	}
	thread := w.runner.thread(op.ProjectID, op.ThreadID)
	if thread.SourceMessageID != input.ID || thread.SourceTurnID != "" {
		t.Fatalf("durable create changed live authorization or lost B: %+v", thread)
	}
	assertRealMainInputRecall(t, recallFromRealProjectTool(t, w, turn, op.ThreadID), "dispatch", turn.ID, input.ID)
	w.drive(q)
	assertRealMainInputRecall(t, recallFromRealProjectTool(t, w, turn, op.ThreadID), "accepted_turn", turn.ID, input.ID)
}

func assertRealMainInputRecall(t *testing.T, result realProjectRecall, origin, turn, input string) {
	t.Helper()
	if result.Source.Origin != origin || result.Source.TurnID != turn {
		t.Fatalf("recall source identity=%+v", result.Source)
	}
	found := false
	for _, raw := range result.Source.Messages {
		var message struct{ ID, Text string }
		if err := json.Unmarshal(raw, &message); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(message.Text, "root-only-A") {
			t.Fatalf("B work recalled original A requirement: %s", raw)
		}
		found = found || message.ID == input
	}
	if !found {
		t.Fatalf("B requirement missing: %+v", result.Source)
	}
}

func deliveredWireInput(d workspaceagent.ConversationDetail, text string) workspaceagent.Message {
	for _, message := range d.Messages {
		if message.Text == text && message.MainInput != nil && message.MainInput.State == api.MainInputDelivered {
			return message
		}
	}
	return workspaceagent.Message{}
}

// barrier 与持久快照握手均有界；不靠固定睡眠猜后台事件何时完成。
func waitMainInputWire(t *testing.T, w *dispatchRunnerWire, ready func(workspaceagent.ConversationDetail) bool) workspaceagent.ConversationDetail {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		detail, err := w.runner.app.GetConversation(t.Context(), w.runner.owner, "workspace", w.parent.ID)
		if err != nil {
			t.Fatal(err)
		}
		if ready(detail) {
			return detail
		}
		select {
		case <-t.Context().Done():
			t.Fatal("main input fixture canceled")
		case <-deadline.C:
			t.Fatalf("main input wire did not reach expected boundary: %+v", detail)
		case <-ticker.C:
		}
	}
}
