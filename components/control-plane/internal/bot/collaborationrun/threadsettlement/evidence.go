package threadsettlement

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Settler) readTurnExecution(ctx context.Context, p identity.Principal, value collaborationrun.ThreadExecution, conversationID, turnID, stage string) (api.TurnExecution, bool, error) {
	if s.cfg.Inspector != nil {
		exec, err := s.cfg.Inspector.GetThreadTurnExecution(ctx, value.OwnerUserID, value.WorkspaceID, conversationID, turnID)
		if errors.Is(err, workspaceagent.ErrNotFound) {
			return api.TurnExecution{}, false, nil
		}
		if err == nil {
			return exec, true, nil
		}
		if !errors.Is(err, workspaceagent.ErrInvalid) {
			return api.TurnExecution{}, false, wrapError(stage, classifyError(err), err)
		}
	}
	if s.cfg.Fallback == nil {
		return api.TurnExecution{}, false, wrapError(stage, "missing_evidence_reader", collaborationrun.ErrAuthorityDependency)
	}
	return s.readFallbackEvidence(ctx, p, value, conversationID, turnID, stage)
}

func (s *Settler) readFallbackEvidence(ctx context.Context, p identity.Principal, value collaborationrun.ThreadExecution, conversationID, turnID, stage string) (api.TurnExecution, bool, error) {
	detail, err := s.cfg.Fallback.GetConversationEvidence(ctx, p, value.WorkspaceID, conversationID)
	if errors.Is(err, workspaceagent.ErrNotFound) {
		return api.TurnExecution{}, false, nil
	}
	if err != nil {
		return api.TurnExecution{}, false, wrapError(stage, classifyError(err), err)
	}
	gen, err := validateFallbackConversation(detail.Conversation, value, conversationID, stage)
	if err != nil {
		return api.TurnExecution{}, false, err
	}
	turn := findTurn(detail.Turns, turnID)
	if turn == nil {
		return api.TurnExecution{}, false, nil
	}
	usage, err := s.projectFallbackUsage(detail.Events, turnID, stage)
	if err != nil {
		return api.TurnExecution{}, false, err
	}
	return api.TurnExecution{
		UserID:               turn.UserID,
		WorkspaceID:          turn.WorkspaceID,
		ConversationID:       turn.ConversationID,
		TurnID:               turn.ID,
		ThreadID:             detail.Conversation.ThreadID,
		ParentConversationID: detail.Conversation.ParentConversationID,
		ThreadSourceTurnID:   turn.ThreadSourceTurnID,
		Status:               string(turn.Status),
		Revision:             turn.Revision,
		RuntimeGeneration:    gen,
		Usage:                usage,
	}, true, nil
}

func validateFallbackConversation(conv workspaceagent.Conversation, value collaborationrun.ThreadExecution, conversationID, stage string) (uint64, error) {
	if conv.ID != conversationID || conv.UserID != value.OwnerUserID || conv.WorkspaceID != value.WorkspaceID {
		return 0, wrapError(stage, "binding_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	if value.Target.Generation <= 0 {
		return 0, wrapError(stage, "generation_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	gen := uint64(value.Target.Generation)
	if conv.EnvironmentGeneration != 0 && conv.EnvironmentGeneration != gen {
		return 0, wrapError(stage, "generation_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	return gen, nil
}

func (s *Settler) projectFallbackUsage(events []workspaceagent.Event, turnID, stage string) ([]api.TurnUsage, error) {
	if s.cfg.ProjectUsage == nil {
		return nil, wrapError(stage, "missing_usage_projector", collaborationrun.ErrAuthorityDependency)
	}
	rawUsage, err := s.cfg.ProjectUsage(events, turnID)
	if err != nil {
		return nil, wrapError(stage, "usage_projection_failed", err)
	}
	var usage []api.TurnUsage
	if err = json.Unmarshal(rawUsage, &usage); err != nil {
		return nil, wrapError(stage, "usage_projection_failed", err)
	}
	return usage, nil
}

func findTurn(turns []workspaceagent.Turn, turnID string) *workspaceagent.Turn {
	for i := range turns {
		if turns[i].ID == turnID {
			return &turns[i]
		}
	}
	return nil
}

func (s *Settler) validateChildExecution(ctx context.Context, p identity.Principal, value collaborationrun.ThreadExecution, exec api.TurnExecution, stage string, persist bool) (workspaceagent.ThreadWorkBinding, error) {
	if value.Target.Generation <= 0 || exec.RuntimeGeneration != uint64(value.Target.Generation) {
		return workspaceagent.ThreadWorkBinding{}, wrapError(stage, "generation_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	if exec.UserID != value.OwnerUserID || exec.WorkspaceID != value.WorkspaceID ||
		exec.ConversationID != value.ConversationID || exec.ThreadID != value.ConversationID ||
		exec.ParentConversationID != value.ParentConversationID || exec.ThreadSourceTurnID != value.SourceTurnID ||
		exec.TurnID != value.TurnID {
		return workspaceagent.ThreadWorkBinding{}, wrapError(stage, "binding_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	return s.verifyWorkBinding(ctx, p, value, exec, stage, persist)
}

func (s *Settler) verifyWorkBinding(ctx context.Context, p identity.Principal, value collaborationrun.ThreadExecution, exec api.TurnExecution, stage string, persist bool) (workspaceagent.ThreadWorkBinding, error) {
	if value.WorkItemID != "" {
		if exec.WorkItemID != value.WorkItemID || exec.ExecutionGeneration != value.ExecutionGeneration || exec.RequirementsRevision != value.RequirementsRevision {
			return workspaceagent.ThreadWorkBinding{}, wrapError(stage, "work_binding_mismatch", collaborationrun.ErrExecutionUnverifiable)
		}
		return workspaceagent.ThreadWorkBinding{WorkItemID: value.WorkItemID, ExecutionGeneration: value.ExecutionGeneration, RequirementsRevision: value.RequirementsRevision}, nil
	}
	if !strings.HasPrefix(value.StartKey, "dispatch-submit-") {
		if exec.WorkItemID != "" || exec.ExecutionGeneration != 0 || exec.RequirementsRevision != 0 {
			return workspaceagent.ThreadWorkBinding{}, wrapError(stage, "work_binding_mismatch", collaborationrun.ErrExecutionUnverifiable)
		}
		return workspaceagent.ThreadWorkBinding{}, nil
	}
	return s.corroborateLegacyWorkBinding(ctx, p, value, exec, persist)
}

func (s *Settler) corroborateLegacyWorkBinding(ctx context.Context, p identity.Principal, value collaborationrun.ThreadExecution, exec api.TurnExecution, persist bool) (workspaceagent.ThreadWorkBinding, error) {
	if s.cfg.Corroborator == nil {
		return workspaceagent.ThreadWorkBinding{}, wrapError(StageCorroborateWork, "missing_work_corroborator", collaborationrun.ErrExecutionUnverifiable)
	}
	binding, err := s.cfg.Corroborator.CorroborateThreadExecutionWork(ctx, p, value.WorkspaceID, value.ParentConversationID, value.ConversationID, value.SourceTurnID, value.TurnID, value.StartKey)
	if err != nil {
		return workspaceagent.ThreadWorkBinding{}, wrapCorroborateError(err)
	}
	if !bindingMatchesExecution(exec, binding) {
		return workspaceagent.ThreadWorkBinding{}, wrapError(StageCorroborateWork, "work_binding_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	if persist {
		if err = s.cfg.Repo.RecordThreadExecutionWorkBinding(ctx, value.ID, binding.WorkItemID, binding.ExecutionGeneration, binding.RequirementsRevision); err != nil {
			return workspaceagent.ThreadWorkBinding{}, wrapError(StageCorroborateWork, classifyError(err), err)
		}
	}
	return binding, nil
}

func wrapCorroborateError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return wrapError(StageCorroborateWork, classifyError(err), err)
	}
	return wrapError(StageCorroborateWork, "work_binding_unverifiable", errors.Join(collaborationrun.ErrExecutionUnverifiable, err))
}

func bindingMatchesExecution(exec api.TurnExecution, binding workspaceagent.ThreadWorkBinding) bool {
	return exec.WorkItemID == "" || (exec.WorkItemID == binding.WorkItemID && exec.ExecutionGeneration == binding.ExecutionGeneration && exec.RequirementsRevision == binding.RequirementsRevision)
}

func validateSourceExecution(value collaborationrun.ThreadExecution, exec api.TurnExecution, stage string) error {
	if value.Target.Generation <= 0 || exec.RuntimeGeneration != uint64(value.Target.Generation) {
		return wrapError(stage, "generation_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	if exec.UserID != value.OwnerUserID || exec.WorkspaceID != value.WorkspaceID ||
		exec.ConversationID != value.ParentConversationID || exec.TurnID != value.SourceTurnID {
		return wrapError(stage, "source_binding_mismatch", collaborationrun.ErrExecutionUnverifiable)
	}
	return nil
}

func (s *Settler) waitStopped(ctx context.Context, value collaborationrun.ThreadExecution, conversationID, turnID, status, stage string) error {
	if !isTerminalStatus(status) {
		return wrapError(stage, "nonterminal_status", collaborationrun.ErrExecutionUnverifiable)
	}
	if s.cfg.Stopper == nil {
		return wrapError(stage, "missing_turn_stopper", collaborationrun.ErrAuthorityDependency)
	}
	proof, err := s.cfg.Stopper.WaitThreadTurnStopped(ctx, value.OwnerUserID, value.WorkspaceID, conversationID, turnID)
	if err != nil {
		return wrapError(stage, classifyError(err), err)
	}
	if !validStoppedProof(value.WorkspaceID, conversationID, turnID, status, value.Target.Generation, proof) {
		return wrapError(stage, "invalid_stopped_proof", collaborationrun.ErrExecutionUnverifiable)
	}
	return nil
}

func validStoppedProof(workspaceID, conversationID, turnID, status string, generation int64, proof api.TurnStopped) bool {
	if generation <= 0 {
		return false
	}
	return proof.Stopped && proof.WorkspaceID == workspaceID && proof.ConversationID == conversationID && proof.TurnID == turnID && proof.RuntimeGeneration == uint64(generation) && proof.Status == status
}

func marshalUsage(usage []api.TurnUsage) (json.RawMessage, error) {
	if usage == nil {
		usage = []api.TurnUsage{}
	}
	return json.Marshal(usage)
}

func isTerminalStatus(status string) bool {
	return status == "succeeded" || status == "failed" || status == "canceled" || status == "yielded"
}
