package application

import (
	"context"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun/threadsettlement"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadTurnStopper interface {
	WaitThreadTurnStopped(context.Context, string, string, string, string) (api.TurnStopped, error)
}

func (a *roleAutoRuntime) threadSettler() *threadsettlement.Settler {
	cfg := threadsettlement.Config{
		Repo:         a.repo,
		Authority:    a.authority.owner,
		PinTarget:    threadExecutionContext,
		ProjectUsage: chatbridge.ThreadExecutionUsage,
		Reclaimer:    a.reclamation,
	}
	if inspector, ok := a.ack.(threadsettlement.TurnInspector); ok {
		cfg.Inspector = inspector
	}
	if stopper, ok := a.ack.(threadsettlement.TurnStopper); ok {
		cfg.Stopper = stopper
	}
	if waits, ok := a.ack.(threadsettlement.WaitInspector); ok {
		cfg.WaitInspector = waits
	}
	if fallback, ok := a.conversations.(threadsettlement.EvidenceFallback); ok {
		cfg.Fallback = fallback
	}
	if corroborator, ok := a.conversations.(threadsettlement.WorkCorroborator); ok {
		cfg.Corroborator = corroborator
	}
	if sources, ok := a.conversations.(threadsettlement.DispatchSourceReader); ok {
		cfg.DispatchSources = sources
	}
	return threadsettlement.New(cfg)
}

func (a *roleAutoRuntime) reconcileThreadExecutions(ctx context.Context) error {
	report := a.threadSettler().ReconcileBatch(ctx, a.threadExecutionCursor)
	a.threadExecutionCursor = report.Cursor
	return report.Err
}

func (a *roleAutoRuntime) advanceThreadExecution(ctx context.Context, value collaborationrun.ThreadExecution) error {
	return a.threadSettler().Advance(ctx, value)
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
	return status == "succeeded" || status == "failed" || status == "canceled" || status == "yielded"
}
