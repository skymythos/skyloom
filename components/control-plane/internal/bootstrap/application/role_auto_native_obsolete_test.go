package application

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type disappearingThreadBatch struct {
	threadStoppedProofFixture
	reads int
	busy  bool
}

func (f *disappearingThreadBatch) PendingCollaboration(ctx context.Context, owner string) ([]api.CollaborationBatch, error) {
	f.reads++
	if f.reads == 2 {
		f.pending = f.busy
		f.batches = nil
	}
	return f.autoReceiptFixture.PendingCollaboration(ctx, owner)
}

// 已校验的监督信号在真正受理之前失效，不应留下永远找不到 Turn 的活跃协调者。
func TestNativeObsoleteAttentionDoesNotBlockNextResult(t *testing.T) {
	t.Parallel()
	a, chat, p, root, batch := newThreadMainFixture(t)
	chat.thread.WorkItemID, chat.thread.RequirementsRevision, chat.thread.ExecutionGeneration = "work", 2, 3
	chat.child.Turns[0].Status = workspaceagent.TurnRunning
	r := &batch.Receipts[0]
	r.Status, r.WorkItemID = "attention_required", "work"
	r.RequirementsRevision, r.ExecutionGeneration = 2, 3
	r.Attention = &api.ThreadAttention{ProgressRef: "progress", LastProgressAt: time.Now().Add(-time.Hour).UTC()}
	chat.receipts.batches = []api.CollaborationBatch{batch}
	ack := &disappearingThreadBatch{threadStoppedProofFixture: a.ack.(threadStoppedProofFixture)}
	a.ack = ack
	_, err := a.HandleBatch(t.Context(), p, batch)
	if !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) || chat.starts != 0 {
		t.Fatalf("obsolete signal started execution: starts=%d error=%v", chat.starts, err)
	}
	activation, err := a.repo.Coordinator(t.Context(), root.ID)
	if err != nil || activation.State != "terminal" {
		t.Fatalf("obsolete coordinator was not settled: %+v error=%v", activation, err)
	}
	continuation, err := a.repo.GetContinuation(t.Context(), batch.ID)
	if err != nil || continuation.State != collaborationrun.ContinuationSuppressed {
		t.Fatalf("obsolete continuation=%+v error=%v", continuation, err)
	}
	chat.child.Turns[0].Status = workspaceagent.TurnSucceeded
	completed := batch
	completed.ID = "completed-after-obsolete"
	completed.Receipts = append([]api.CollaborationReceipt(nil), batch.Receipts...)
	completed.Receipts[0].ID, completed.Receipts[0].Status = "real-completion", "ready"
	completed.Receipts[0].Attention = nil
	chat.receipts.batches, chat.receipts.pending = []api.CollaborationBatch{completed}, true
	if handled, err := a.HandleBatch(t.Context(), p, completed); err != nil || !handled || chat.starts != 1 {
		t.Fatalf("real result blocked after obsolete attention: handled=%v starts=%d error=%v", handled, chat.starts, err)
	}
	current, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.State != collaborationrun.RootActive {
		t.Fatalf("obsolete attention ended work: %+v error=%v", current, err)
	}
}
