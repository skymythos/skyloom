package application

import (
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadAttentionRequiresCurrentManagedExecution(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		change func(*api.Project, *api.Thread, *api.CollaborationReceipt)
	}{
		{name: "current"},
		{"project-archived", func(p *api.Project, _ *api.Thread, _ *api.CollaborationReceipt) { p.Archived = true }},
		{"thread-archived", func(_ *api.Project, th *api.Thread, _ *api.CollaborationReceipt) { th.Archived = true }},
		{"cleaning", func(_ *api.Project, th *api.Thread, _ *api.CollaborationReceipt) { th.State = api.ThreadCleaning }},
		{"unmanaged", func(_ *api.Project, th *api.Thread, _ *api.CollaborationReceipt) { th.WorkItemID = "" }},
		{"generation", func(_ *api.Project, th *api.Thread, _ *api.CollaborationReceipt) { th.ExecutionGeneration++ }},
		{"requirements", func(_ *api.Project, th *api.Thread, _ *api.CollaborationReceipt) { th.RequirementsRevision++ }},
		{"work-item", func(_ *api.Project, th *api.Thread, _ *api.CollaborationReceipt) { th.WorkItemID = "other" }},
		{"missing-attention", func(_ *api.Project, _ *api.Thread, r *api.CollaborationReceipt) { r.Attention = nil }},
		{"missing-reference", func(_ *api.Project, _ *api.Thread, r *api.CollaborationReceipt) { r.Attention.ProgressRef = "" }},
		{"missing-time", func(_ *api.Project, _ *api.Thread, r *api.CollaborationReceipt) {
			r.Attention.LastProgressAt = time.Time{}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := api.Project{}
			thread := api.Thread{State: api.ThreadActive, WorkItemID: "work", RequirementsRevision: 2, ExecutionGeneration: 3}
			receipt := api.CollaborationReceipt{Status: "attention_required", WorkItemID: "work", RequirementsRevision: 2, ExecutionGeneration: 3, Attention: &api.ThreadAttention{ProgressRef: "evidence-1", LastProgressAt: time.Now().UTC()}}
			if tc.change != nil {
				tc.change(&project, &thread, &receipt)
			}
			if got := validThreadAttentionReceipt(project, thread, receipt); got != (tc.name == "current") {
				t.Fatalf("attention admission = %v", got)
			}
		})
	}
}

// 监督使用与终态回执相同的权威批次与工作许可，但原执行必须仍在运行。
// 这覆盖真实 PostgreSQL continuation 路径，避免只有提示词或纯函数自证。
func TestNativeThreadAttentionContinuesMainWithoutRestartingChild(t *testing.T) {
	t.Parallel()
	a, chat, principal, root, batch := newThreadMainFixture(t)
	chat.thread.WorkItemID, chat.thread.RequirementsRevision, chat.thread.ExecutionGeneration = "work", 2, 3
	chat.child.Turns[0].Status = workspaceagent.TurnRunning
	receipt := &batch.Receipts[0]
	receipt.Status, receipt.WorkItemID = "attention_required", "work"
	receipt.RequirementsRevision, receipt.ExecutionGeneration = 2, 3
	receipt.Attention = &api.ThreadAttention{ProgressRef: "evidence-1", LastProgressAt: time.Now().Add(-time.Hour).UTC()}
	chat.receipts.batches = []api.CollaborationBatch{batch}
	handled, err := a.HandleBatch(t.Context(), principal, batch)
	if err != nil || !handled || chat.starts != 1 {
		t.Fatalf("handled=%v main starts=%d error=%v", handled, chat.starts, err)
	}
	if chat.child.Turns[0].Status != workspaceagent.TurnRunning || len(chat.child.Turns) != 1 {
		t.Fatal("supervision restarted or canceled child execution")
	}
	current, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.ContinuationCount != 1 {
		t.Fatalf("root=%+v error=%v", current, err)
	}
	if _, err = a.HandleBatch(t.Context(), principal, batch); err == nil || chat.starts != 1 {
		t.Fatalf("duplicate attention started main twice: starts=%d error=%v", chat.starts, err)
	}
}

func TestThreadAttentionCannotContinueCompletedChild(t *testing.T) {
	t.Parallel()
	child := workspaceagent.Conversation{ID: "child", UserID: "owner", WorkspaceID: "ws"}
	receipt := api.CollaborationReceipt{Status: "attention_required", InvocationID: "run", SourceTurnID: "source"}
	turn := workspaceagent.Turn{ID: "run", ThreadSourceTurnID: "source", UserID: child.UserID, WorkspaceID: child.WorkspaceID, ConversationID: child.ID}
	for _, status := range []workspaceagent.TurnStatus{workspaceagent.TurnQueued, workspaceagent.TurnSucceeded, workspaceagent.TurnCanceled, workspaceagent.TurnFailed} {
		turn.Status = status
		if receiptChildTurnMatches(turn, child, receipt) {
			t.Fatalf("stale attention admitted for child status %s", status)
		}
	}
	turn.Status = workspaceagent.TurnRunning
	if !receiptChildTurnMatches(turn, child, receipt) {
		t.Fatal("current running child rejected")
	}
}
