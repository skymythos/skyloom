package application

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/runtimebridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type uncommittedContractMembers struct {
	contractMemberList
	reads int
}

func (r *uncommittedContractMembers) List(context.Context, identity.Principal, string, string) (collaboration.ConversationState, error) {
	r.reads++
	return collaboration.ConversationState{}, collaboration.ErrNotFound
}

func TestNewConversationToolAdmissionDoesNotRequireStoredConversation(t *testing.T) {
	t.Parallel()
	members := &uncommittedContractMembers{}
	bridge := webLedBridge{auto: &roleAutoRuntime{roles: members}}
	resolver, err := runtimebridge.New(&collaboration.Service{})
	if err != nil {
		t.Fatal(err)
	}
	resolver.AttachLed(bridge)
	principal := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}
	conversation := api.Conversation{ID: "new-conversation", Type: "agent_session", UserID: principal.SubjectID, WorkspaceID: "workspace", ProjectID: "project", AgentBotID: workspaceagent.FusionBotAgentID}
	for _, agentID := range []string{workspaceagent.FusionBotAgentID, "role-developer", ""} {
		conversation.AgentBotID = agentID
		tools, _, resolveErr := resolver.ResolveNewConversationTools(t.Context(), principal, conversation, "first-turn")
		if resolveErr != nil {
			t.Fatalf("first turn for %q: %v", agentID, resolveErr)
		}
		first := tools[0].Definition().ProviderName()
		want := "role_agent_members__v1"
		if agentID == workspaceagent.FusionBotAgentID {
			want = "skymythos_role_search__v1"
		}
		if first != want || members.reads != 0 {
			t.Fatalf("agent=%q tools=%q reads=%d", agentID, first, members.reads)
		}
	}
	_, _, err = resolver.ResolveTurnTools(t.Context(), principal, conversation.WorkspaceID, conversation.ID, "later-turn")
	if !errors.Is(err, collaboration.ErrNotFound) || members.reads != 1 {
		t.Fatalf("existing conversation read failure was hidden: %v, reads=%d", err, members.reads)
	}
}

func TestNewConversationToolAdmissionRejectsInvalidOwnerAndScope(t *testing.T) {
	t.Parallel()
	bridge := webLedBridge{auto: &roleAutoRuntime{roles: &uncommittedContractMembers{}}}
	resolver, _ := runtimebridge.New(&collaboration.Service{})
	resolver.AttachLed(bridge)
	principal := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}
	base := api.Conversation{ID: "new-conversation", Type: "agent_session", UserID: principal.SubjectID, WorkspaceID: "workspace", AgentBotID: workspaceagent.FusionBotAgentID}
	for _, scenario := range []string{"other-owner", "other-workspace", "assistant", "empty-conversation", "empty-turn"} {
		t.Run(scenario, func(t *testing.T) {
			conversation, turn := base, "first-turn"
			switch scenario {
			case "other-owner":
				conversation.UserID = "other"
			case "other-workspace":
				conversation.WorkspaceID = "other-workspace"
			case "assistant":
				conversation.Type = "assistant"
			case "empty-conversation":
				conversation.ID = ""
			case "empty-turn":
				turn = ""
			}
			_, _, err := resolver.ResolveNewConversationTools(t.Context(), principal, conversation, turn)
			if !errors.Is(err, collaboration.ErrForbidden) {
				t.Fatalf("invalid admission allowed: %v", err)
			}
		})
	}
}
