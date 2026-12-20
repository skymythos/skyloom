package agentconversation

import (
	"context"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestQueuedTurnUsesFrozenProjectInstructionsAndKeepsLegacyBehavior(t *testing.T) {
	t.Parallel()
	for _, frozen := range []bool{false, true} {
		name := "legacy"
		if frozen {
			name = "frozen"
		}
		t.Run(name, func(t *testing.T) {
			store := openTest(t)
			executor := &memberContextExecutor{}
			server, err := NewServer(context.Background(), store, 7, executor)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			project := createProjectFixture(t, store, "project-frozen")
			accepted := fixture("project-instructions")
			accepted.Conversation.ProjectID = project.ID
			initialContext := ""
			if frozen {
				accepted.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "project", ID: project.ID, Content: project.Instructions, Enabled: true}}}
				initialContext = project.Instructions
			}
			if _, _, err := store.Accept(t.Context(), accepted, "accept"); err != nil {
				t.Fatal(err)
			}
			project = currentProjectFixture(t, store, project.ID)
			changed := project
			changed.Instructions = "排队后修改的新规则"
			if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "update", ExpectedRevision: project.Revision, Value: encode(changed)}); err != nil {
				t.Fatal(err)
			}
			runTurnForTest(server, native.RunRequest{WorkspaceID: "workspace", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, Context: initialContext, Prompt: accepted.Message.Text, ActionMode: "automatic", TimeoutSeconds: 10})
			got := executor.request.Context
			if frozen {
				if !strings.Contains(got, project.Instructions) || strings.Contains(got, changed.Instructions) {
					t.Fatalf("queued frozen rules changed: %s", got)
				}
			} else if !strings.Contains(got, changed.Instructions) {
				t.Fatalf("legacy project context missing: %s", got)
			}
		})
	}
}
