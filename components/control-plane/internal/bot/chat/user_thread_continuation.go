package workspaceagent

import (
	"context"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type userThreadContinuationKey struct{}

// prepareUserThreadContinuation 冻结已认证用户当前可见的工作代次；Runner 在接受事务内再次核对。
// 用户续轮不借用旧派发的来源和审批身份，也不唤醒已结束的父执行。
func (r *LocalConversationRepository) prepareUserThreadContinuation(ctx context.Context, q AcceptRequest, request *api.Accept) error {
	userInitiated, _ := ctx.Value(userThreadContinuationKey{}).(bool)
	if !userInitiated || q.Conversation.ThreadID == "" {
		return nil
	}
	if invalidUserContinuationSource(q, request) {
		return ErrConflict
	}
	var thread api.Thread
	if err := r.call(ctx, q.Conversation.UserID, api.Request{
		Operation: "project.thread.get", WorkspaceID: q.Conversation.WorkspaceID,
		ProjectID: q.Conversation.ProjectID, ConversationID: q.Conversation.ID,
	}, &thread); err != nil {
		return err
	}
	if !sameUserContinuationScope(thread, q.Conversation) {
		return ErrForbidden
	}
	if thread.WorkItemID == "" {
		return nil
	}
	request.UserThreadContinuation = &api.ThreadUserContinuation{
		WorkItemID: thread.WorkItemID, OperationRevision: thread.OperationRevision,
		RequirementsRevision: thread.RequirementsRevision, ExecutionGeneration: thread.ExecutionGeneration,
	}
	return nil
}

func invalidUserContinuationSource(q AcceptRequest, request *api.Accept) bool {
	return q.CreateConversation || q.Conversation.ThreadID != q.Conversation.ID || q.Message.Role != "user" || request.ThreadSourceTurnID != "" || request.ThreadWorkItemID != "" || request.ThreadOperationRevision != 0 || request.CollaborationBatchID != ""
}

func sameUserContinuationScope(thread api.Thread, conversation Conversation) bool {
	return thread.ID == conversation.ID && thread.WorkspaceID == conversation.WorkspaceID && thread.ProjectID == conversation.ProjectID && thread.ParentConversationID == conversation.ParentConversationID && thread.Context.Project.UserID == conversation.UserID
}
