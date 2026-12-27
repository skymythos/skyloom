package threadsettlement

import (
	"context"
	"encoding/json"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type SettlementEvidence struct {
	Execution      api.TurnExecution
	WorkBinding    workspaceagent.ThreadWorkBinding
	RawUsage       json.RawMessage
	TerminalStatus string
}

func (s *Settler) InspectEvidence(ctx context.Context, value collaborationrun.ThreadExecution) (SettlementEvidence, error) {
	if s.cfg.Authority == nil || s.cfg.PinTarget == nil {
		return SettlementEvidence{}, wrapError(StageVerifyAuthority, "authority_dependency", collaborationrun.ErrAuthorityDependency)
	}
	p, err := s.cfg.Authority(ctx, value.OwnerUserID, value.WorkspaceID)
	if err != nil {
		return SettlementEvidence{}, wrapError(StageVerifyAuthority, classifyError(err), err)
	}
	ctx = identity.WithPrincipal(ctx, p)
	ctx, err = s.cfg.PinTarget(ctx, value.OwnerUserID, value.Target)
	if err != nil {
		return SettlementEvidence{}, wrapError(StagePinTarget, classifyError(err), err)
	}
	exec, found, err := s.readTurnExecution(ctx, p, value, value.ConversationID, value.TurnID, StageInspectTurn)
	if err != nil {
		return SettlementEvidence{}, err
	}
	if !found {
		return SettlementEvidence{}, wrapError(StageInspectTurn, "turn_missing", collaborationrun.ErrExecutionUnverifiable)
	}
	binding, err := s.validateChildExecution(ctx, p, value, exec, StageInspectTurn, false)
	if err != nil {
		return SettlementEvidence{}, err
	}
	rawUsage, err := marshalUsage(exec.Usage)
	if err != nil {
		return SettlementEvidence{}, wrapError(StageExtractUsage, classifyError(err), err)
	}
	return SettlementEvidence{Execution: exec, WorkBinding: binding, RawUsage: rawUsage, TerminalStatus: exec.Status}, nil
}
