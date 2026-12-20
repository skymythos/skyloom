package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadTurnStopper interface {
	WaitThreadTurnStopped(context.Context, string, string, string, string) (api.TurnStopped, error)
}

func (a *roleAutoRuntime) reconcileThreadExecutions(ctx context.Context) error {
	pass, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	pending, err := a.repo.PendingThreadExecutions(pass, a.threadExecutionCursor)
	if err != nil {
		return err
	}
	var result error
	for _, value := range pending {
		if pass.Err() != nil {
			return errors.Join(result, pass.Err())
		}
		check, stop := context.WithTimeout(pass, 2*time.Second)
		result = errors.Join(result, a.advanceThreadExecution(check, value))
		stop()
		a.threadExecutionCursor = value.ID
	}
	if len(pending) < collaborationrun.ThreadExecutionBatchSize {
		a.threadExecutionCursor = ""
	}
	return result
}

func (a *roleAutoRuntime) advanceThreadExecution(ctx context.Context, value collaborationrun.ThreadExecution) error {
	root, err := a.threadExecutionRoot(ctx, value.RootID)
	if err != nil {
		return err
	}
	if root.State == collaborationrun.RootCancelling {
		return a.reclaimThreadExecution(ctx, value)
	}
	chat, ok := a.conversations.(nativeMainConversations)
	if !ok {
		return collaborationrun.ErrAuthorityDependency
	}
	ctx, err = threadExecutionContext(ctx, value.OwnerUserID, value.Target)
	if err != nil {
		return err
	}
	p := identity.Principal{SubjectID: value.OwnerUserID, WorkspaceIDs: []string{value.WorkspaceID}}
	_, turn, err := threadExecutionTurn(ctx, chat, p, value)
	if err != nil {
		return err
	}
	if turn == nil {
		return a.completeUnstartedThreadExecution(ctx, chat, p, value)
	}
	return a.advanceAcceptedThreadExecution(ctx, chat, p, value, *turn)
}

func (a *roleAutoRuntime) advanceAcceptedThreadExecution(ctx context.Context, chat nativeMainConversations, p identity.Principal, value collaborationrun.ThreadExecution, turn workspaceagent.Turn) error {
	if turn.Status == workspaceagent.TurnQueued || turn.Status == workspaceagent.TurnRunning {
		return nil
	}
	if err := a.waitThreadExecution(ctx, value, value.ConversationID, value.TurnID, string(turn.Status)); err != nil {
		return err
	}
	detail, verified, err := threadExecutionTurn(ctx, chat, p, value)
	if err != nil {
		return err
	}
	if verified == nil || verified.Status != turn.Status {
		return collaborationrun.ErrExecutionUnverifiable
	}
	usage, err := chatbridge.ThreadExecutionUsage(detail.Events, value.TurnID)
	if err != nil {
		return err
	}
	return a.repo.CompleteThreadExecution(ctx, value.ID, value.Revision, string(verified.Status), usage)
}

func (a *roleAutoRuntime) threadExecutionRoot(ctx context.Context, id string) (collaborationrun.Root, error) {
	root, err := a.repo.GetRoot(ctx, id)
	if err != nil {
		return root, err
	}
	now, err := a.repo.Now(ctx)
	if err != nil {
		return root, err
	}
	if root.Limits.BudgetMode != collaborationrun.BudgetNone && !now.Before(root.DeadlineAt) {
		root, _, err = a.repo.RequestStop(ctx, root.ID, collaborationrun.StopExpire, "root deadline reached")
	}
	return root, err
}

func threadExecutionTurn(ctx context.Context, chat nativeMainConversations, p identity.Principal, value collaborationrun.ThreadExecution) (workspaceagent.ConversationDetail, *workspaceagent.Turn, error) {
	detail, err := chat.GetConversation(ctx, p, value.WorkspaceID, value.ConversationID)
	if errors.Is(err, workspaceagent.ErrNotFound) {
		return detail, nil, nil
	}
	if err != nil {
		return detail, nil, err
	}
	if !validThreadExecutionConversation(detail.Conversation, value) {
		return detail, nil, collaborationrun.ErrExecutionUnverifiable
	}
	for i := range detail.Turns {
		turn := &detail.Turns[i]
		if turn.ID != value.TurnID {
			continue
		}
		if turn.ThreadSourceTurnID != value.SourceTurnID || turn.ConversationID != value.ConversationID || turn.UserID != value.OwnerUserID || turn.WorkspaceID != value.WorkspaceID {
			return detail, nil, collaborationrun.ErrExecutionUnverifiable
		}
		return detail, turn, nil
	}
	return detail, nil, nil
}

func validThreadExecutionConversation(binding workspaceagent.Conversation, value collaborationrun.ThreadExecution) bool {
	return binding.ID == value.ConversationID && binding.ThreadID == value.ConversationID && binding.ParentConversationID == value.ParentConversationID && binding.UserID == value.OwnerUserID && binding.WorkspaceID == value.WorkspaceID
}

func (a *roleAutoRuntime) completeUnstartedThreadExecution(ctx context.Context, chat nativeMainConversations, p identity.Principal, value collaborationrun.ThreadExecution) error {
	parent, err := chat.GetConversation(ctx, p, value.WorkspaceID, value.ParentConversationID)
	if err != nil {
		return err
	}
	source, err := threadExecutionSource(parent, value)
	if err != nil {
		return err
	}
	if !threadExecutionTerminal(string(source.Status)) {
		return nil
	}
	if err = a.waitThreadExecution(ctx, value, value.ParentConversationID, value.SourceTurnID, string(source.Status)); err != nil {
		return err
	}
	_, child, err := threadExecutionTurn(ctx, chat, p, value)
	if err != nil {
		return err
	}
	if child != nil {
		return nil
	}
	return a.repo.CompleteThreadExecution(ctx, value.ID, value.Revision, "never_started", json.RawMessage(`[]`))
}

func threadExecutionSource(parent workspaceagent.ConversationDetail, value collaborationrun.ThreadExecution) (*workspaceagent.Turn, error) {
	if parent.Conversation.ID != value.ParentConversationID || parent.Conversation.UserID != value.OwnerUserID || parent.Conversation.WorkspaceID != value.WorkspaceID {
		return nil, collaborationrun.ErrExecutionUnverifiable
	}
	for i := range parent.Turns {
		source := &parent.Turns[i]
		if source.ID != value.SourceTurnID {
			continue
		}
		if source.ConversationID != value.ParentConversationID || source.UserID != value.OwnerUserID || source.WorkspaceID != value.WorkspaceID {
			return nil, collaborationrun.ErrExecutionUnverifiable
		}
		return source, nil
	}
	return nil, collaborationrun.ErrExecutionUnverifiable
}

func (a *roleAutoRuntime) waitNativeMainStopped(ctx context.Context, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation, turn workspaceagent.Turn) error {
	ctx, err := threadExecutionContext(ctx, root.OwnerUserID, parent.Target)
	if err != nil {
		return err
	}
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return a.waitThreadExecution(check, collaborationrun.ThreadExecution{OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID, Target: parent.Target}, root.ConversationID, turn.ID, string(turn.Status))
}

func (a *roleAutoRuntime) waitThreadExecution(ctx context.Context, value collaborationrun.ThreadExecution, conversation, turn, status string) error {
	if !threadExecutionTerminal(status) {
		return collaborationrun.ErrExecutionUnverifiable
	}
	waiter, ok := a.ack.(threadTurnStopper)
	if !ok {
		return collaborationrun.ErrAuthorityDependency
	}
	proof, err := waiter.WaitThreadTurnStopped(ctx, value.OwnerUserID, value.WorkspaceID, conversation, turn)
	if err != nil {
		return err
	}
	if !validThreadStoppedProof(value, proof, conversation, turn, status) {
		return collaborationrun.ErrExecutionUnverifiable
	}
	return nil
}

func validThreadStoppedProof(value collaborationrun.ThreadExecution, proof api.TurnStopped, conversation, turn, status string) bool {
	if value.Target.Generation <= 0 {
		return false
	}
	return proof.Stopped && proof.WorkspaceID == value.WorkspaceID && proof.ConversationID == conversation && proof.TurnID == turn && proof.RuntimeGeneration == uint64(value.Target.Generation) && proof.Status == status
}

func threadExecutionTerminal(status string) bool {
	return status == "succeeded" || status == "failed" || status == "canceled"
}
