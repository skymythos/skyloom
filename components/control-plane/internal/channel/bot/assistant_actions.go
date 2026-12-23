package botchannel

import (
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func authorizeAssistantControl(original Reply, current Session, action imgateway.CardAction, ingress bool) error {
	view, control := original.View.Assistant, action.Control
	turn := current.AssistantTurn
	if view == nil || view.Confirmation == nil || turn == nil || turn.Pending == nil {
		return imgateway.ErrConflict
	}
	if !assistantControlBoundary(original, current) {
		return imgateway.ErrConflict
	}
	if view.Confirmation.ID != control.Value || turn.Pending.ID != control.Value || view.Version != control.Revision {
		return imgateway.ErrConflict
	}
	if !assistantProposalReady(turn, control) {
		return imgateway.ErrConflict
	}
	return nil
}

func assistantControlBoundary(original Reply, current Session) bool {
	turn := current.AssistantTurn
	return sameConversationBoundary(current, *original.Session) && current.Mode == "assistant" && turn.ID == original.View.Assistant.TurnID && turn.ReplyID == original.ID && turn.ContextEpoch == current.ContextEpoch
}

func assistantProposalReady(turn *AssistantTurn, control *imgateway.ControlAction) bool {
	return turn.State == "confirmation_required" && turn.Version == control.Revision && time.Now().UTC().Before(turn.Pending.ExpiresAt)
}
