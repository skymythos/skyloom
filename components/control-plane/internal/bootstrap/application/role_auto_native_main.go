package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type nativeMainConversations interface {
	GetConversation(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error)
	FindTurnAcceptance(context.Context, identity.Principal, string, string) (workspaceagent.Acceptance, error)
	SubmitCollaborationBatch(context.Context, identity.Principal, api.CollaborationBatch, string) (workspaceagent.Acceptance, error)
	CancelTurn(context.Context, identity.Principal, workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error)
}

func pForNative(root collaborationrun.Root) identity.Principal {
	return identity.Principal{SubjectID: root.OwnerUserID, WorkspaceIDs: []string{root.WorkspaceID}}
}

func (a *roleAutoRuntime) nativeTarget(ctx context.Context, p identity.Principal, root collaborationrun.Root) (context.Context, collaborationrun.ExecutionTarget, error) {
	ctx = identity.WithPrincipal(ctx, p)
	target, err := a.mainTargets.ResolveExecutionTarget(ctx, p, root.WorkspaceID, root.ConversationID)
	if err != nil {
		return ctx, collaborationrun.ExecutionTarget{}, err
	}
	value := collaborationrun.ExecutionTarget{Generation: int64(target.Generation)}
	switch target.Kind {
	case collaboration.ExecutionTargetCloud:
		value.Kind, value.ID = collaborationrun.TargetDevelopmentEnvironment, target.EnvironmentID
	case collaboration.ExecutionTargetMachine:
		value.Kind, value.ID = collaborationrun.TargetPersonalMachine, target.MachineID
	default:
		return ctx, value, collaborationrun.ErrTargetMismatch
	}
	if !target.Valid() || target.OwnerID != p.SubjectID {
		return ctx, value, collaborationrun.ErrTargetMismatch
	}
	return ctx, value, nil
}

func (a *roleAutoRuntime) bindNativeTurn(ctx context.Context, p identity.Principal, root collaborationrun.Root, turnID string) error {
	if a.mainTargets == nil {
		return nil
	}
	ctx, target, err := a.nativeTarget(ctx, p, root)
	if err != nil {
		return err
	}
	current, err := a.repo.Coordinator(ctx, root.ID)
	if err == nil && current.NativeTurnID == turnID {
		if current.Target != target {
			return collaborationrun.ErrTargetMismatch
		}
		return nil
	}
	if err != nil && !errors.Is(err, collaborationrun.ErrNotFound) {
		return err
	}
	id := "native-main-" + roleAutoDigest([]string{root.ID, turnID})[:32]
	return a.repo.BindNativeCoordinator(ctx, collaborationrun.CoordinatorActivation{ID: id, RootID: root.ID, SessionID: root.CoordinatorSessionID, InvocationID: id, Target: target, NativeTurnID: turnID})
}

// Main 的后续输入仍是 Runner 原批次；PG 只登记准入与回合定位。
func (a *roleAutoRuntime) handleNativeBatch(ctx context.Context, p identity.Principal, batch api.CollaborationBatch) (bool, error) {
	if a.mainTargets == nil {
		return false, nil
	}
	root, err := a.service.ResolveOwnerWork(ctx, p, collaborationrun.WorkRouteQuery{OwnerUserID: p.SubjectID, WorkspaceID: batch.WorkspaceID, ConversationID: batch.ConversationID})
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if root.ContractVersion != collaborationrun.ContractFusionBot {
		return false, nil
	}
	if a.reconciler != nil && len(batch.Receipts) > 0 {
		ids := make([]string, 0, len(batch.Receipts))
		for _, receipt := range batch.Receipts {
			if receipt.InvocationID != "" {
				ids = append(ids, receipt.InvocationID)
			}
		}
		a.reconciler.ObserveDelegations(ctx, root.ID, ids)
	}
	if err := a.advanceNativeMain(ctx, root); err != nil {
		return true, err
	}
	parent, err := a.repo.Coordinator(ctx, root.ID)
	if err != nil {
		return true, err
	}
	if parent.State != "terminal" && parent.ContinuationID != batch.ID {
		return true, nil
	}
	handled, err := a.gateMemberWaitBatch(ctx, p, root, batch)
	if handled || err != nil {
		return true, err
	}
	ids := make([]string, 0, len(batch.Receipts))
	for _, receipt := range batch.Receipts {
		d, err := a.repo.GetDelegation(ctx, receipt.InvocationID)
		if err != nil {
			return true, err
		}
		if d.RootID != root.ID {
			return true, collaborationrun.ErrForbidden
		}
		ids = append(ids, d.ID)
	}
	ticket, err := a.service.RegisterContinuation(ctx, p, root.ID, batch.ID, ids)
	if err != nil {
		return true, err
	}
	return a.submitNativeBatchTicket(ctx, root, batch.ID, ticket)
}

func (a *roleAutoRuntime) startNativeContinuation(ctx context.Context, _ identity.Principal, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation, fence int64) error {
	chat, ok := a.conversations.(nativeMainConversations)
	if !ok || a.ack == nil {
		return collaborationrun.ErrAuthorityDependency
	}
	ctx, p, turnID, err := a.prepareNativeContinuation(ctx, root, parent)
	if err != nil {
		return err
	}
	parent.NativeTurnID = turnID
	accepted, err := a.submitNativeContinuationBatch(ctx, p, root, parent, fence, chat)
	if err != nil {
		return err
	}
	if accepted.Turn.ID != turnID || accepted.Conversation.ID != root.ConversationID || accepted.Conversation.UserID != root.OwnerUserID {
		return collaborationrun.ErrExecutionUnverifiable
	}
	return a.repo.MarkWaitResumeAccepted(ctx, parent, accepted.Turn.ID)
}

func (a *roleAutoRuntime) reconcileNativeRoots(ctx context.Context) error {
	if a.mainTargets == nil && a.reclamation == nil {
		return nil
	}
	pass, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ids, err := a.repo.NativeRootsForReconciliation(pass, a.nativeRootCursor)
	if err != nil {
		return err
	}
	var result error
	for _, id := range ids {
		if pass.Err() != nil {
			return errors.Join(result, pass.Err())
		}
		check, stop := context.WithTimeout(pass, 2*time.Second)
		root, err := a.repo.GetRoot(check, id)
		if err == nil {
			err = a.advanceNativeMain(check, root)
		}
		stop()
		a.nativeRootCursor = id
		result = errors.Join(result, err)
	}
	if len(ids) < collaborationrun.NativeRootBatchSize {
		a.nativeRootCursor = ""
	}
	return result
}

func (a *roleAutoRuntime) advanceNativeMain(ctx context.Context, root collaborationrun.Root) error {
	parent, err := a.repo.Coordinator(ctx, root.ID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if parent.SessionID != root.CoordinatorSessionID {
		return nil
	}
	if parent.State == "queued" || parent.NativeTurnID == "" {
		return nil
	}
	if root.State == collaborationrun.RootCancelling {
		childErr := a.repo.StopChildMemberRoots(ctx, root.ID, "parent_root_stopped")
		stopErr := a.cancelStoppedRootProjectDispatches(ctx, root)
		if stopErr != nil || childErr != nil {
			return errors.Join(childErr, stopErr, a.stopNativeCoordinatorWithoutFinalizing(ctx, root, parent))
		}
		return a.reclaimNativeCoordinator(ctx, root, parent)
	}
	chat, ok := a.conversations.(nativeMainConversations)
	if !ok || a.mainTargets == nil {
		return collaborationrun.ErrAuthorityDependency
	}
	p, err := a.authority.owner(ctx, root.OwnerUserID, root.WorkspaceID)
	if err != nil {
		return err
	}
	ctx, target, err := a.nativeTarget(ctx, p, root)
	if err != nil {
		return err
	}
	if target != parent.Target {
		return collaborationrun.ErrTargetMismatch
	}
	detail, err := chat.GetConversation(ctx, p, root.WorkspaceID, root.ConversationID)
	if err != nil {
		return err
	}
	var turn *workspaceagent.Turn
	for i := range detail.Turns {
		if detail.Turns[i].ID == parent.NativeTurnID {
			turn = &detail.Turns[i]
			break
		}
	}
	if turn == nil {
		return a.recoverUnacceptedNativeCoordinator(ctx, root, parent)
	}
	if err = a.confirmObservedNativeContinuation(ctx, p, root, parent, chat); err != nil {
		return err
	}
	terminal := turn.Status == workspaceagent.TurnSucceeded || turn.Status == workspaceagent.TurnCanceled || turn.Status == workspaceagent.TurnFailed || turn.Status == workspaceagent.TurnYielded
	if !terminal {
		return nil
	}
	if turn.Status == workspaceagent.TurnYielded {
		return a.completeYieldedNativeCoordinator(ctx, root, parent, *turn)
	}
	if parent.State != "terminal" {
		if err = a.waitNativeMainStopped(ctx, root, parent, *turn); err != nil {
			return err
		}
		if err = a.repo.CompleteCoordinator(ctx, parent.ID); err != nil {
			return err
		}
	}
	if root.State != collaborationrun.RootActive {
		return nil
	}
	// 主会话专用停止只结束协调响应；已受理的 Thread 工作仍由原 Root 跟踪。
	// 普通取消及故障保持原 Root 取消语义，不用界面状态猜停止范围。
	if turn.Status != workspaceagent.TurnSucceeded && !chatbridge.MainInputStoppedTurn(*turn) {
		_, _, err = a.repo.RequestStop(ctx, root.ID, collaborationrun.StopCancel, "native_main_stopped")
		return err
	}
	pending, err := a.repo.PendingCoordinatorResults(ctx, root.ID)
	if err != nil || len(pending) > 0 {
		return err
	}
	if root.ActiveCount > 0 || root.RequirementRevision != parent.RequirementRevision {
		return nil
	}
	threadPending, err := a.pendingNativeThreadWork(ctx, p, root, detail.Conversation)
	if err != nil || threadPending {
		return err
	}
	if chatbridge.MainInputStoppedTurn(*turn) {
		// No execution, dispatch or receipt remains. Stop the idle Root without
		// recording the interrupted response fragment as a completed delivery.
		return a.repo.CancelIdleNativeRoot(ctx, root)
	}
	var output strings.Builder
	for _, message := range detail.Messages {
		if message.TurnID == turn.ID && message.Role == "assistant" {
			output.WriteString(message.Text)
		}
	}
	delivery, err := a.repo.CurrentDelivery(ctx, root.ID)
	if err != nil && !errors.Is(err, collaborationrun.ErrNotFound) {
		return err
	}
	hasDelivery := err == nil && delivery.RequirementRevision == parent.RequirementRevision && delivery.ArtifactDigest != ""
	if !hasDelivery && output.Len() == 0 {
		return nil
	}
	if err = a.repo.HandleWorkNoticesAtRevision(ctx, root.ID, parent.RequirementRevision); err != nil {
		return err
	}
	if !hasDelivery {
		_, err = a.service.RecordDelivery(ctx, p, collaborationrun.DeliveryInput{RootID: root.ID, ExpectedRequirementRevision: parent.RequirementRevision, ArtifactDigest: roleAutoDigest(output.String()), Tested: false, EvidenceNote: "Runner Main 已结束；未据模型文案声明测试通过"})
		if err != nil {
			return err
		}
	}
	_, err = a.service.FinishRoot(ctx, p, root.ID, collaborationrun.RootCompleted)
	if errors.Is(err, collaborationrun.ErrConflict) {
		return nil
	}
	return err
}

func (a *roleAutoRuntime) completeYieldedNativeCoordinator(ctx context.Context, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation, turn workspaceagent.Turn) error {
	if parent.State == "terminal" {
		return nil
	}
	if err := a.waitNativeMainStopped(ctx, root, parent, turn); err != nil {
		return err
	}
	inspector, ok := a.ack.(interface {
		GetThreadMemberWait(context.Context, string, string, string, string) (api.ThreadMemberWait, error)
	})
	if !ok {
		return collaborationrun.ErrAuthorityDependency
	}
	wait, err := inspector.GetThreadMemberWait(ctx, root.OwnerUserID, root.WorkspaceID, root.ConversationID, turn.ID)
	if err != nil {
		return err
	}
	err = a.repo.EnsureMemberRootYieldWait(ctx, collaborationrun.SettleYieldedThreadInput{
		WaitID: wait.WaitID, MemberRootID: root.ID, ActivationID: parent.ID,
		OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID,
		ConversationID: root.ConversationID, SourceTurnID: wait.ThreadSourceTurnID, TurnID: turn.ID,
		WorkItemID: wait.WorkItemID, ExecutionGeneration: wait.ExecutionGeneration,
		RequirementsRevision: wait.RequirementsRevision, InvocationIDs: wait.InvocationIDs,
	})
	if err != nil {
		return err
	}
	return a.repo.CompleteCoordinator(ctx, parent.ID)
}

func (a *roleAutoRuntime) gateMemberWaitBatch(ctx context.Context, p identity.Principal, root collaborationrun.Root, batch api.CollaborationBatch) (bool, error) {
	wait, err := a.repo.OpenMemberRootWait(ctx, root.ID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if stop, gateErr := a.preflightMemberWaitWake(ctx, p, root, wait, batch); stop || gateErr != nil {
		return true, gateErr
	}
	refs := make([]collaborationrun.WaitReceiptRef, 0, len(batch.Receipts))
	for _, r := range batch.Receipts {
		refs = append(refs, collaborationrun.WaitReceiptRef{InvocationID: r.InvocationID, Status: r.Status})
	}
	return a.repo.GateMemberWaitWake(ctx, root.ID, wait, batch.ID, refs)
}

func (a *roleAutoRuntime) preflightMemberWaitWake(ctx context.Context, p identity.Principal, root collaborationrun.Root, wait collaborationrun.ThreadMemberWait, batch api.CollaborationBatch) (bool, error) {
	if err := a.settleWaitExecutionIfPending(ctx, wait.ThreadExecutionID); err != nil {
		return true, err
	}
	if wait.ParentRootID != "" {
		if stop, err := a.checkWaitParentRoot(ctx, root, wait); stop || err != nil {
			return true, err
		}
	}
	if wait.WorkItemID != "" {
		return a.checkWaitWorkVersion(ctx, p, root, wait, batch)
	}
	return false, nil
}

func (a *roleAutoRuntime) settleWaitExecutionIfPending(ctx context.Context, execID string) error {
	if execID == "" {
		return nil
	}
	exec, err := a.repo.ThreadExecution(ctx, execID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if exec.State == collaborationrun.ThreadTerminal {
		return nil
	}
	return a.advanceThreadExecution(ctx, exec)
}

func (a *roleAutoRuntime) checkWaitParentRoot(ctx context.Context, memberRoot collaborationrun.Root, wait collaborationrun.ThreadMemberWait) (bool, error) {
	parentRoot, err := a.repo.GetRoot(ctx, wait.ParentRootID)
	if err != nil {
		return true, err
	}
	if parentRoot.State != collaborationrun.RootActive {
		_, _, stopErr := a.repo.RequestStop(ctx, memberRoot.ID, collaborationrun.StopCancel, "parent_root_stopped")
		return true, stopErr
	}
	verdict, err := a.authority.CheckAuthority(ctx, parentRoot)
	if err != nil {
		return true, err
	}
	if !verdict.Valid {
		_, _, stopErr := a.repo.RequestStop(ctx, memberRoot.ID, collaborationrun.StopRevoke, "parent_authority_revoked")
		return true, stopErr
	}
	return false, nil
}

func (a *roleAutoRuntime) checkWaitWorkVersion(ctx context.Context, p identity.Principal, root collaborationrun.Root, wait collaborationrun.ThreadMemberWait, batch api.CollaborationBatch) (bool, error) {
	chat, ok := a.conversations.(threadMainConversations)
	if !ok {
		return false, nil
	}
	detail, err := chat.GetConversation(ctx, p, root.WorkspaceID, root.ConversationID)
	if err != nil {
		return true, err
	}
	if detail.Conversation.ProjectID == "" {
		return false, nil
	}
	raw, err := chat.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.get", WorkspaceID: root.WorkspaceID, ProjectID: detail.Conversation.ProjectID, ConversationID: root.ConversationID})
	if err != nil {
		return true, err
	}
	var thread api.Thread
	if json.Unmarshal(raw, &thread) != nil {
		return true, collaborationrun.ErrExecutionUnverifiable
	}
	if thread.WorkItemID == wait.WorkItemID && thread.ExecutionGeneration == wait.ExecutionGeneration && thread.RequirementsRevision == wait.RequirementsRevision {
		return false, nil
	}
	return true, a.acknowledgeSupersededWait(ctx, p, wait, batch)
}

func (a *roleAutoRuntime) acknowledgeSupersededWait(ctx context.Context, p identity.Principal, wait collaborationrun.ThreadMemberWait, batch api.CollaborationBatch) error {
	if err := a.repo.CancelThreadWaitByID(ctx, wait.WaitID, "work_version_superseded"); err != nil {
		return err
	}
	ids := make([]string, 0, len(batch.Receipts))
	for _, r := range batch.Receipts {
		ids = append(ids, r.ID)
	}
	return a.ack.AcknowledgeCollaboration(ctx, p.SubjectID, batch.WorkspaceID, batch.ConversationID, api.CollaborationAcknowledgement{BatchID: batch.ID, ReceiverID: "wait-superseded-" + wait.WaitID, ReceiptIDs: ids})
}
