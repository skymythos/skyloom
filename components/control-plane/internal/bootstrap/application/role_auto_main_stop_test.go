package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type mainStopProofs struct {
	*autoReceiptFixture
	chat *threadMainCatalog
}

func (f mainStopProofs) WaitThreadTurnStopped(_ context.Context, owner, ws, conversation, turn string) (api.TurnStopped, error) {
	for _, detail := range []workspaceagent.ConversationDetail{f.chat.parent, f.chat.child} {
		if detail.Conversation.ID != conversation || detail.Conversation.UserID != owner || detail.Conversation.WorkspaceID != ws {
			continue
		}
		for _, value := range detail.Turns {
			if value.ID == turn {
				return api.TurnStopped{Stopped: threadExecutionTerminal(string(value.Status)), WorkspaceID: ws, ConversationID: conversation, TurnID: turn, Status: string(value.Status), RuntimeGeneration: 7}, nil
			}
		}
	}
	return api.TurnStopped{}, workspaceagent.ErrNotFound
}
func setMainStopFixture(a *roleAutoRuntime, chat *threadMainCatalog, status workspaceagent.TurnStatus, special bool) {
	chat.parent.Turns[0].Status = status
	chat.parent.Turns[0].MainInputStop = special
	chat.receipts.batches = nil
	chat.receipts.pending = false
	a.ack = mainStopProofs{autoReceiptFixture: chat.receipts, chat: chat}
}
func assertMainStopRoot(t *testing.T, a *roleAutoRuntime, id string, want collaborationrun.RootState) collaborationrun.Root {
	t.Helper()
	root, err := a.repo.GetRoot(t.Context(), id)
	if err != nil || root.State != want {
		t.Fatalf("root=%+v want=%s error=%v", root, want, err)
	}
	return root
}
func TestMainInputStopWithoutBackgroundWorkConvergesWithoutInventingDelivery(t *testing.T) {
	t.Parallel()
	for _, partial := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-output", true: "partial-output"}[partial], func(t *testing.T) {
			a, chat, _, root, _ := newThreadMainFixture(t)
			setMainStopFixture(a, chat, workspaceagent.TurnCanceled, true)
			if partial {
				chat.parent.Messages = append(chat.parent.Messages, workspaceagent.Message{ID: "partial", TurnID: root.SourceTurnID, Role: "assistant", Text: "interrupted response fragment"})
			}
			for range 2 {
				if err := a.reconcileNativeRoots(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			stopped := assertMainStopRoot(t, a, root.ID, collaborationrun.RootCancelled)
			if stopped.ActiveCount != 0 {
				t.Fatal("idle stop retained an execution slot", stopped)
			}
			if _, err := a.repo.CurrentDelivery(t.Context(), root.ID); !errors.Is(err, collaborationrun.ErrNotFound) {
				t.Fatalf("interrupted response became delivery: %v", err)
			}
		})
	}
}
func TestMainInputStopDoesNotSuppressOrdinaryCancellationOrFailure(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name   string
		status workspaceagent.TurnStatus
		flag   bool
	}{{"ordinary-cancel", workspaceagent.TurnCanceled, false}, {"failed", workspaceagent.TurnFailed, false}, {"failed-with-stop-marker", workspaceagent.TurnFailed, true}} {
		t.Run(scenario.name, func(t *testing.T) {
			a, chat, _, root, _ := newThreadMainFixture(t)
			setMainStopFixture(a, chat, scenario.status, scenario.flag)
			for range 2 {
				if err := a.reconcileNativeRoots(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			assertMainStopRoot(t, a, root.ID, collaborationrun.RootCancelled)
		})
	}
}
func TestMainInputStopPreservesThreadThroughBackgroundProgressAndDelivery(t *testing.T) {
	t.Parallel()
	a, chat, p, root, batch := newThreadMainFixture(t)
	setMainStopFixture(a, chat, workspaceagent.TurnCanceled, true)
	chat.thread.ActiveTurnCount = 1
	chat.child.Turns[0].Status = workspaceagent.TurnRunning
	execution := registerMainStopThread(t, a, chat, root)
	var err error
	for range 2 {
		if err = a.reconcileNativeRoots(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err = a.reconcileThreadExecutions(t.Context()); err != nil {
			t.Fatal(err)
		}
		assertMainStopRoot(t, a, root.ID, collaborationrun.RootActive)
		current, e := a.repo.ThreadExecution(t.Context(), execution.ID)
		if e != nil || current.State != collaborationrun.ThreadAccepted {
			t.Fatalf("accepted child reclaimed: %+v %v", current, e)
		}
	}
	finishMainStopThreadDelivery(t, a, chat, p, root, batch, execution)
}

func registerMainStopThread(t *testing.T, a *roleAutoRuntime, chat *threadMainCatalog, root collaborationrun.Root) collaborationrun.ThreadExecution {
	t.Helper()
	execution, err := a.repo.RegisterThreadExecution(t.Context(), collaborationrun.ThreadExecution{ID: "main-stop-child", RootID: root.ID, OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID, ParentConversationID: root.ConversationID, SourceTurnID: root.SourceTurnID, ConversationID: chat.child.Conversation.ID, TurnID: chat.child.Turns[0].ID, StartKey: "main-stop-child", RequestDigest: roleAutoDigest("child"), Target: collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "thread-fixture-env", Generation: 7}})
	if err != nil {
		t.Fatal(err)
	}
	execution, err = a.repo.MarkThreadExecution(t.Context(), execution.ID, execution.Revision, collaborationrun.ThreadAccepted)
	if err != nil {
		t.Fatal(err)
	}
	return execution
}

type mainStopLateAdmission struct {
	*threadMainCatalog
	beforeList func()
}

func (f *mainStopLateAdmission) ProjectOperation(ctx context.Context, p identity.Principal, q api.Request) (json.RawMessage, error) {
	if q.Operation == "project.thread.list" && f.beforeList != nil {
		f.beforeList()
		f.beforeList = nil
	}
	return f.threadMainCatalog.ProjectOperation(ctx, p, q)
}
func TestMainInputStopIdleCheckCannotCancelNewlyAdmittedThread(t *testing.T) {
	t.Parallel()
	a, chat, _, root, _ := newThreadMainFixture(t)
	setMainStopFixture(a, chat, workspaceagent.TurnCanceled, true)
	var execution collaborationrun.ThreadExecution
	a.conversations = &mainStopLateAdmission{threadMainCatalog: chat, beforeList: func() {
		execution = registerMainStopThread(t, a, chat, root)
		chat.child.Turns[0].Status = workspaceagent.TurnRunning
	}}
	for range 2 {
		if err := a.reconcileNativeRoots(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	assertMainStopRoot(t, a, root.ID, collaborationrun.RootActive)
	current, err := a.repo.ThreadExecution(t.Context(), execution.ID)
	if err != nil || current.State != collaborationrun.ThreadAccepted {
		t.Fatalf("idle check cancelled new admission: %+v %v", current, err)
	}
}

func TestMainInputStopRetainsExistingAuthorityButCannotMintFreshRoot(t *testing.T) {
	t.Parallel()
	a, chat, p, root, _ := newThreadMainFixture(t)
	setMainStopFixture(a, chat, workspaceagent.TurnCanceled, true)
	verdict, err := a.authority.CheckAuthority(t.Context(), root)
	if err != nil || !verdict.Valid || verdict.Revoked {
		t.Fatalf("existing Root authority lost: %+v %v", verdict, err)
	}
	if _, err = a.authority.ProveRoot(t.Context(), p, collaborationrun.RootProofRequest{Source: collaborationrun.SourceWebTurn, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, TurnID: root.SourceTurnID}); !errors.Is(err, collaborationrun.ErrRootAuthorityRejected) {
		t.Fatalf("stopped source minted fresh Root authority: %v", err)
	}
	chat.parent.Turns[0].MainInputStop = false
	verdict, err = a.authority.CheckAuthority(t.Context(), root)
	if err != nil || !verdict.Revoked {
		t.Fatalf("ordinary cancellation kept authority: %+v %v", verdict, err)
	}
}

func TestMainInputStopIdleCASPreservesPendingContinuation(t *testing.T) {
	t.Parallel()
	a, _, p, root, batch := newThreadMainFixture(t)
	parent, err := a.repo.Coordinator(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.repo.CompleteCoordinator(t.Context(), parent.ID); err != nil {
		t.Fatal(err)
	}
	ticket, err := a.service.RegisterThreadContinuation(t.Context(), p, root.ID, batch.ID, []collaborationrun.ThreadContinuationReceipt{{ReceiptID: batch.Receipts[0].ID, SourceTurnID: root.SourceTurnID}})
	if err != nil {
		t.Fatal(err)
	}
	current := assertMainStopRoot(t, a, root.ID, collaborationrun.RootActive)
	if err = a.repo.CancelIdleNativeRoot(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	assertMainStopRoot(t, a, root.ID, collaborationrun.RootActive)
	pending, err := a.repo.GetContinuation(t.Context(), ticket.Continuation.ID)
	if err != nil || pending.State != collaborationrun.ContinuationSubmitting || pending.Fence != ticket.Continuation.Fence {
		t.Fatalf("idle close discarded pending admission: %+v %v", pending, err)
	}
	if err = a.repo.CancelIdleNativeRoot(t.Context(), collaborationrun.Root{ID: "missing-root"}); !errors.Is(err, collaborationrun.ErrNotFound) {
		t.Fatal(err)
	}
}

func finishMainStopThreadDelivery(t *testing.T, a *roleAutoRuntime, chat *threadMainCatalog, p identity.Principal, root collaborationrun.Root, batch api.CollaborationBatch, execution collaborationrun.ThreadExecution) {
	t.Helper()
	var err error
	chat.child.Turns[0].Status = workspaceagent.TurnSucceeded
	chat.thread.ActiveTurnCount = 0
	if err = a.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	settled, err := a.repo.ThreadExecution(t.Context(), execution.ID)
	if err != nil || settled.State != collaborationrun.ThreadTerminal || settled.TerminalStatus != "succeeded" {
		t.Fatal(settled, err)
	}
	// Terminal observation can precede delivery-outbox visibility. Neither scan may
	// close the Root while this registered Thread's review receipt is still in flight.
	for range 2 {
		if err = a.reconcileNativeRoots(t.Context()); err != nil {
			t.Fatal(err)
		}
		assertMainStopRoot(t, a, root.ID, collaborationrun.RootActive)
	}
	chat.receipts.batches = []api.CollaborationBatch{batch}
	chat.receipts.pending = true
	if handled, e := a.HandleBatch(t.Context(), p, batch); e != nil || !handled || chat.starts != 1 {
		t.Fatalf("Thread delivery did not resume original Root: handled=%v starts=%d error=%v", handled, chat.starts, e)
	}
	resumed := assertMainStopRoot(t, a, root.ID, collaborationrun.RootActive)
	if resumed.ContinuationCount != 1 {
		t.Fatal("missing persisted coordination continuation", resumed)
	}
	turn := &chat.parent.Turns[len(chat.parent.Turns)-1]
	turn.Status = workspaceagent.TurnSucceeded
	chat.parent.Messages = append(chat.parent.Messages, workspaceagent.Message{ID: "verified-delivery", TurnID: turn.ID, Role: "assistant", Text: "Thread result reviewed"})
	for range 2 {
		if err = a.reconcileNativeRoots(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	assertMainStopRoot(t, a, root.ID, collaborationrun.RootCompleted)
}
