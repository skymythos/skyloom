package application

import (
	"context"
	"errors"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *roleAutoRuntime) AdmitThreadWork(ctx context.Context, q workspaceagent.AcceptRequest, source, key string) (context.Context, workspaceagent.ThreadWorkReceipt, error) {
	var ticket workspaceagent.ThreadWorkReceipt
	if !validThreadWorkRequest(q) {
		return ctx, ticket, collaborationrun.ErrForbidden
	}
	root, err := a.repo.ThreadSourceRoot(ctx, q.Conversation.UserID, q.Conversation.WorkspaceID, q.Conversation.ParentConversationID, source)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return ctx, ticket, nil
	}
	if err != nil {
		return ctx, ticket, err
	}
	target, err := a.threadWorkTarget(ctx, root, source)
	if err != nil {
		return ctx, ticket, err
	}
	ctx, err = threadExecutionContext(ctx, root.OwnerUserID, target)
	if err != nil {
		return ctx, ticket, err
	}
	exec := collaborationrun.ThreadExecution{
		ID: "thread-exec-" + roleAutoDigest([]string{q.Conversation.UserID, q.Conversation.WorkspaceID, key})[:40], RootID: root.ID,
		OwnerUserID: q.Conversation.UserID, WorkspaceID: q.Conversation.WorkspaceID, ParentConversationID: q.Conversation.ParentConversationID, SourceTurnID: source,
		ConversationID: q.Conversation.ID, TurnID: q.Turn.ID, StartKey: key, Target: target, RequestDigest: roleAutoDigest([]any{q.Turn.RequestSHA256, q.Turn.Model, q.Conversation.RuntimeID, source}),
	}
	if binding, ok := workspaceagent.ThreadWorkBindingFromContext(ctx); ok && binding.ExecutionGeneration > 0 && binding.RequirementsRevision > 0 {
		exec.WorkItemID = binding.WorkItemID
		exec.ExecutionGeneration = binding.ExecutionGeneration
		exec.RequirementsRevision = binding.RequirementsRevision
	}
	value, err := a.repo.RegisterThreadExecution(ctx, exec)
	if err != nil {
		return ctx, ticket, err
	}
	if value.State == collaborationrun.ThreadTerminal || value.State == collaborationrun.ThreadCancelRequested {
		return ctx, ticket, collaborationrun.ErrRootNotActive
	}
	return ctx, workspaceagent.ThreadWorkReceipt{ID: value.ID, Revision: value.Revision}, nil
}

func (a *roleAutoRuntime) threadWorkTarget(ctx context.Context, root collaborationrun.Root, source string) (collaborationrun.ExecutionTarget, error) {
	verdict, err := a.authority.CheckAuthority(ctx, root)
	if err != nil {
		return collaborationrun.ExecutionTarget{}, err
	}
	if !verdict.Valid || verdict.Revoked {
		return collaborationrun.ExecutionTarget{}, collaborationrun.ErrForbidden
	}
	return a.repo.ThreadSourceTarget(ctx, root.ID, source)
}

func validThreadWorkRequest(q workspaceagent.AcceptRequest) bool {
	return q.Conversation.ThreadID == q.Conversation.ID && q.Conversation.ParentConversationID != "" && q.Conversation.UserID == q.Turn.UserID && q.Conversation.WorkspaceID == q.Turn.WorkspaceID && q.Conversation.ID == q.Turn.ConversationID
}

func threadExecutionContext(ctx context.Context, owner string, target collaborationrun.ExecutionTarget) (context.Context, error) {
	pinned, err := autoExecutionTarget(owner, target)
	if err != nil {
		return ctx, err
	}
	ctx = collaboration.WithPinnedExecutionTarget(ctx, pinned)
	ctx = executionenvironment.WithMachine(ctx, pinned.MachineID)
	return executionenvironment.WithRuntimeConstraint(ctx, executionenvironment.RuntimeConstraint{OwnerID: owner, Kind: string(pinned.Kind), EnvironmentID: pinned.EnvironmentID, MachineID: pinned.MachineID, Generation: pinned.Generation}), nil
}

func (a *roleAutoRuntime) RecordThreadWorkAcceptance(ctx context.Context, ticket workspaceagent.ThreadWorkReceipt, accepted workspaceagent.Acceptance, callErr error) error {
	state := collaborationrun.ThreadUnknown
	value, err := a.repo.ThreadExecution(ctx, ticket.ID)
	if err != nil {
		return err
	}
	if callErr == nil {
		if !matchesThreadWorkAcceptance(value, accepted) {
			_, err = a.repo.MarkThreadExecution(ctx, value.ID, ticket.Revision, state)
			return errors.Join(collaborationrun.ErrExecutionUnverifiable, err)
		}
		state = collaborationrun.ThreadAccepted
	}
	_, err = a.repo.MarkThreadExecution(ctx, value.ID, ticket.Revision, state)
	return err
}

func matchesThreadWorkAcceptance(value collaborationrun.ThreadExecution, accepted workspaceagent.Acceptance) bool {
	return accepted.Conversation.ID == value.ConversationID && accepted.Conversation.ThreadID == value.ConversationID && accepted.Turn.ID == value.TurnID && accepted.Turn.ConversationID == value.ConversationID && accepted.Turn.UserID == value.OwnerUserID && accepted.Turn.WorkspaceID == value.WorkspaceID && accepted.Turn.ThreadSourceTurnID == value.SourceTurnID
}

// BindChannel 在退役 Employee 专属 IM Bot 后统一返回禁止，仅保留内部多角色协作契约。
func (a *roleAutoRuntime) BindChannel(_ context.Context, _ identity.Principal, command roleimhttp.ParticipationCommand) (roleimhttp.ParticipationResult, error) {
	if a == nil || a.service == nil || a.repo == nil || command.OperationID == "" {
		return roleimhttp.ParticipationResult{}, collaborationrun.ErrAuthorityDependency
	}
	if command.RootID == "" || command.AgentID == "" || command.ExternalChatID == "" {
		return roleimhttp.ParticipationResult{}, collaborationrun.ErrInvalid
	}
	return roleimhttp.ParticipationResult{}, collaborationrun.ErrForbidden
}

// acknowledgeTerminalThreadBatch 仅在来源、持久批次和全部Thread已由入口核验后确认旧Root结果。
// Root终态不可恢复，因此此确认不启动模型；暂停和取消中不是终态，不能吞掉它们的回执。
// 例如旧Root已取消的同源批次 → 精确ACK；来源混合或归属失配 → 保留待处理并拒绝。
func (a *roleAutoRuntime) acknowledgeTerminalThreadBatch(ctx context.Context, p identity.Principal, batch api.CollaborationBatch, root collaborationrun.Root) error {
	if !root.State.Terminal() || !terminalThreadBatchScope(p, batch, root) {
		return collaborationrun.ErrForbidden
	}
	ids := make([]string, 0, len(batch.Receipts))
	for _, receipt := range batch.Receipts {
		if receipt.Kind != "project_thread" || receipt.SourceTurnID != batch.Receipts[0].SourceTurnID {
			return collaborationrun.ErrForbidden
		}
		ids = append(ids, receipt.ID)
	}
	return a.ack.AcknowledgeCollaboration(ctx, p.SubjectID, batch.WorkspaceID, batch.ConversationID, api.CollaborationAcknowledgement{BatchID: batch.ID, ReceiverID: "thread-root-" + root.ID, ReceiptIDs: ids})
}

func terminalThreadBatchScope(p identity.Principal, batch api.CollaborationBatch, root collaborationrun.Root) bool {
	return len(batch.Receipts) > 0 && root.OwnerUserID == p.SubjectID && root.WorkspaceID == batch.WorkspaceID && root.ConversationID == batch.ConversationID
}
