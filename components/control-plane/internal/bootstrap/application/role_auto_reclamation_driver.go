package application

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *roleAutoRuntime) reclaimThreadExecution(ctx context.Context, value collaborationrun.ThreadExecution) error {
	return a.threadSettler().Reclaim(ctx, value)
}

func (a *roleAutoRuntime) settleReclaimedThread(ctx context.Context, value collaborationrun.ThreadExecution, ref conversationworkspace.RegisteredTurn, turn api.TurnExecution) error {
	return a.threadSettler().SettleReclaimed(ctx, value, ref, turn)
}

func (a *roleAutoRuntime) reclaimNativeCoordinator(ctx context.Context, root collaborationrun.Root, parent collaborationrun.CoordinatorActivation) error {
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
	if errors.Is(err, conversationworkspace.ErrNotFound) {
		return a.cancelUnacceptedNativeCoordinator(ctx, root, parent, ref)
	}
	if err != nil {
		return err
	}
	if turn.Status == "queued" || turn.Status == "running" {
		return a.reclamation.CancelRegisteredTurn(ctx, ref, turn.Revision)
	}
	if err = a.waitReclaimedTurn(ctx, ref, turn.Status); err != nil {
		return err
	}
	return a.repo.CompleteCoordinator(ctx, parent.ID)
}

func (a *roleAutoRuntime) waitReclaimedTurn(ctx context.Context, ref conversationworkspace.RegisteredTurn, status string) error {
	if !threadExecutionTerminal(status) {
		return collaborationrun.ErrExecutionUnverifiable
	}
	proof, err := a.reclamation.WaitRegisteredTurnStopped(ctx, ref)
	if err != nil {
		return err
	}
	if !proof.Stopped || proof.Status != status || proof.WorkspaceID != ref.WorkspaceID || proof.ConversationID != ref.ConversationID || proof.TurnID != ref.TurnID || proof.RuntimeGeneration != ref.Generation {
		return collaborationrun.ErrExecutionUnverifiable
	}
	return nil
}
