package threadsettlement

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
)

func wrapError(stage, code string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*StageError](err); ok {
		return err
	}
	return &StageError{Stage: stage, Code: code, Err: err}
}

func stageAndCode(err error) (string, string) {
	if se, ok := errors.AsType[*StageError](err); ok {
		return se.Stage, se.Code
	}
	return StageCommitSettlement, classifyError(err)
}

func classifyError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "stage_timeout"
	case errors.Is(err, context.Canceled):
		return "context_canceled"
	case errors.Is(err, collaborationrun.ErrTargetMismatch):
		return "target_mismatch"
	case errors.Is(err, collaborationrun.ErrIdempotencyConflict):
		return "idempotency_conflict"
	case errors.Is(err, collaborationrun.ErrExecutionUnverifiable):
		return "execution_unverifiable"
	case errors.Is(err, collaborationrun.ErrAuthorityDependency):
		return "authority_dependency"
	case errors.Is(err, collaborationrun.ErrForbidden), errors.Is(err, workspaceagent.ErrForbidden):
		return "authority_forbidden"
	case errors.Is(err, workspaceagent.ErrAgentServerUnavailable):
		return "runner_unavailable"
	default:
		return "internal_error"
	}
}

func backoffDuration(stage string, err error, failureCount int) time.Duration {
	switch stage {
	case StageVerifyPostExit, StageExtractUsage, StageReclaimVerifyPostExit:
	default:
		if !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) && !errors.Is(err, collaborationrun.ErrIdempotencyConflict) {
			return 0
		}
	}
	shift := min(max(failureCount, 0), 4)
	delay := 2 * time.Second * time.Duration(1<<shift)
	if delay > 30*time.Second {
		return 30 * time.Second
	}
	return delay
}

func (s *Settler) recordFailure(ctx context.Context, value collaborationrun.ThreadExecution, err error, elapsed time.Duration) {
	stage, code := stageAndCode(err)
	backoff := backoffDuration(stage, err, value.FailureCount)
	if ctx.Err() == nil {
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
		if diagErr := s.cfg.Repo.RecordThreadExecutionDiagnostic(persistCtx, value.ID, stage, code, backoff); diagErr != nil {
			slog.WarnContext(persistCtx, "failed to persist thread execution diagnostic", "executionId", value.ID, "stage", stage, "errorCode", classifyError(diagErr))
		}
		cancel()
	}
	slog.WarnContext(ctx, "thread execution settlement pending",
		"executionId", value.ID,
		"runId", value.RootID,
		"workspaceId", value.WorkspaceID,
		"parentConversationId", value.ParentConversationID,
		"conversationId", value.ConversationID,
		"sourceTurnId", value.SourceTurnID,
		"turnId", value.TurnID,
		"workItemId", value.WorkItemID,
		"executionGeneration", value.ExecutionGeneration,
		"requirementsRevision", value.RequirementsRevision,
		"targetKind", value.Target.Kind,
		"targetId", value.Target.ID,
		"targetGeneration", value.Target.Generation,
		"state", value.State,
		"revision", value.Revision,
		"stage", stage,
		"errorCode", code,
		"elapsedMs", elapsed.Milliseconds(),
		"backoffMs", backoff.Milliseconds(),
	)
}

func logSettled(ctx context.Context, value collaborationrun.ThreadExecution, status string, stoppedAt *time.Time, elapsed time.Duration) {
	args := []any{
		"executionId", value.ID,
		"runId", value.RootID,
		"workspaceId", value.WorkspaceID,
		"parentConversationId", value.ParentConversationID,
		"conversationId", value.ConversationID,
		"sourceTurnId", value.SourceTurnID,
		"turnId", value.TurnID,
		"workItemId", value.WorkItemID,
		"executionGeneration", value.ExecutionGeneration,
		"requirementsRevision", value.RequirementsRevision,
		"targetKind", value.Target.Kind,
		"targetId", value.Target.ID,
		"targetGeneration", value.Target.Generation,
		"terminalStatus", status,
		"elapsedMs", elapsed.Milliseconds(),
	}
	if stoppedAt != nil && !stoppedAt.IsZero() {
		args = append(args, "exitToSettleMs", max(time.Since(*stoppedAt).Milliseconds(), int64(0)))
	}
	slog.InfoContext(ctx, "thread execution settled", args...)
}

func (s *Settler) commitSettlement(ctx context.Context, value collaborationrun.ThreadExecution, status string, usage json.RawMessage, stage string, stoppedAt *time.Time, start time.Time) error {
	err := s.cfg.Repo.CompleteThreadExecution(ctx, value.ID, value.Revision, status, usage)
	if errors.Is(err, collaborationrun.ErrConflict) {
		current, readErr := s.cfg.Repo.ThreadExecution(ctx, value.ID)
		if readErr == nil && current.State == collaborationrun.ThreadTerminal {
			err = s.cfg.Repo.CompleteThreadExecution(ctx, current.ID, current.Revision, status, usage)
			if err == nil {
				return nil
			}
		}
	}
	if err != nil {
		return wrapError(stage, classifyError(err), err)
	}
	logSettled(ctx, value, status, stoppedAt, time.Since(start))
	return nil
}
