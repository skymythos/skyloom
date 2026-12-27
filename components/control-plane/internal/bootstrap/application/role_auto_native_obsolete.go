package application

import (
	"context"
	"errors"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// prepareNativeContinuation 固定当前授权环境与原激活身份，只登记意图，不启动模型。
func (a *roleAutoRuntime) prepareNativeContinuation(ctx context.Context, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation) (context.Context, identity.Principal, string, error) {
	p, err := a.authority.owner(ctx, root.OwnerUserID, root.WorkspaceID)
	if err != nil {
		return ctx, p, "", err
	}
	ctx, target, err := a.nativeTarget(ctx, p, root)
	if err != nil {
		return ctx, p, "", err
	}
	if target != parent.Target {
		return ctx, p, "", collaborationrun.ErrTargetMismatch
	}
	turnID := workspaceagent.StableTurnID(p.SubjectID, root.WorkspaceID, parent.InvocationID, workspaceagent.ConversationTypeAgentSession)
	if err = a.repo.BindNativeContinuation(ctx, parent.ID, turnID); err != nil {
		return ctx, p, "", err
	}
	if parent.State == "queued" {
		if _, err = a.repo.BeginCoordinator(ctx, parent.ID); err != nil {
			return ctx, p, "", err
		}
	}
	if err = a.repo.ReserveWaitResumeSlot(ctx, root, parent, turnID); err != nil {
		return ctx, p, "", err
	}
	return ctx, p, turnID, nil
}

func (a *roleAutoRuntime) submitNativeContinuationBatch(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation, fence int64, chat nativeMainConversations) (workspaceagent.Acceptance, error) {
	accepted, err := chat.FindTurnAcceptance(ctx, p, root.WorkspaceID, parent.InvocationID)
	if !errors.Is(err, workspaceagent.ErrNotFound) {
		return accepted, err
	}
	batches, err := a.ack.PendingCollaboration(ctx, p.SubjectID)
	if err != nil {
		return accepted, err
	}
	for _, batch := range batches {
		if sameNativeBatch(root, parent.ContinuationID, batch) {
			accepted, err = chat.SubmitCollaborationBatch(ctx, p, batch, parent.InvocationID)
			if !errors.Is(err, workspaceagent.ErrConflict) {
				return accepted, err
			}
			break
		}
	}
	return a.suppressObsoleteNativeBatch(ctx, p, root, parent, fence, chat)
}

// suppressObsoleteNativeBatch 只收敛 Runner 已撤销且明确未受理的批次。
// Pending 空页可能只是主会话忙，必须结合 HasPending；已受理但响应丢失则返回真实受理结果。
// 权威批次已失效后，迟到 Submit 会在 Runner 的 consumeCollaborationBatch 事务内被拒绝，
// 因此最后一次 NotFound 才能用作未执行证据；网络错误不提供这个保证。
func (a *roleAutoRuntime) suppressObsoleteNativeBatch(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation, fence int64, chat nativeMainConversations) (workspaceagent.Acceptance, error) {
	accepted, err := chat.FindTurnAcceptance(ctx, p, root.WorkspaceID, parent.InvocationID)
	if !errors.Is(err, workspaceagent.ErrNotFound) {
		return accepted, err
	}
	obsolete, err := a.nativeBatchObsolete(ctx, p, root, parent.ContinuationID)
	if err != nil {
		return accepted, err
	}
	if !obsolete {
		return accepted, collaborationrun.ErrExecutionUnverifiable
	}
	accepted, err = chat.FindTurnAcceptance(ctx, p, root.WorkspaceID, parent.InvocationID)
	if !errors.Is(err, workspaceagent.ErrNotFound) {
		return accepted, err
	}
	if err = a.repo.SuppressUnacceptedNativeContinuation(ctx, parent, fence); err != nil {
		return accepted, err
	}
	if cancelErr := a.repo.CancelWaitForContinuation(ctx, parent.ContinuationID, "continuation_suppressed"); cancelErr != nil {
		return accepted, cancelErr
	}
	return accepted, collaborationrun.ErrExecutionUnverifiable
}

func sameNativeBatch(root collaborationrun.Root, id string, batch api.CollaborationBatch) bool {
	return batch.ID == id && batch.WorkspaceID == root.WorkspaceID && batch.ConversationID == root.ConversationID
}

func (a *roleAutoRuntime) nativeBatchObsolete(ctx context.Context, p identity.Principal, root collaborationrun.Root, id string) (bool, error) {
	batches, err := a.ack.PendingCollaboration(ctx, p.SubjectID)
	if err != nil {
		return false, err
	}
	replacement := false
	for _, batch := range batches {
		if sameNativeBatch(root, id, batch) {
			return false, nil
		}
		if batch.WorkspaceID == root.WorkspaceID && batch.ConversationID == root.ConversationID {
			replacement = true
		}
	}
	if replacement {
		return true, nil
	}
	pending, err := a.ack.HasPendingCollaboration(ctx, p.SubjectID, root.WorkspaceID, root.ConversationID)
	return !pending, err
}

// obsoleteNativeCoordinator 允许后续真实回执越过已收敛的未启动续轮。
// NativeTurnID 保留审计；仅 terminal + suppressed + 无已提交引用可以跳过缺失 Turn。
func (a *roleAutoRuntime) obsoleteNativeCoordinator(ctx context.Context, parent collaborationrun.CoordinatorActivation) error {
	if parent.State != "terminal" || parent.ContinuationID == "" {
		return collaborationrun.ErrExecutionUnverifiable
	}
	continuation, err := a.repo.GetContinuation(ctx, parent.ContinuationID)
	if err != nil {
		return err
	}
	if continuation.State != collaborationrun.ContinuationSuppressed || continuation.TurnRef != "" {
		return collaborationrun.ErrExecutionUnverifiable
	}
	return nil
}

// recoverUnacceptedNativeCoordinator 只重放已登记续轮的稳定身份，不把查无 Turn 当作未执行证明。
// 活跃 Root、当前 fence/租约及原执行目标均由原准入链复验；网络未知仍保留 submitting。
func (a *roleAutoRuntime) recoverUnacceptedNativeCoordinator(ctx context.Context, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation) error {
	if parent.State == "terminal" {
		return a.obsoleteNativeCoordinator(ctx, parent)
	}
	if parent.ContinuationID == "" || parent.NativeTurnID == "" {
		return collaborationrun.ErrExecutionUnverifiable
	}
	continuation, err := a.repo.GetContinuation(ctx, parent.ContinuationID)
	if err != nil {
		return err
	}
	if continuation.RootID != root.ID || continuation.State != collaborationrun.ContinuationSubmitting || continuation.TurnRef != "" {
		return collaborationrun.ErrExecutionUnverifiable
	}
	permit, err := a.repo.ContinuationPermit(ctx, continuation.ID, continuation.Fence)
	if err != nil {
		return err
	}
	accepted, err := a.SubmitContinuation(ctx, collaborationrun.ContinuationIntent{Permit: permit, ID: continuation.ID, RootID: root.ID, OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID})
	if err != nil {
		return err
	}
	return a.service.ConfirmContinuation(ctx, continuation.ID, permit.Fence, accepted)
}

type registeredContinuationRevoker interface {
	RevokeRegisteredContinuation(context.Context, conversationworkspace.RegisteredTurn, []string) error
}

// cancelUnacceptedNativeCoordinator 用 Runner 的精确批次确认关闭准入；查无 Turn 本身不是证明。
// ACK 与原 accept 在同一 SQLite 事务竞争；若执行已受理、会话忙或响应未知，保留取消义务继续核查。
func (a *roleAutoRuntime) cancelUnacceptedNativeCoordinator(ctx context.Context, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation, ref conversationworkspace.RegisteredTurn) error {
	revoker, ok := a.reclamation.(registeredContinuationRevoker)
	if !ok || parent.ContinuationID == "" {
		return collaborationrun.ErrAuthorityDependency
	}
	ids, err := a.repo.NativeContinuationReceiptIDs(ctx, root.ID, parent.ContinuationID)
	if err != nil {
		return err
	}
	if err = revoker.RevokeRegisteredContinuation(ctx, ref, ids); err != nil {
		return err
	}
	if _, err = a.reclamation.InspectRegisteredTurn(ctx, ref); !errors.Is(err, conversationworkspace.ErrNotFound) {
		if err == nil {
			return collaborationrun.ErrExecutionUnverifiable
		}
		return err
	}
	if err = a.repo.CancelUnacceptedNativeContinuation(ctx, parent); err != nil {
		return err
	}
	return a.repo.CancelWaitForContinuation(ctx, parent.ContinuationID, "root_stopped")
}

// confirmObservedNativeContinuation 以原幂等身份找回已受理但丢响应的续轮，不再次提交模型执行。
// 已观察到 Turn 仍须核对受理身份、Root 与当前 fence；租约失效交原恢复器重新领取。
func (a *roleAutoRuntime) confirmObservedNativeContinuation(ctx context.Context, p identity.Principal, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation, chat nativeMainConversations) error {
	if parent.ContinuationID == "" || root.State != collaborationrun.RootActive {
		return nil
	}
	continuation, err := a.repo.GetContinuation(ctx, parent.ContinuationID)
	if err != nil {
		return err
	}
	if continuation.RootID != root.ID {
		return collaborationrun.ErrExecutionUnverifiable
	}
	if continuation.State == collaborationrun.ContinuationSubmitted && continuation.TurnRef == parent.InvocationID {
		return nil
	}
	permit, err := a.repo.ContinuationPermit(ctx, continuation.ID, continuation.Fence)
	if err != nil {
		return err
	}
	accepted, err := chat.FindTurnAcceptance(ctx, p, root.WorkspaceID, parent.InvocationID)
	if err != nil {
		return err
	}
	if !nativeContinuationAcceptanceMatches(accepted, root, parent) {
		return collaborationrun.ErrExecutionUnverifiable
	}
	if err = a.repo.MarkWaitResumeAccepted(ctx, parent, accepted.Turn.ID); err != nil {
		return err
	}
	return a.service.ConfirmContinuation(ctx, continuation.ID, permit.Fence, parent.InvocationID)
}

func nativeContinuationAcceptanceMatches(accepted workspaceagent.Acceptance, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation) bool {
	return accepted.Turn.ID == parent.NativeTurnID && accepted.Conversation.ID == root.ConversationID && accepted.Conversation.WorkspaceID == root.WorkspaceID && accepted.Conversation.UserID == root.OwnerUserID
}
