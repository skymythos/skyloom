package application

import (
	"context"
	"encoding/json"
	"errors"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *roleAutoRuntime) pendingNativeThreadWork(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent workspaceagent.Conversation) (bool, error) {
	if parent.ProjectID == "" || parent.ThreadID != "" {
		return false, nil
	}
	waiting, err := a.repo.HasOpenThreadMemberWaits(ctx, root.ID)
	if err != nil || waiting {
		return waiting, err
	}
	chat, ok := a.conversations.(threadMainConversations)
	if !ok || a.ack == nil {
		return false, collaborationrun.ErrAuthorityDependency
	}
	pending, err := a.pendingProjectDispatchWork(ctx, p, root, parent)
	if err != nil || pending {
		return pending, err
	}
	pending, err = a.pendingRootCollaboration(ctx, p, root, parent.ID)
	if err != nil || pending {
		return pending, err
	}
	return a.pendingProjectWorkThreads(ctx, p, root, parent, chat)
}

func (a *roleAutoRuntime) pendingProjectWorkThreads(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent workspaceagent.Conversation, chat threadMainConversations) (bool, error) {
	raw, err := chat.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.list", WorkspaceID: root.WorkspaceID, ProjectID: parent.ProjectID})
	if err != nil {
		return false, err
	}
	var threads []api.Thread
	if json.Unmarshal(raw, &threads) != nil {
		return false, collaborationrun.ErrExecutionUnverifiable
	}
	for _, thread := range threads {
		if !validPendingProjectThread(thread, parent, root.WorkspaceID) {
			return false, collaborationrun.ErrForbidden
		}
		if thread.ActiveTurnCount == 0 {
			continue
		}
		child, err := chat.GetConversation(ctx, p, root.WorkspaceID, thread.ID)
		if err != nil {
			return false, err
		}
		pending, err := a.threadWorkRunning(ctx, p, root, child)
		if err != nil || pending {
			return pending, err
		}
	}
	return false, nil
}

func validPendingProjectThread(thread api.Thread, parent workspaceagent.Conversation, workspace string) bool {
	return thread.ParentConversationID == parent.ID && thread.ProjectID == parent.ProjectID && thread.WorkspaceID == workspace
}

func (a *roleAutoRuntime) threadWorkRunning(ctx context.Context, p identity.Principal, root collaborationrun.Root, child workspaceagent.ConversationDetail) (bool, error) {
	for _, turn := range child.Turns {
		if turn.ThreadSourceTurnID == "" || (turn.Status != workspaceagent.TurnRunning && turn.Status != workspaceagent.TurnQueued) {
			continue
		}
		source, err := a.repo.ThreadSourceRoot(ctx, p.SubjectID, root.WorkspaceID, root.ConversationID, turn.ThreadSourceTurnID)
		if errors.Is(err, collaborationrun.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if source.ID == root.ID {
			return true, nil
		}
	}
	return false, nil
}

type projectDispatchSourceReader interface {
	ListPendingProjectThreadDispatchSources(context.Context, identity.Principal, string, string, string) ([]workspaceagent.ProjectThreadDispatchSource, error)
}

func (a *roleAutoRuntime) rootProjectDispatchSources(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent workspaceagent.Conversation) ([]workspaceagent.ProjectThreadDispatchSource, error) {
	reader, ok := a.conversations.(projectDispatchSourceReader)
	if !ok {
		return nil, nil
	}
	sources, err := reader.ListPendingProjectThreadDispatchSources(ctx, p, root.WorkspaceID, parent.ProjectID, parent.ID)
	if err != nil {
		return nil, err
	}
	related := []workspaceagent.ProjectThreadDispatchSource{}
	for _, source := range sources {
		if !source.Pending() {
			continue
		}
		owner, err := a.repo.ThreadSourceRoot(ctx, p.SubjectID, root.WorkspaceID, parent.ID, source.SourceTurnID)
		if errors.Is(err, collaborationrun.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if owner.ID == root.ID {
			related = append(related, source)
		}
	}
	return related, nil
}
func (a *roleAutoRuntime) pendingProjectDispatchWork(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent workspaceagent.Conversation) (bool, error) {
	sources, err := a.rootProjectDispatchSources(ctx, p, root, parent)
	return len(sources) > 0, err
}

// cancelRootProjectDispatches 在root停止时先关闭对应来源的后续派发；已受理的停止确认仍由dispatcher完成。
func (a *roleAutoRuntime) cancelRootProjectDispatches(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent workspaceagent.Conversation) error {
	sources, err := a.rootProjectDispatchSources(ctx, p, root, parent)
	if err != nil {
		return err
	}
	canceller, ok := a.conversations.(interface {
		CancelProjectThreadDispatch(context.Context, identity.Principal, workspaceagent.ProjectThreadDispatchDecision) (workspaceagent.ProjectThreadDispatchOperation, error)
	})
	if !ok && len(sources) > 0 {
		return collaborationrun.ErrAuthorityDependency
	}
	var result error
	for _, source := range sources {
		// 已登记的取消交给dispatcher确认停止，不用新CAS版本重放同一取消命令。
		if source.Phase == "cancel_requested" {
			continue
		}
		_, err = canceller.CancelProjectThreadDispatch(ctx, p, workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: root.WorkspaceID, ProjectID: parent.ProjectID, ParentConversationID: parent.ID, WorkItemID: source.WorkItemID, OperationRevision: source.OperationRevision, ExpectedRevision: source.Revision, RequestSHA256: source.RequestSHA256, RequestID: "root-stop-" + root.ID + "-" + source.OperationID})
		result = errors.Join(result, err)
	}
	return result
}

func (a *roleAutoRuntime) cancelStoppedRootProjectDispatches(ctx context.Context, root collaborationrun.Root) error {
	if root.Project.Authority != collaborationrun.ProjectExecution {
		return nil
	}
	canceller, ok := a.conversations.(interface {
		CancelStoppedRootProjectThreadDispatches(context.Context, workspaceagent.ProjectThreadDispatchStopScope, workspaceagent.ProjectThreadDispatchStopAuthority) error
	})
	if !ok {
		return nil
	}
	return canceller.CancelStoppedRootProjectThreadDispatches(ctx, workspaceagent.ProjectThreadDispatchStopScope{RootID: root.ID, UserID: root.OwnerUserID, OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ProjectID: root.Project.ID, ParentConversationID: root.ConversationID}, a)
}

// AuthorizeProjectThreadDispatchStop 只承认持久停止root及其source lineage；不读取/恢复用户执行权限。
func (a *roleAutoRuntime) AuthorizeProjectThreadDispatchStop(ctx context.Context, scope workspaceagent.ProjectThreadDispatchStopScope, source string) error {
	root, err := a.repo.GetRoot(ctx, scope.RootID)
	if err != nil {
		return err
	}
	if root.State != collaborationrun.RootCancelling && root.State != collaborationrun.RootCancelled && root.State != collaborationrun.RootFailed && root.State != collaborationrun.RootExpired {
		return workspaceagent.ErrForbidden
	}
	if !dispatchStopRootMatches(root, scope) {
		return workspaceagent.ErrForbidden
	}
	owner, err := a.repo.ThreadSourceRoot(ctx, scope.UserID, scope.WorkspaceID, scope.ParentConversationID, source)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return workspaceagent.ErrNotFound
	}
	if err != nil {
		return err
	}
	if owner.ID != root.ID {
		return workspaceagent.ErrNotFound
	}
	return nil
}

func (a *roleAutoRuntime) pendingRootCollaboration(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent string) (bool, error) {
	batches, err := a.ack.PendingCollaboration(ctx, p.SubjectID)
	if err != nil {
		return false, err
	}
	for _, batch := range batches {
		if batch.WorkspaceID != root.WorkspaceID || batch.ConversationID != parent {
			continue
		}
		pending, err := a.pendingRootBatch(ctx, p, root, parent, batch)
		if err != nil || pending {
			return pending, err
		}

	}
	return false, nil
}

// 持久outbox关闭失败时仍停止真实Main，但保留协调器义务供后续恢复，避免root提前终态漏掉意图。
func (a *roleAutoRuntime) stopNativeCoordinatorWithoutFinalizing(ctx context.Context, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation) error {
	if parent.State == "terminal" {
		return nil
	}
	if a.reclamation == nil {
		return collaborationrun.ErrAuthorityDependency
	}
	ref, err := registeredCoordinatorTurn(root, parent)
	if err != nil {
		return err
	}
	turn, err := a.reclamation.InspectRegisteredTurn(ctx, ref)
	if err != nil {
		return err
	}
	if turn.Status == "queued" || turn.Status == "running" {
		return a.reclamation.CancelRegisteredTurn(ctx, ref, turn.Revision)
	}
	return a.waitReclaimedTurn(ctx, ref, turn.Status)
}

func dispatchStopRootMatches(root collaborationrun.Root, scope workspaceagent.ProjectThreadDispatchStopScope) bool {
	return root.OwnerUserID == scope.UserID && root.OrganizationID == scope.OrganizationID && root.WorkspaceID == scope.WorkspaceID && root.ConversationID == scope.ParentConversationID && root.Project.Authority == collaborationrun.ProjectExecution && root.Project.ID == scope.ProjectID
}
func (a *roleAutoRuntime) pendingRootBatch(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent string, batch api.CollaborationBatch) (bool, error) {
	for _, receipt := range batch.Receipts {
		owner, err := a.repo.ThreadSourceRoot(ctx, p.SubjectID, root.WorkspaceID, parent, receipt.SourceTurnID)
		if errors.Is(err, collaborationrun.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if owner.ID == root.ID {
			return true, nil
		}
	}
	return false, nil
}
