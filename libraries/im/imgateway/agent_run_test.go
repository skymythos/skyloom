package imgateway

import "testing"

func TestValidAgentRunControlShapes(t *testing.T) {
	event := func(action string, control ControlAction) CardActionEvent {
		return CardActionEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalMessageID: "message", SenderExternalID: "sender", Action: CardAction{Action: action, ReplyID: "agent-run:1", Control: &control}}
	}
	for _, test := range []struct {
		name    string
		action  string
		control ControlAction
		valid   bool
	}{
		{"refresh", AgentRunRefresh, ControlAction{Value: "run-1", ViewVersion: 3}, true},
		{"approve", AgentRunApprove, ControlAction{Value: "run-1:review", ViewVersion: 3}, true},
		{"reject", AgentRunReject, ControlAction{Value: "run-1:review", ViewVersion: 3}, true},
		{"refresh with wait", AgentRunRefresh, ControlAction{Value: "run-1:review", ViewVersion: 3}, false},
		{"approve without node", AgentRunApprove, ControlAction{Value: "run-1:", ViewVersion: 3}, false},
		{"approve without run", AgentRunApprove, ControlAction{Value: ":review", ViewVersion: 3}, false},
		{"missing value", AgentRunRefresh, ControlAction{ViewVersion: 3}, false},
		{"missing version", AgentRunRefresh, ControlAction{Value: "run-1"}, false},
		{"session revision", AgentRunRefresh, ControlAction{Value: "run-1", ViewVersion: 3, Revision: 1}, false},
		{"draft field", AgentRunRefresh, ControlAction{Value: "run-1", ViewVersion: 3, DraftID: "d"}, false},
		{"values", AgentRunApprove, ControlAction{Value: "run-1:review", ViewVersion: 3, Values: []string{"x"}}, false},
		{"unknown action", "agent_run_cancel", ControlAction{Value: "run-1", ViewVersion: 3}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ValidCardAction(event(test.action, test.control)); got != test.valid {
				t.Fatalf("ValidCardAction = %v, want %v", got, test.valid)
			}
		})
	}
}
