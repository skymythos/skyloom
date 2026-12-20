package application

import (
	"context"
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
	return nil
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
		// root关闭后不能留下可继续准入的派发意图；清理错误也不能阻止真实运行中的Main收到取消。
		stopErr := a.cancelStoppedRootProjectDispatches(ctx, root)
		if stopErr != nil {
			return errors.Join(stopErr, a.stopNativeCoordinatorWithoutFinalizing(ctx, root, parent))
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
	terminal := turn.Status == workspaceagent.TurnSucceeded || turn.Status == workspaceagent.TurnCanceled || turn.Status == workspaceagent.TurnFailed
	if !terminal {
		return nil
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
