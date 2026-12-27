package threadsettlement

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Settler) Reclaim(ctx context.Context, value collaborationrun.ThreadExecution) error {
	start := time.Now()
	if s.cfg.Reclaimer == nil {
		return wrapError(StageReclaimInspect, "authority_dependency", collaborationrun.ErrAuthorityDependency)
	}
	ref, err := registeredThreadTurn(value, conversationworkspace.ReclaimThread)
	if err != nil {
		return wrapError(StageReclaimInspect, classifyError(err), err)
	}
	turn, err := s.cfg.Reclaimer.InspectRegisteredTurn(ctx, ref)
	if errors.Is(err, conversationworkspace.ErrNotFound) {
		return s.reclaimUnstarted(ctx, value, ref, start)
	}
	if err != nil {
		return wrapError(StageReclaimInspect, classifyError(err), err)
	}
	if turn.Status == "queued" || turn.Status == "running" {
		if err = s.cfg.Reclaimer.CancelRegisteredTurn(ctx, ref, turn.Revision); err != nil {
			return wrapError(StageReclaimCancel, classifyError(err), err)
		}
		return nil
	}
	return s.settleReclaimed(ctx, value, ref, turn, start)
}

func (s *Settler) SettleReclaimed(ctx context.Context, value collaborationrun.ThreadExecution, ref conversationworkspace.RegisteredTurn, turn api.TurnExecution) error {
	return s.settleReclaimed(ctx, value, ref, turn, time.Now())
}

func (s *Settler) settleReclaimed(ctx context.Context, value collaborationrun.ThreadExecution, ref conversationworkspace.RegisteredTurn, turn api.TurnExecution, start time.Time) error {
	if err := s.waitReclaimed(ctx, ref, turn.Status, StageReclaimWaitStopped); err != nil {
		return err
	}
	verified, err := s.cfg.Reclaimer.InspectRegisteredTurn(ctx, ref)
	if err != nil {
		return wrapError(StageReclaimVerifyPostExit, classifyError(err), err)
	}
	if verified.Status != turn.Status {
		return wrapError(StageReclaimVerifyPostExit, "post_exit_status_changed", collaborationrun.ErrExecutionUnverifiable)
	}
	usage, err := marshalUsage(verified.Usage)
	if err != nil {
		return wrapError(StageExtractUsage, classifyError(err), err)
	}
	return s.commitSettlement(ctx, value, verified.Status, usage, StageReclaimCommit, verified.StoppedAt, start)
}

func (s *Settler) reclaimUnstarted(ctx context.Context, value collaborationrun.ThreadExecution, child conversationworkspace.RegisteredTurn, start time.Time) error {
	if value.Accepted() {
		return wrapError(StageReclaimInspect, "accepted_turn_missing", collaborationrun.ErrExecutionUnverifiable)
	}
	if isWaitResumeStartKey(value.StartKey) {
		if err := s.cfg.Repo.CancelThreadWaitByResumeExecution(ctx, value.ID, "root_stopped"); err != nil {
			return wrapError(StageReclaimSource, classifyError(err), err)
		}
		return s.commitSettlement(ctx, value, "never_started", json.RawMessage(`[]`), StageReclaimCommit, nil, start)
	}
	source, err := registeredThreadTurn(value, conversationworkspace.ReclaimThreadSource)
	if err != nil {
		return wrapError(StageReclaimSource, classifyError(err), err)
	}
	turn, err := s.cfg.Reclaimer.InspectRegisteredTurn(ctx, source)
	if err != nil {
		return wrapError(StageReclaimSource, classifyError(err), err)
	}
	if !isTerminalStatus(turn.Status) {
		return nil
	}
	if err = s.waitReclaimed(ctx, source, turn.Status, StageReclaimWaitStopped); err != nil {
		return err
	}
	if _, err = s.cfg.Reclaimer.InspectRegisteredTurn(ctx, child); err == nil {
		return nil
	}
	if !errors.Is(err, conversationworkspace.ErrNotFound) {
		return wrapError(StageReclaimVerifyPostExit, classifyError(err), err)
	}
	return s.commitSettlement(ctx, value, "never_started", json.RawMessage(`[]`), StageReclaimCommit, nil, start)
}

func (s *Settler) waitReclaimed(ctx context.Context, ref conversationworkspace.RegisteredTurn, status, stage string) error {
	if !isTerminalStatus(status) {
		return wrapError(stage, "nonterminal_status", collaborationrun.ErrExecutionUnverifiable)
	}
	proof, err := s.cfg.Reclaimer.WaitRegisteredTurnStopped(ctx, ref)
	if err != nil {
		return wrapError(stage, classifyError(err), err)
	}
	if ref.Generation == 0 || ref.Generation > math.MaxInt64 {
		return wrapError(stage, "invalid_stopped_proof", collaborationrun.ErrExecutionUnverifiable)
	}
	if !validStoppedProof(ref.WorkspaceID, ref.ConversationID, ref.TurnID, status, int64(ref.Generation), proof) {
		return wrapError(stage, "invalid_stopped_proof", collaborationrun.ErrExecutionUnverifiable)
	}
	return nil
}

func registeredThreadTurn(value collaborationrun.ThreadExecution, kind conversationworkspace.ReclamationKind) (conversationworkspace.RegisteredTurn, error) {
	if value.Target.Generation <= 0 {
		return conversationworkspace.RegisteredTurn{}, collaborationrun.ErrTargetMismatch
	}
	ref := conversationworkspace.RegisteredTurn{
		RootID:               value.RootID,
		RegistrationID:       value.ID,
		Kind:                 kind,
		OwnerUserID:          value.OwnerUserID,
		WorkspaceID:          value.WorkspaceID,
		ConversationID:       value.ConversationID,
		TurnID:               value.TurnID,
		SourceTurnID:         value.SourceTurnID,
		ParentConversationID: value.ParentConversationID,
		TargetKind:           string(value.Target.Kind),
		TargetID:             value.Target.ID,
		Generation:           uint64(value.Target.Generation),
	}
	if kind == conversationworkspace.ReclaimThreadSource {
		ref.ConversationID, ref.TurnID = value.ParentConversationID, value.SourceTurnID
		ref.SourceTurnID, ref.ParentConversationID = "", ""
	}
	return ref, nil
}
