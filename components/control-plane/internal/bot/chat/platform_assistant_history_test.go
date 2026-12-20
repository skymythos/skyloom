package workspaceagent_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestPlatformAssistantHistoryProjectsOnlyScopedSafeSummary(t *testing.T) {
	now := time.Now().UTC()
	p := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}
	c := workspaceagent.Conversation{ID: "conversation", WorkspaceID: "workspace", UserID: "owner"}
	source := workspaceagent.PlatformAssistantAssignment().Source
	source.Content = "private-instruction"
	base := api.Turn{ID: "builtin", ConversationID: c.ID, WorkspaceID: c.WorkspaceID, UserID: c.UserID, Status: "succeeded", CreatedAt: now, UpdatedAt: now, Text: "private-body", Instructions: &api.InstructionSnapshot{Sources: []api.InstructionSource{source}}}
	foreign := base
	foreign.ID, foreign.UserID, foreign.CreatedAt = "foreign", "other", now.Add(time.Minute)
	otherWorkspace := base
	otherWorkspace.ID, otherWorkspace.WorkspaceID, otherWorkspace.CreatedAt = "foreign-workspace", "other", now.Add(2*time.Minute)
	otherConversation := base
	otherConversation.ID, otherConversation.ConversationID, otherConversation.CreatedAt = "foreign-conversation", "other", now.Add(3*time.Minute)
	ordinary := base
	ordinary.ID, ordinary.CreatedAt = "ordinary", now.Add(4*time.Minute)
	ordinary.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "employee_assignment", ID: "other", Name: "平台助手", Version: "1", Enabled: true}}}
	detail := workspaceagent.ConversationDetail{Conversation: c, HistoryObservations: &api.HistoryObservations{Version: 1, Turns: []api.Turn{base, foreign, otherWorkspace, otherConversation, ordinary}}}
	out, err := (&workspaceagent.Application{}).ProjectHistoryObservationsForTest(t.Context(), p, detail)
	if err != nil || out.HistoryObservations != nil || len(out.BuiltinEmployees) != 1 || out.BuiltinEmployees[0].TurnID != "builtin" || out.BuiltinEmployees[0].EmployeeID != workspaceagent.PlatformAssistantEmployeeID {
		t.Fatalf("bad projection: %+v %v", out, err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-instruction", "private-body", "historyObservations"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("exposed internal evidence: %s", secret)
		}
	}
	if got := workspaceagent.BuiltinEmployeeObservations(identity.Principal{SubjectID: "other", WorkspaceIDs: []string{"workspace"}}, c, []workspaceagent.Turn{{ID: "builtin", UserID: "owner", WorkspaceID: "workspace", ConversationID: c.ID, CreatedAt: now, Instructions: base.Instructions}}); len(got) != 0 {
		t.Fatalf("foreign principal saw builtin: %+v", got)
	}
}
