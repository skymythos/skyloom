package botchannel

import (
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestAssistantConfirmationChecksPersistedOwnerBoundaryAndProposal(t *testing.T) {
	turn := &AssistantTurn{ID: "turn", Version: 4, State: "confirmation_required", ReplyID: "reply", Pending: &AssistantPreparedOperation{ID: "proposal", ExpiresAt: time.Now().Add(time.Minute)}}
	session := Session{Mode: "assistant", AssistantTurn: turn}
	view := turn.View()
	reply := Reply{ID: "reply", Session: &session, View: &imgateway.ConversationView{Assistant: view}}
	action := imgateway.CardAction{Action: "assistant_confirm", ReplyID: "reply", Control: &imgateway.ControlAction{Value: "proposal", Revision: 4}}
	if err := authorizeAssistantControl(reply, session, action, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"proposal", "revision", "context", "mode", "expired", "completed"} {
		t.Run(name, func(t *testing.T) {
			current := session
			current.AssistantTurn = turn.Clone()
			changed := action
			c := *action.Control
			changed.Control = &c
			switch name {
			case "proposal":
				c.Value = "another"
			case "revision":
				c.Revision = 3
			case "context":
				current.ContextEpoch++
			case "mode":
				current.Mode = "fusion-bot"
			case "expired":
				current.AssistantTurn.Pending.ExpiresAt = time.Now().Add(-time.Minute)
			case "completed":
				current.AssistantTurn.State = "completed"
			}
			if err := authorizeAssistantControl(reply, current, changed, true); err == nil {
				t.Fatal("accepted stale or changed confirmation")
			}
		})
	}
}
