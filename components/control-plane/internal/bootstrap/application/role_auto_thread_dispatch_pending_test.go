package application

import (
	"context"
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type dispatchPendingCatalog struct {
	*threadMainCatalog
	sources   []workspaceagent.ProjectThreadDispatchSource
	readErr   error
	decisions []workspaceagent.ProjectThreadDispatchDecision
}

func (c *dispatchPendingCatalog) ListPendingProjectThreadDispatchSources(_ context.Context, p iam.Principal, workspace, project, parent string) ([]workspaceagent.ProjectThreadDispatchSource, error) {
	if p.SubjectID != c.project.UserID || workspace != c.project.WorkspaceID || project != c.project.ID || parent != c.parent.Conversation.ID {
		return nil, workspaceagent.ErrForbidden
	}
	return c.sources, c.readErr
}
func TestProjectDispatchIntentBeforeThreadPreventsPrematureRootCompletion(t *testing.T) {
	t.Parallel()
	a, chat, _, root, _ := newThreadMainFixture(t)
	chat.receipts.pending = false
	chat.receipts.batches = nil
	chat.listResponse = json.RawMessage(`[]`)
	chat.parent.Messages = append(chat.parent.Messages, workspaceagent.Message{ID: "source-reply", TurnID: root.SourceTurnID, Role: "assistant", Text: "已安排独立工作，稍后核对结果"})
	a.conversations = &dispatchPendingCatalog{threadMainCatalog: chat, sources: []workspaceagent.ProjectThreadDispatchSource{{OperationID: "pending-operation", SourceTurnID: root.SourceTurnID, Phase: "pending_capacity"}}}
	if err := a.advanceNativeMain(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	current, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.State != collaborationrun.RootActive {
		t.Fatalf("root completed before durable dispatch created a Thread: %+v err=%v", current, err)
	}
}

func TestProjectDispatchPendingSourcesFollowRootLineage(t *testing.T) {
	t.Parallel()
	a, chat, p, root, batch := newThreadMainFixture(t)
	handled, err := a.HandleBatch(t.Context(), p, batch)
	if err != nil || !handled {
		t.Fatalf("formal continuation: %v %v", handled, err)
	}
	activation, err := a.repo.Coordinator(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	catalog := &dispatchPendingCatalog{threadMainCatalog: chat}
	a.conversations = catalog
	for _, tc := range []struct {
		source, phase string
		pending       bool
	}{
		{root.SourceTurnID, "awaiting_approval", true},
		{activation.NativeTurnID, "blocked", true},
		{activation.NativeTurnID, "cancel_requested", true},
		{"unrelated-human-turn", "pending_capacity", false},
		{root.SourceTurnID, "settled", false},
		{root.SourceTurnID, "cancelled", false},
		{root.SourceTurnID, "rejected", false},
		{root.SourceTurnID, "planned", false},
	} {
		t.Run(tc.source+"/"+tc.phase, func(t *testing.T) {
			catalog.sources = []workspaceagent.ProjectThreadDispatchSource{{SourceTurnID: tc.source, Phase: tc.phase}}
			pending, err := a.pendingProjectDispatchWork(t.Context(), p, root, chat.parent.Conversation)
			if err != nil || pending != tc.pending {
				t.Fatalf("pending=%v expected=%v err=%v", pending, tc.pending, err)
			}
		})
	}
}

func (c *dispatchPendingCatalog) CancelProjectThreadDispatch(_ context.Context, _ iam.Principal, q workspaceagent.ProjectThreadDispatchDecision) (workspaceagent.ProjectThreadDispatchOperation, error) {
	c.decisions = append(c.decisions, q)
	return workspaceagent.ProjectThreadDispatchOperation{}, nil
}

func TestProjectDispatchRootStopCancelsOnlyMatchingPendingSources(t *testing.T) {
	t.Parallel()
	a, chat, p, root, _ := newThreadMainFixture(t)
	c := &dispatchPendingCatalog{threadMainCatalog: chat, sources: []workspaceagent.ProjectThreadDispatchSource{
		{OperationID: "current", WorkItemID: "work", SourceTurnID: root.SourceTurnID, Phase: "awaiting_approval", OperationRevision: 2, Revision: 4, RequestSHA256: "frozen-hash"},
		{OperationID: "unrelated", SourceTurnID: "another-human-turn", Phase: "pending_capacity"},
		{OperationID: "closed", SourceTurnID: root.SourceTurnID, Phase: "cancelled"},
		{OperationID: "stopping", SourceTurnID: root.SourceTurnID, Phase: "cancel_requested"},
	}}
	a.conversations = c
	if err := a.cancelRootProjectDispatches(t.Context(), p, root, chat.parent.Conversation); err != nil {
		t.Fatal(err)
	}
	if len(c.decisions) != 1 {
		t.Fatalf("cancelled unrelated or terminal sources: %+v", c.decisions)
	}
	q := c.decisions[0]
	if q.WorkItemID != "work" || q.OperationRevision != 2 || q.ExpectedRevision != 4 || q.RequestSHA256 != "frozen-hash" || q.ParentConversationID != root.ConversationID || q.ProjectID != chat.project.ID {
		t.Fatalf("lost frozen scope: %+v", q)
	}
}

func TestProjectDispatchOldStoppedReceiptDoesNotBlockNewRoot(t *testing.T) {
	t.Parallel()
	a, chat, p, old, batch := newThreadMainFixture(t)
	if _, _, err := a.repo.RequestStop(t.Context(), old.ID, collaborationrun.StopCancel, "old stop"); err != nil {
		t.Fatal(err)
	}
	// 保留旧停止root真实未消费的回执，但为当前独立人类目标建立新的持久root。
	activation, err := a.repo.Coordinator(t.Context(), old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.repo.CompleteCoordinator(t.Context(), activation.ID); err != nil {
		t.Fatal(err)
	}
	chat.parent.Turns = append(chat.parent.Turns, workspaceagent.Turn{ID: "new-human-source", MessageID: "new-human-message", UserID: p.SubjectID, WorkspaceID: old.WorkspaceID, ConversationID: old.ConversationID, Status: workspaceagent.TurnSucceeded})
	chat.parent.Messages = append(chat.parent.Messages, workspaceagent.Message{ID: "new-human-message", TurnID: "new-human-source", Role: "user", Text: "新的独立目标"})
	current, err := a.service.OpenRoot(t.Context(), p, collaborationrun.OpenRootRequest{Proof: collaborationrun.RootProofRequest{Source: collaborationrun.SourceWebTurn, WorkspaceID: old.WorkspaceID, ConversationID: old.ConversationID, TurnID: "new-human-source"}, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: old.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := a.ack.HasPendingCollaboration(t.Context(), p.SubjectID, old.WorkspaceID, old.ConversationID)
	if err != nil || !legacy {
		t.Fatalf("original parent-wide blocker absent: %v %v", legacy, err)
	}
	pending, err := a.pendingRootCollaboration(t.Context(), p, current, chat.parent.Conversation.ID)
	if err != nil || pending {
		t.Fatalf("old stopped receipt blocked unrelated root: %v %v", pending, err)
	}
	if err := a.bindNativeTurn(t.Context(), p, current, current.SourceTurnID); err != nil {
		t.Fatal(err)
	}
	chat.parent.Messages = append(chat.parent.Messages, workspaceagent.Message{ID: "new-answer", TurnID: current.SourceTurnID, Role: "assistant", Text: "新的独立目标已完成"})
	a.ack = threadStoppedProofFixture{autoReceiptFixture: chat.receipts, proof: api.TurnStopped{Stopped: true, WorkspaceID: current.WorkspaceID, ConversationID: current.ConversationID, TurnID: current.SourceTurnID, Status: "succeeded", RuntimeGeneration: 7}}
	if err := a.advanceNativeMain(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	closed, err := a.repo.GetRoot(t.Context(), current.ID)
	if err != nil || closed.State != collaborationrun.RootCompleted {
		t.Fatalf("unrelated old receipt kept new root open: %+v %v", closed, err)
	}
	pending, err = a.pendingRootCollaboration(t.Context(), p, old, chat.parent.Conversation.ID)
	if err != nil || !pending {
		t.Fatalf("same root receipt lost: %v %v batch=%s", pending, err, batch.ID)
	}
}

func TestProjectDispatchRootStopProofUsesPersistentRootWithoutCurrentPrincipal(t *testing.T) {
	t.Parallel()
	a, _, _, root, _ := newThreadMainFixture(t)
	scope := workspaceagent.ProjectThreadDispatchStopScope{RootID: root.ID, UserID: root.OwnerUserID, OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ProjectID: root.Project.ID, ParentConversationID: root.ConversationID}
	if err := a.AuthorizeProjectThreadDispatchStop(t.Context(), scope, root.SourceTurnID); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("active root granted stop-only capability: %v", err)
	}
	if _, _, err := a.repo.RequestStop(t.Context(), root.ID, collaborationrun.StopCancel, "owner revoked"); err != nil {
		t.Fatal(err)
	}
	// 任意当前用户授权依赖均不可用，持久停止证明仍能关闭既有意图，不授予执行权。
	a.authority.principals = nil
	if err := a.AuthorizeProjectThreadDispatchStop(t.Context(), scope, root.SourceTurnID); err != nil {
		t.Fatal(err)
	}
	if err := a.AuthorizeProjectThreadDispatchStop(t.Context(), scope, "unrelated-source"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign lineage authorized: %v", err)
	}
	scope.ProjectID = "foreign-project"
	if err := a.AuthorizeProjectThreadDispatchStop(t.Context(), scope, root.SourceTurnID); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign scope authorized: %v", err)
	}
}

func TestProjectDispatchSourceQueryFailurePreservesRootObligation(t *testing.T) {
	t.Parallel()
	a, chat, p, root, _ := newThreadMainFixture(t)
	unavailable := errors.New("dispatch scope query unavailable")
	a.conversations = &dispatchPendingCatalog{threadMainCatalog: chat, readErr: unavailable}
	if err := a.advanceNativeMain(t.Context(), root); !errors.Is(err, unavailable) {
		t.Fatalf("query failure treated as no work: %v", err)
	}
	current, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.State != collaborationrun.RootActive {
		t.Fatalf("query failure released root: %+v %v", current, err)
	}
	if err := a.cancelRootProjectDispatches(t.Context(), p, root, chat.parent.Conversation); !errors.Is(err, unavailable) {
		t.Fatalf("failed query silently claimed cancellation: %v", err)
	}
}
