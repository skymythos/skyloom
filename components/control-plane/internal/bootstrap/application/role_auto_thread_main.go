package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadMainConversations interface {
	GetConversation(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error)
	ProjectOperation(context.Context, identity.Principal, api.Request) (json.RawMessage, error)
}

func projectThreadBatch(batch api.CollaborationBatch) bool {
	for _, receipt := range batch.Receipts {
		if receipt.Kind == "project_thread" {
			return true
		}
	}
	return false
}

func (a *roleAutoRuntime) handleThreadBatch(ctx context.Context, p identity.Principal, batch api.CollaborationBatch) (bool, error) {
	if err := a.validateThreadBatch(ctx, p, batch); err != nil {
		return true, err
	}
	root, err := a.threadBatchRoot(ctx, p, batch)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if root.State.Terminal() {
		return true, a.acknowledgeTerminalThreadBatch(ctx, p, batch, root)
	}
	return a.handleWorkThreadBatch(ctx, p, batch, root)
}

func (a *roleAutoRuntime) handleWorkThreadBatch(ctx context.Context, p identity.Principal, batch api.CollaborationBatch, root collaborationrun.Root) (bool, error) {
	if root.State != collaborationrun.RootActive || root.ContractVersion != collaborationrun.ContractFusionBot {
		return true, collaborationrun.ErrRootNotActive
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
	receipts := make([]collaborationrun.ThreadContinuationReceipt, 0, len(batch.Receipts))
	for _, receipt := range batch.Receipts {
		receipts = append(receipts, collaborationrun.ThreadContinuationReceipt{ReceiptID: receipt.ID, SourceTurnID: receipt.SourceTurnID})
	}
	ticket, err := a.service.RegisterThreadContinuation(ctx, p, root.ID, batch.ID, receipts)
	if err != nil {
		return true, err
	}
	return a.submitNativeBatchTicket(ctx, root, batch.ID, ticket)
}

func (a *roleAutoRuntime) submitNativeBatchTicket(ctx context.Context, root collaborationrun.Root, batch string, ticket collaborationrun.ContinuationTicket) (bool, error) {
	if !ticket.Claimed {
		return true, nil
	}
	permit, err := a.repo.ContinuationPermit(ctx, batch, ticket.Continuation.Fence)
	if err != nil {
		return true, err
	}
	accepted, err := a.SubmitContinuation(ctx, collaborationrun.ContinuationIntent{Permit: permit, ID: batch, RootID: root.ID, OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID})
	if err != nil {
		return true, err
	}
	return true, a.service.ConfirmContinuation(ctx, batch, permit.Fence, accepted)
}

func (a *roleAutoRuntime) validateThreadBatch(ctx context.Context, p identity.Principal, batch api.CollaborationBatch) error {
	chat, ok := a.conversations.(threadMainConversations)
	if !ok || a.ack == nil || len(batch.Receipts) == 0 || !p.CanAccessWorkspace(batch.WorkspaceID) {
		return collaborationrun.ErrAuthorityDependency
	}
	if err := a.authoritativeThreadBatch(ctx, p, batch); err != nil {
		return err
	}
	project, parent, err := threadBatchScope(ctx, p, batch, chat)
	if err != nil {
		return err
	}
	for _, receipt := range batch.Receipts {
		if err := validateProjectThreadReceipt(ctx, p, chat, project, parent, receipt); err != nil {
			return err
		}
	}
	return nil
}

func threadBatchScope(ctx context.Context, p identity.Principal, batch api.CollaborationBatch, chat threadMainConversations) (api.Project, workspaceagent.ConversationDetail, error) {
	var project api.Project
	parent, err := chat.GetConversation(ctx, p, batch.WorkspaceID, batch.ConversationID)
	if err != nil {
		return project, parent, err
	}
	binding := parent.Conversation
	if !validThreadBatchParent(binding, p, batch) {
		return project, parent, collaborationrun.ErrForbidden
	}
	raw, err := chat.ProjectOperation(ctx, p, api.Request{Operation: "project.get", WorkspaceID: batch.WorkspaceID, ProjectID: binding.ProjectID})
	if err != nil {
		return project, parent, err
	}
	if json.Unmarshal(raw, &project) != nil || !validThreadBatchProject(project, binding, p, batch) {
		return project, parent, collaborationrun.ErrForbidden
	}
	return project, parent, nil
}

func validThreadBatchParent(binding workspaceagent.Conversation, p identity.Principal, batch api.CollaborationBatch) bool {
	return binding.UserID == p.SubjectID && binding.ID == batch.ConversationID && binding.WorkspaceID == batch.WorkspaceID && binding.Type == workspaceagent.ConversationTypeAgentSession && binding.ThreadID == "" && binding.ProjectID != ""
}

func validThreadBatchProject(project api.Project, binding workspaceagent.Conversation, p identity.Principal, batch api.CollaborationBatch) bool {
	return project.ID == binding.ProjectID && project.UserID == p.SubjectID && project.WorkspaceID == batch.WorkspaceID && project.MainConversationID == binding.ID && project.Kind != "repository"
}

func (a *roleAutoRuntime) authoritativeThreadBatch(ctx context.Context, p identity.Principal, batch api.CollaborationBatch) error {
	batches, err := a.ack.PendingCollaboration(ctx, p.SubjectID)
	if err != nil {
		return err
	}
	for _, pending := range batches {
		if pending.ID == batch.ID && roleAutoDigest(pending) == roleAutoDigest(batch) {
			return nil
		}
	}
	return collaborationrun.ErrExecutionUnverifiable
}

func validateProjectThreadReceipt(ctx context.Context, p identity.Principal, chat threadMainConversations, project api.Project, parent workspaceagent.ConversationDetail, receipt api.CollaborationReceipt) error {
	if receipt.Kind != "project_thread" || receipt.WorkspaceID != project.WorkspaceID || receipt.ConversationID != parent.Conversation.ID {
		return collaborationrun.ErrForbidden
	}
	var thread api.Thread
	raw, err := chat.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.get", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, ConversationID: receipt.SessionID})
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &thread) != nil || !validReceiptThread(thread, project, parent.Conversation.ID, receipt.SessionID) {
		return collaborationrun.ErrForbidden
	}
	if !validThreadAttentionReceipt(project, thread, receipt) {
		return collaborationrun.ErrExecutionUnverifiable
	}
	child, err := chat.GetConversation(ctx, p, project.WorkspaceID, thread.ID)
	if err != nil {
		return err
	}
	if !validReceiptChild(child.Conversation, p, project, thread) {
		return collaborationrun.ErrForbidden
	}
	return validateThreadReceiptSource(parent, child, receipt)
}

// validThreadAttentionReceipt 只允许当前受管执行的诊断信号进入协调回合。
// 例如旧执行代次或已归档项目的 attention 回执返回 false，不能借监督重开工作。
func validThreadAttentionReceipt(project api.Project, thread api.Thread, receipt api.CollaborationReceipt) bool {
	if receipt.Status != "attention_required" {
		return true
	}
	if !validThreadAttentionEvidence(receipt) {
		return false
	}
	return !project.Archived && !thread.Archived && thread.State == api.ThreadActive &&
		thread.WorkItemID != "" && thread.WorkItemID == receipt.WorkItemID &&
		thread.RequirementsRevision == receipt.RequirementsRevision && thread.ExecutionGeneration == receipt.ExecutionGeneration
}

func validThreadAttentionEvidence(receipt api.CollaborationReceipt) bool {
	return receipt.Attention != nil && receipt.Attention.ProgressRef != "" && !receipt.Attention.LastProgressAt.IsZero()
}

func validReceiptThread(thread api.Thread, project api.Project, parent, id string) bool {
	return thread.ID == id && thread.ProjectID == project.ID && thread.WorkspaceID == project.WorkspaceID && thread.ParentConversationID == parent
}

func validReceiptChild(child workspaceagent.Conversation, p identity.Principal, project api.Project, thread api.Thread) bool {
	return child.ID == thread.ID && child.Type == workspaceagent.ConversationTypeAgentSession && child.UserID == p.SubjectID && child.WorkspaceID == project.WorkspaceID && child.ThreadID == thread.ID && child.ParentConversationID == thread.ParentConversationID && child.ProjectID == project.ID
}

func validateThreadReceiptSource(parent, child workspaceagent.ConversationDetail, receipt api.CollaborationReceipt) error {
	for _, turn := range child.Turns {
		if !receiptChildTurnMatches(turn, child.Conversation, receipt) {
			continue
		}
		for _, source := range parent.Turns {
			if receiptParentTurnMatches(source, parent.Conversation, receipt) {
				return nil
			}
		}
	}
	return collaborationrun.ErrExecutionUnverifiable
}

func receiptChildTurnMatches(turn workspaceagent.Turn, child workspaceagent.Conversation, receipt api.CollaborationReceipt) bool {
	if receipt.Status == "attention_required" && turn.Status != workspaceagent.TurnRunning {
		return false
	}
	return turn.ID == receipt.InvocationID && turn.ThreadSourceTurnID == receipt.SourceTurnID && turn.UserID == child.UserID && turn.WorkspaceID == child.WorkspaceID && turn.ConversationID == child.ID
}

func receiptParentTurnMatches(source workspaceagent.Turn, parent workspaceagent.Conversation, receipt api.CollaborationReceipt) bool {
	if source.ID != receipt.SourceTurnID || (source.Status == workspaceagent.TurnCanceled && !chatbridge.MainInputStoppedTurn(source)) {
		return false
	}
	return source.UserID == parent.UserID && source.WorkspaceID == parent.WorkspaceID && source.ConversationID == parent.ID && (parent.ContextStartAt == nil || !source.CreatedAt.Before(*parent.ContextStartAt))
}

func (a *roleAutoRuntime) threadBatchRoot(ctx context.Context, p identity.Principal, batch api.CollaborationBatch) (collaborationrun.Root, error) {
	var found collaborationrun.Root
	unbound := false
	for _, receipt := range batch.Receipts {
		root, err := a.repo.ThreadSourceRoot(ctx, p.SubjectID, batch.WorkspaceID, batch.ConversationID, receipt.SourceTurnID)
		if errors.Is(err, collaborationrun.ErrNotFound) {
			unbound = true
			continue
		}
		if err != nil {
			return found, err
		}
		if found.ID != "" && found.ID != root.ID {
			return found, collaborationrun.ErrForbidden
		}
		found = root
	}
	if found.ID == "" {
		return found, collaborationrun.ErrNotFound
	}
	if unbound {
		return found, collaborationrun.ErrForbidden
	}
	return found, nil
}
