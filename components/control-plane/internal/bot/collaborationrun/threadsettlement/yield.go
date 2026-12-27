package threadsettlement

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	StageVerifyWait = "verify_wait"
)

type WaitInspector interface {
	GetThreadMemberWait(context.Context, string, string, string, string) (api.ThreadMemberWait, error)
}

func (s *Settler) settleYielded(ctx context.Context, p identity.Principal, value collaborationrun.ThreadExecution, start time.Time) error {
	wait, memberRootID, activationID, err := s.verifyYieldWait(ctx, value)
	if err != nil {
		return err
	}
	if err = s.waitStopped(ctx, value, value.ConversationID, value.TurnID, "yielded", StageWaitStopped); err != nil {
		return err
	}
	verified, verifiedFound, err := s.readTurnExecution(ctx, p, value, value.ConversationID, value.TurnID, StageVerifyPostExit)
	if err != nil {
		return err
	}
	if !verifiedFound || verified.Status != "yielded" {
		return wrapError(StageVerifyPostExit, "post_exit_status_changed", collaborationrun.ErrExecutionUnverifiable)
	}
	if _, err = s.validateChildExecution(ctx, p, value, verified, StageVerifyPostExit, false); err != nil {
		return err
	}
	rawUsage, err := marshalUsage(verified.Usage)
	if err != nil {
		return wrapError(StageExtractUsage, classifyError(err), err)
	}
	return s.commitYielded(ctx, value, wait, memberRootID, activationID, rawUsage, verified.StoppedAt, start)
}

func (s *Settler) verifyYieldWait(ctx context.Context, value collaborationrun.ThreadExecution) (api.ThreadMemberWait, string, string, error) {
	if s.cfg.WaitInspector == nil {
		return api.ThreadMemberWait{}, "", "", wrapError(StageVerifyWait, "missing_wait_inspector", collaborationrun.ErrAuthorityDependency)
	}
	wait, err := s.cfg.WaitInspector.GetThreadMemberWait(ctx, value.OwnerUserID, value.WorkspaceID, value.ConversationID, value.TurnID)
	if errors.Is(err, workspaceagent.ErrNotFound) {
		return api.ThreadMemberWait{}, "", "", wrapError(StageVerifyWait, "wait_record_missing", collaborationrun.ErrExecutionUnverifiable)
	}
	if err != nil {
		return api.ThreadMemberWait{}, "", "", wrapError(StageVerifyWait, classifyError(err), err)
	}
	if !validYieldWait(value, wait) {
		return api.ThreadMemberWait{}, "", "", wrapError(StageVerifyWait, "wait_binding_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	memberRootID, activationID, err := s.cfg.Repo.FindMemberRootForTurn(ctx, value.OwnerUserID, value.WorkspaceID, value.ConversationID, value.TurnID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return api.ThreadMemberWait{}, "", "", wrapError(StageVerifyWait, "member_root_missing", collaborationrun.ErrExecutionUnverifiable)
	}
	if err != nil {
		return api.ThreadMemberWait{}, "", "", wrapError(StageVerifyWait, classifyError(err), err)
	}
	return wait, memberRootID, activationID, nil
}

func validYieldWait(value collaborationrun.ThreadExecution, wait api.ThreadMemberWait) bool {
	if wait.WaitID == "" || len(wait.InvocationIDs) == 0 {
		return false
	}
	if wait.WorkspaceID != value.WorkspaceID || wait.ConversationID != value.ConversationID || wait.TurnID != value.TurnID {
		return false
	}
	if value.WorkItemID != "" {
		return wait.WorkItemID == value.WorkItemID && wait.ExecutionGeneration == value.ExecutionGeneration && wait.RequirementsRevision == value.RequirementsRevision
	}
	return true
}

func (s *Settler) commitYielded(ctx context.Context, value collaborationrun.ThreadExecution, wait api.ThreadMemberWait, memberRootID, activationID string, rawUsage json.RawMessage, stoppedAt *time.Time, start time.Time) error {
	err := s.cfg.Repo.SettleYieldedThreadExecution(ctx, collaborationrun.SettleYieldedThreadInput{
		ThreadExecutionID:    value.ID,
		ExpectedRevision:     value.Revision,
		Usage:                rawUsage,
		WaitID:               wait.WaitID,
		MemberRootID:         memberRootID,
		ActivationID:         activationID,
		OwnerUserID:          value.OwnerUserID,
		WorkspaceID:          value.WorkspaceID,
		ParentConversationID: value.ParentConversationID,
		ConversationID:       value.ConversationID,
		SourceTurnID:         value.SourceTurnID,
		TurnID:               value.TurnID,
		WorkItemID:           value.WorkItemID,
		ExecutionGeneration:  value.ExecutionGeneration,
		RequirementsRevision: value.RequirementsRevision,
		InvocationIDs:        wait.InvocationIDs,
	})
	if errors.Is(err, collaborationrun.ErrConflict) {
		current, readErr := s.cfg.Repo.ThreadExecution(ctx, value.ID)
		if readErr == nil && current.State == collaborationrun.ThreadTerminal && current.TerminalStatus == "yielded" {
			return nil
		}
	}
	if err != nil {
		return wrapError(StageCommitSettlement, classifyError(err), err)
	}
	logSettled(ctx, value, "yielded", stoppedAt, time.Since(start))
	return nil
}

func isWaitResumeStartKey(startKey string) bool {
	return strings.HasPrefix(startKey, "wait-resume-")
}
