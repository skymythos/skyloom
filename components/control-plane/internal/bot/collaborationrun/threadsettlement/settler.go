package threadsettlement

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (s *Settler) ReconcileBatch(ctx context.Context, cursor string) BatchReport {
	pass, cancel := context.WithTimeout(ctx, s.cfg.BatchTimeout)
	defer cancel()
	pending, err := s.cfg.Repo.PendingThreadExecutions(pass, cursor)
	if err != nil {
		return BatchReport{Cursor: cursor, Err: err}
	}
	report := BatchReport{Cursor: cursor}
	for _, value := range pending {
		if pass.Err() != nil {
			report.Err = errors.Join(report.Err, pass.Err())
			return report
		}
		start := time.Now()
		check, stop := context.WithTimeout(pass, s.cfg.ItemTimeout)
		itemErr := s.Advance(check, value)
		stop()
		if errors.Is(itemErr, ErrBackoffDeferred) {
			report.Deferred++
		} else if itemErr != nil {
			report.Failed++
			report.Err = errors.Join(report.Err, itemErr)
			s.recordFailure(pass, value, itemErr, time.Since(start))
		}
		report.Cursor = value.ID
	}
	if len(pending) < collaborationrun.ThreadExecutionBatchSize {
		report.Cursor = ""
	}
	return report
}

func (s *Settler) Advance(ctx context.Context, value collaborationrun.ThreadExecution) error {
	if s.isDeferred(ctx, value) {
		return ErrBackoffDeferred
	}
	root, err := s.loadRoot(ctx, value.RootID)
	if err != nil {
		return err
	}
	if root.State == collaborationrun.RootCancelling {
		return s.Reclaim(ctx, value)
	}
	p, err := s.resolveOwner(ctx, value)
	if errors.Is(err, collaborationrun.ErrForbidden) {
		return s.revokeAndReclaim(ctx, root.ID, value)
	}
	if err != nil {
		return err
	}
	ctx = identity.WithPrincipal(ctx, p)
	ctx, err = s.cfg.PinTarget(ctx, value.OwnerUserID, value.Target)
	if err != nil {
		return wrapError(StagePinTarget, classifyError(err), err)
	}
	return s.advanceWithPrincipal(ctx, p, root, value)
}

func (s *Settler) isDeferred(ctx context.Context, value collaborationrun.ThreadExecution) bool {
	if value.NextObserveAt == nil {
		return false
	}
	now, err := s.cfg.Repo.Now(ctx)
	return err == nil && now.Before(*value.NextObserveAt)
}

func (s *Settler) resolveOwner(ctx context.Context, value collaborationrun.ThreadExecution) (identity.Principal, error) {
	if s.cfg.Authority == nil || s.cfg.PinTarget == nil {
		return identity.Principal{}, wrapError(StageVerifyAuthority, "authority_dependency", collaborationrun.ErrAuthorityDependency)
	}
	p, err := s.cfg.Authority(ctx, value.OwnerUserID, value.WorkspaceID)
	if err != nil {
		return identity.Principal{}, wrapError(StageVerifyAuthority, classifyError(err), err)
	}
	return p, nil
}

func (s *Settler) loadRoot(ctx context.Context, rootID string) (collaborationrun.Root, error) {
	root, err := s.cfg.Repo.GetRoot(ctx, rootID)
	if err != nil {
		return root, wrapError(StageLoadRoot, classifyError(err), err)
	}
	now, err := s.cfg.Repo.Now(ctx)
	if err != nil {
		return root, wrapError(StageLoadRoot, classifyError(err), err)
	}
	if root.Limits.BudgetMode != collaborationrun.BudgetNone && !now.Before(root.DeadlineAt) {
		root, _, err = s.cfg.Repo.RequestStop(ctx, root.ID, collaborationrun.StopExpire, "root deadline reached")
		if err != nil {
			return root, wrapError(StageLoadRoot, classifyError(err), err)
		}
	}
	return root, nil
}

func (s *Settler) revokeAndReclaim(ctx context.Context, rootID string, value collaborationrun.ThreadExecution) error {
	if _, _, err := s.cfg.Repo.RequestStop(ctx, rootID, collaborationrun.StopRevoke, "owner_access_revoked"); err != nil {
		return wrapError(StageVerifyAuthority, classifyError(err), err)
	}
	current, err := s.cfg.Repo.ThreadExecution(ctx, value.ID)
	if err != nil {
		return wrapError(StageVerifyAuthority, classifyError(err), err)
	}
	if current.State == collaborationrun.ThreadTerminal {
		return nil
	}
	return s.Reclaim(ctx, current)
}

func (s *Settler) advanceWithPrincipal(ctx context.Context, p identity.Principal, root collaborationrun.Root, value collaborationrun.ThreadExecution) error {
	start := time.Now()
	exec, found, err := s.readTurnExecution(ctx, p, value, value.ConversationID, value.TurnID, StageInspectTurn)
	if err != nil {
		return err
	}
	if !found {
		return s.completeUnstarted(ctx, p, root, value, start)
	}
	if _, err = s.validateChildExecution(ctx, p, value, exec, StageInspectTurn, true); err != nil {
		return err
	}
	if exec.Status == "queued" || exec.Status == "running" {
		return nil
	}
	if exec.Status == "yielded" {
		return s.settleYielded(ctx, p, value, start)
	}
	if !isTerminalStatus(exec.Status) {
		return wrapError(StageInspectTurn, "unknown_turn_status", collaborationrun.ErrExecutionUnverifiable)
	}
	return s.settleAfterExit(ctx, p, value, exec.Status, start)
}

func (s *Settler) settleAfterExit(ctx context.Context, p identity.Principal, value collaborationrun.ThreadExecution, status string, start time.Time) error {
	if err := s.waitStopped(ctx, value, value.ConversationID, value.TurnID, status, StageWaitStopped); err != nil {
		return err
	}
	verified, verifiedFound, err := s.readTurnExecution(ctx, p, value, value.ConversationID, value.TurnID, StageVerifyPostExit)
	if err != nil {
		return err
	}
	if !verifiedFound || verified.Status != status {
		return wrapError(StageVerifyPostExit, "post_exit_status_changed", collaborationrun.ErrExecutionUnverifiable)
	}
	if _, err = s.validateChildExecution(ctx, p, value, verified, StageVerifyPostExit, false); err != nil {
		return err
	}
	rawUsage, err := marshalUsage(verified.Usage)
	if err != nil {
		return wrapError(StageExtractUsage, classifyError(err), err)
	}
	return s.commitSettlement(ctx, value, verified.Status, rawUsage, StageCommitSettlement, verified.StoppedAt, start)
}

func (s *Settler) completeUnstarted(ctx context.Context, p identity.Principal, root collaborationrun.Root, value collaborationrun.ThreadExecution, start time.Time) error {
	if value.Accepted() {
		return wrapError(StageInspectTurn, "accepted_turn_missing", collaborationrun.ErrExecutionUnverifiable)
	}
	if isWaitResumeStartKey(value.StartKey) {
		return s.completeUnstartedWaitResume(ctx, value, start)
	}
	pending, err := s.hasPendingDispatch(ctx, p, root, value)
	if err != nil || pending {
		return err
	}
	sourceStatus, done, err := s.terminalSourceStatus(ctx, p, value)
	if err != nil || !done {
		return err
	}
	if err = s.waitStopped(ctx, value, value.ParentConversationID, value.SourceTurnID, sourceStatus, StageWaitStopped); err != nil {
		return err
	}
	_, childFound, err := s.readTurnExecution(ctx, p, value, value.ConversationID, value.TurnID, StageVerifyPostExit)
	if err != nil || childFound {
		return err
	}
	return s.commitSettlement(ctx, value, "never_started", json.RawMessage(`[]`), StageCommitSettlement, nil, start)
}

func (s *Settler) completeUnstartedWaitResume(ctx context.Context, value collaborationrun.ThreadExecution, start time.Time) error {
	pending, err := s.cfg.Repo.WaitResumePending(ctx, value.ID)
	if err != nil {
		return wrapError(StageInspectSource, classifyError(err), err)
	}
	if pending {
		return nil
	}
	return s.commitSettlement(ctx, value, "never_started", json.RawMessage(`[]`), StageCommitSettlement, nil, start)
}

func (s *Settler) terminalSourceStatus(ctx context.Context, p identity.Principal, value collaborationrun.ThreadExecution) (string, bool, error) {
	source, found, err := s.readTurnExecution(ctx, p, value, value.ParentConversationID, value.SourceTurnID, StageInspectSource)
	if err != nil {
		return "", false, err
	}
	if !found {
		return "", false, wrapError(StageInspectSource, "source_turn_missing", collaborationrun.ErrExecutionUnverifiable)
	}
	if err = validateSourceExecution(value, source, StageInspectSource); err != nil {
		return "", false, err
	}
	if !isTerminalStatus(source.Status) {
		return "", false, nil
	}
	return source.Status, true, nil
}

func (s *Settler) hasPendingDispatch(ctx context.Context, p identity.Principal, root collaborationrun.Root, value collaborationrun.ThreadExecution) (bool, error) {
	operationID, ok := strings.CutPrefix(value.StartKey, "dispatch-submit-")
	if !ok || operationID == "" || s.cfg.DispatchSources == nil || root.Project.Authority != collaborationrun.ProjectExecution {
		return false, nil
	}
	sources, err := s.cfg.DispatchSources.ListPendingProjectThreadDispatchSources(ctx, p, value.WorkspaceID, root.Project.ID, value.ParentConversationID)
	if err != nil {
		return false, wrapError(StageInspectSource, classifyError(err), err)
	}
	for _, src := range sources {
		if src.OperationID == operationID && src.SourceTurnID == value.SourceTurnID && src.Pending() {
			return true, nil
		}
	}
	return false, nil
}
