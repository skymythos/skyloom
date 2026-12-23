package application

import (
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 旧Root已停止的回执只确认接收，不启动模型；同一主会话的新Root监督必须继续可用。
func TestTerminalThreadReceiptsDrainBeforeNewRootAttention(t *testing.T) {
	t.Parallel()
	a, chat, p, old, batch := newThreadMainFixture(t)
	initial, err := a.repo.Coordinator(t.Context(), old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.repo.CompleteCoordinator(t.Context(), initial.ID); err != nil {
		t.Fatal(err)
	}
	stopped, err := a.service.CancelRoot(t.Context(), p, old.ID, "owner")
	if err != nil || stopped.State != collaborationrun.RootCancelled {
		t.Fatalf("old root=%+v error=%v", stopped, err)
	}
	batch.Receipts[0].Status = "failed"
	chat.child.Turns[0].Status = workspaceagent.TurnCanceled
	chat.receipts.batches = []api.CollaborationBatch{batch}
	if handled, err := a.HandleBatch(t.Context(), p, batch); err != nil || !handled || chat.starts != 0 || len(chat.receipts.acknowledgements) != 1 {
		t.Fatalf("terminal receipt not drained: handled=%v starts=%d acks=%+v error=%v", handled, chat.starts, chat.receipts.acknowledgements, err)
	}
	ack := chat.receipts.acknowledgements[0]
	if ack.BatchID != batch.ID || len(ack.ReceiptIDs) != 1 || ack.ReceiptIDs[0] != batch.Receipts[0].ID {
		t.Fatalf("wrong receipts acknowledged=%+v", ack)
	}
	newSource := chat.parent.Turns[0]
	newSource.ID, newSource.MessageID, newSource.CreatedAt = "new-human-source", "new-human-message", time.Now().UTC()
	message := chat.parent.Messages[0]
	message.ID, message.TurnID, message.CreatedAt = newSource.MessageID, newSource.ID, newSource.CreatedAt
	chat.parent.Turns, chat.parent.Messages = append(chat.parent.Turns, newSource), append(chat.parent.Messages, message)
	next, err := a.service.OpenRoot(t.Context(), p, collaborationrun.OpenRootRequest{Proof: collaborationrun.RootProofRequest{Source: collaborationrun.SourceWebTurn, WorkspaceID: old.WorkspaceID, ConversationID: old.ConversationID, TurnID: newSource.ID}, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: old.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.bindNativeTurn(t.Context(), p, next, newSource.ID); err != nil {
		t.Fatal(err)
	}
	chat.thread.WorkItemID, chat.thread.RequirementsRevision, chat.thread.ExecutionGeneration = "new-work", 2, 2
	chat.child.Turns[0].ID, chat.child.Turns[0].ThreadSourceTurnID, chat.child.Turns[0].Status = "new-child-turn", newSource.ID, workspaceagent.TurnRunning
	attention := batch
	attention.ID = "new-root-attention"
	attention.Receipts = append([]api.CollaborationReceipt(nil), batch.Receipts...)
	r := &attention.Receipts[0]
	r.ID, r.Status, r.SourceTurnID, r.InvocationID = "new-attention", "attention_required", newSource.ID, "new-child-turn"
	r.WorkItemID, r.RequirementsRevision, r.ExecutionGeneration = "new-work", 2, 2
	r.Attention = &api.ThreadAttention{ProgressRef: "new-progress", LastProgressAt: time.Now().Add(-time.Hour).UTC()}
	chat.receipts.batches, chat.receipts.pending = []api.CollaborationBatch{attention}, true
	a.ack = threadStoppedProofFixture{autoReceiptFixture: chat.receipts, proof: api.TurnStopped{Stopped: true, WorkspaceID: next.WorkspaceID, ConversationID: next.ConversationID, TurnID: newSource.ID, RuntimeGeneration: 7, Status: "succeeded"}}
	if handled, err := a.HandleBatch(t.Context(), p, attention); err != nil || !handled || chat.starts != 1 || len(chat.receipts.acknowledgements) != 1 {
		t.Fatalf("new attention blocked or swallowed: handled=%v starts=%d acks=%d error=%v", handled, chat.starts, len(chat.receipts.acknowledgements), err)
	}
}

// 暂停、取消中及混合来源不能被终态清理入口吞掉；必须保留原回执等待合法处理。
func TestTerminalThreadReceiptAckRejectsNonterminalAndMixedSources(t *testing.T) {
	t.Parallel()
	a, chat, p, root, batch := newThreadMainFixture(t)
	for _, scenario := range []string{"paused", "cancelling", "owner", "workspace", "conversation", "empty", "kind", "mixed"} {
		t.Run(scenario, func(t *testing.T) {
			current, receipts := root, batch
			current.State = collaborationrun.RootCancelled
			receipts.Receipts = append([]api.CollaborationReceipt(nil), batch.Receipts...)
			switch scenario {
			case "paused":
				current.State = collaborationrun.RootPaused
			case "cancelling":
				current.State = collaborationrun.RootCancelling
			case "owner":
				current.OwnerUserID = "foreign"
			case "workspace":
				current.WorkspaceID = "foreign"
			case "conversation":
				current.ConversationID = "foreign"
			case "empty":
				receipts.Receipts = nil
			case "kind":
				receipts.Receipts[0].Kind = "member"
			case "mixed":
				other := receipts.Receipts[0]
				other.SourceTurnID = "other-source"
				receipts.Receipts = append(receipts.Receipts, other)
			}
			if err := a.acknowledgeTerminalThreadBatch(t.Context(), p, receipts, current); !errors.Is(err, collaborationrun.ErrForbidden) || len(chat.receipts.acknowledgements) != 0 {
				t.Fatalf("invalid batch acknowledged: acks=%+v error=%v", chat.receipts.acknowledgements, err)
			}
		})
	}
}
