package workspaceagent

import (
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestScheduleReportScopeRequiresOriginalTurnInput(t *testing.T) {
	scope := skybotScheduleToolScope{UserID: "owner", WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "turn"}
	root := api.Accept{
		Conversation: api.Conversation{ID: "conversation", UserID: "owner", WorkspaceID: "workspace"},
		Turn:         api.Turn{ID: "turn", MessageID: "root-input"},
		Message:      api.Message{ID: "root-input", ConversationID: "conversation", TurnID: "turn", Role: "user", Text: "Autonomous check\n<schedule_run_id>original</schedule_run_id>"},
	}
	source := scheduleRootReportSource(root, scope)
	if !source.Valid() || source.RunID != "original" || source.MessageID != "root-input" {
		t.Fatalf("source = %+v", source)
	}
	root.Message.ID = "shared-input"
	root.Message.Text = "Second check\n<schedule_run_id>shared</schedule_run_id>"
	if source := scheduleRootReportSource(root, scope); source.Valid() {
		t.Fatalf("shared input inherited report scope: %+v", source)
	}
}
