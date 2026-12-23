package application

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type nativeAdmissionFault struct {
	*threadMainCatalog
	findErrorAt    int
	finds          int
	acceptThenFail bool
	rejectObsolete bool
}

func (f *nativeAdmissionFault) FindTurnAcceptance(ctx context.Context, p identity.Principal, workspace, key string) (workspaceagent.Acceptance, error) {
	f.finds++
	if f.finds == f.findErrorAt {
		return workspaceagent.Acceptance{}, context.DeadlineExceeded
	}
	return f.threadMainCatalog.FindTurnAcceptance(ctx, p, workspace, key)
}

func (f *nativeAdmissionFault) SubmitCollaborationBatch(ctx context.Context, p identity.Principal, batch api.CollaborationBatch, key string) (workspaceagent.Acceptance, error) {
	if f.rejectObsolete {
		f.receipts.batches, f.receipts.pending = nil, false
		return workspaceagent.Acceptance{}, workspaceagent.ErrConflict
	}
	accepted, err := f.threadMainCatalog.SubmitCollaborationBatch(ctx, p, batch, key)
	if err == nil && f.acceptThenFail {
		return workspaceagent.Acceptance{}, context.DeadlineExceeded
	}
	return accepted, err
}

// Pending 空页可能只是父会话忙；网络未知也不构成未执行证据。
func TestNativeObsoleteRecoveryKeepsBusyAndUnknownAdmissions(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"busy", "initial-lookup-unknown", "final-lookup-unknown"} {
		t.Run(scenario, func(t *testing.T) {
			a, chat, p, root, batch := newThreadMainFixture(t)
			ack := &disappearingThreadBatch{threadStoppedProofFixture: a.ack.(threadStoppedProofFixture), busy: scenario == "busy"}
			a.ack = ack
			fault := &nativeAdmissionFault{threadMainCatalog: chat}
			if scenario == "initial-lookup-unknown" {
				fault.findErrorAt = 1
			}
			if scenario == "final-lookup-unknown" {
				fault.findErrorAt = 3
			}
			a.conversations = fault
			if _, err := a.HandleBatch(t.Context(), p, batch); err == nil {
				t.Fatal("unknown/busy admission was treated as settled")
			}
			activation, err := a.repo.Coordinator(t.Context(), root.ID)
			if err != nil || activation.State == "terminal" || chat.starts != 0 {
				t.Fatalf("unknown admission discarded: %+v starts=%d error=%v", activation, chat.starts, err)
			}
			continuation, err := a.repo.GetContinuation(t.Context(), batch.ID)
			if err != nil || continuation.State != collaborationrun.ContinuationSubmitting || continuation.Fence != 1 {
				t.Fatalf("unknown continuation=%+v error=%v", continuation, err)
			}
		})
	}
}

// 受理响应丢失后按原稳定身份找回真实 Turn，不能删除已执行意图或再次启动。
func TestNativeObsoleteRecoveryPreservesAcceptedLostResponse(t *testing.T) {
	t.Parallel()
	a, chat, p, root, batch := newThreadMainFixture(t)
	fault := &nativeAdmissionFault{threadMainCatalog: chat, acceptThenFail: true}
	a.conversations = fault
	if _, err := a.HandleBatch(t.Context(), p, batch); !errors.Is(err, context.DeadlineExceeded) || chat.starts != 1 {
		t.Fatalf("lost response=%v starts=%d", err, chat.starts)
	}
	activation, err := a.repo.Coordinator(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.startNativeContinuation(t.Context(), p, root, activation, 1); err != nil || chat.starts != 1 {
		t.Fatalf("lost response replayed or lost accepted execution: starts=%d error=%v", chat.starts, err)
	}
	continuation, err := a.repo.GetContinuation(t.Context(), batch.ID)
	if err != nil || continuation.State != collaborationrun.ContinuationSubmitting {
		t.Fatalf("accepted execution was suppressed: %+v error=%v", continuation, err)
	}
}

// 批次在 Pending 与 Accept 之间失效，Runner 的拒绝也需要收敛同一未启动意图。
func TestNativeObsoleteRecoveryHandlesConflictAtAcceptance(t *testing.T) {
	t.Parallel()
	a, chat, p, root, batch := newThreadMainFixture(t)
	a.conversations = &nativeAdmissionFault{threadMainCatalog: chat, rejectObsolete: true}
	if _, err := a.HandleBatch(t.Context(), p, batch); !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) || chat.starts != 0 {
		t.Fatalf("obsolete acceptance=%v starts=%d", err, chat.starts)
	}
	activation, err := a.repo.Coordinator(t.Context(), root.ID)
	if err != nil || activation.State != "terminal" {
		t.Fatalf("rejected obsolete activation=%+v error=%v", activation, err)
	}
}

// 源批次仍存在时绝不能撤销；其他会话的批次也不能作为当前会话已失效的证据。
func TestNativeObsoleteSnapshotDistinguishesCurrentReplacementAndBusy(t *testing.T) {
	t.Parallel()
	a, chat, p, root, batch := newThreadMainFixture(t)
	if obsolete, err := a.nativeBatchObsolete(t.Context(), p, root, batch.ID); err != nil || obsolete {
		t.Fatalf("current batch was obsolete=%v error=%v", obsolete, err)
	}
	replacement := batch
	replacement.ID = "replacement"
	replacement.ConversationID = "different-conversation"
	chat.receipts.batches = []api.CollaborationBatch{replacement}
	if obsolete, err := a.nativeBatchObsolete(t.Context(), p, root, batch.ID); err != nil || obsolete {
		t.Fatalf("foreign replacement bypassed pending protection: obsolete=%v error=%v", obsolete, err)
	}
	replacement.ConversationID = root.ConversationID
	chat.receipts.batches = []api.CollaborationBatch{replacement}
	if obsolete, err := a.nativeBatchObsolete(t.Context(), p, root, batch.ID); err != nil || !obsolete {
		t.Fatalf("authoritative replacement not recognized: obsolete=%v error=%v", obsolete, err)
	}
	chat.receipts.err = context.DeadlineExceeded
	if obsolete, err := a.nativeBatchObsolete(t.Context(), p, root, batch.ID); !errors.Is(err, context.DeadlineExceeded) || obsolete {
		t.Fatalf("failed read became proof: obsolete=%v error=%v", obsolete, err)
	}
}
