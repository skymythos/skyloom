package application

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

// 真实 PG 派发→独立 Runner SQLite/gRPC→模型召回工具；主 Turn 结束后创建仍能找回原要求。
// 不手填 Thread.SourceTurnID，不使用真实模型或外部服务。
func TestProjectRecallDurableDispatchFindsSourceAfterMainCompleted(t *testing.T) {
	w := newDispatchRunnerWire(t)
	parent, err := w.runner.app.GetConversation(t.Context(), w.runner.owner, "workspace", w.parent.ID)
	if err != nil || len(parent.Turns) != 1 || parent.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatalf("main must already be completed: %+v %v", parent.Turns, err)
	}
	q := w.request("continuous-recall")
	op, err := w.runner.app.DispatchProjectThread(t.Context(), w.runner.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.runner.app.ReconcileProjectDispatches(t.Context()); err != nil {
		t.Fatal(err)
	}
	th := w.runner.thread(op.ProjectID, op.ThreadID)
	if th.SourceTurnID != "" {
		t.Fatal("fixture manufactured a creation source instead of reading dispatch provenance")
	}
	pending := recallFromRealProjectTool(t, w, parent.Turns[0], op.ThreadID)
	if pending.Work.Revision != th.Revision {
		t.Fatalf("recall lost actual Runner revision: got=%d want=%d", pending.Work.Revision, th.Revision)
	}
	if pending.Source.Origin != "dispatch" || pending.Source.TurnID != parent.Turns[0].ID {
		t.Fatalf("pending dispatch source missing: %+v", pending.Source)
	}
	w.drive(q)
	accepted := recallFromRealProjectTool(t, w, parent.Turns[0], op.ThreadID)
	if accepted.Work.Revision != w.runner.thread(op.ProjectID, op.ThreadID).Revision {
		t.Fatal("accepted work did not expose its current revision")
	}
	if accepted.Source.Origin != "accepted_turn" || accepted.Source.TurnID != parent.Turns[0].ID || len(accepted.Source.Messages) == 0 {
		t.Fatalf("accepted execution lost source: %+v", accepted.Source)
	}
	if !strings.Contains(string(accepted.Source.Messages[0]), "调查独立问题") {
		t.Fatalf("source body not restored: %s", accepted.Source.Messages[0])
	}
}

type realProjectRecall struct {
	Work struct {
		Revision uint64 `json:"revision"`
	} `json:"work"`
	Source struct {
		Origin   string            `json:"origin"`
		TurnID   string            `json:"turnId"`
		Messages []json.RawMessage `json:"messages"`
	} `json:"source"`
}

func recallFromRealProjectTool(t *testing.T, w *dispatchRunnerWire, turn workspaceagent.Turn, thread string) realProjectRecall {
	t.Helper()
	tools, _, err := w.runner.app.ResolveProjectTools(t.Context(), w.runner.owner, turn)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() != "project_work_recall__v1" {
			continue
		}
		raw, err := tool.Execute(t.Context(), agentruntime.RuntimeToolCall{Name: "project_work_recall__v1", WorkspaceID: turn.WorkspaceID, TurnID: turn.ID, Arguments: json.RawMessage(`{"threadId":"` + thread + `"}`), SourceCallID: "real-recall"})
		var result realProjectRecall
		if err != nil || json.Unmarshal(raw, &result) != nil {
			t.Fatalf("real recall failed: %s %v", raw, err)
		}
		return result
	}
	t.Fatal("project recall tool not registered")
	return realProjectRecall{}
}
