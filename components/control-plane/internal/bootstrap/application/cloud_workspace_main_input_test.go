package application

import (
	"errors"
	"testing"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestCloudGuardMainInputUsesBodyIdentityAndBindsCloudSource(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: integrationOwner, WorkspaceIDs: []string{integrationWorkspace}}
	for _, foreign := range []bool{false, true} {
		t.Run(map[bool]string{false: "authorized", true: "foreign-owner"}[foreign], func(t *testing.T) {
			store := &integrationBindings{values: map[string]executionenvironment.Binding{}}
			guard := cloudWorkspaceGuard{router: &executionenvironment.Router{Store: store}}
			c := api.Conversation{ID: "body-conversation", ProjectID: "body-project", WorkspaceID: integrationWorkspace, UserID: p.SubjectID}
			if foreign {
				c.UserID = "another-user"
			}
			q := api.Request{Operation: api.OperationMainInputAccept, WorkspaceID: integrationWorkspace, ConversationID: "outer-conversation", ProjectID: "outer-project", Accept: &api.Accept{Conversation: c}}
			err := guard.ValidateConversation(t.Context(), p, q)
			if foreign {
				if !errors.Is(err, conversationworkspace.ErrForbidden) || len(store.values) != 0 {
					t.Fatalf("foreign main input crossed guard: %v %+v", err, store.values)
				}
				return
			}
			if err != nil || len(store.values) != 2 {
				t.Fatalf("main input did not persist cloud source bindings: %v %+v", err, store.values)
			}
			if _, ok, err := store.Get(t.Context(), p.SubjectID, "conversation", c.ID); err != nil || !ok {
				t.Fatalf("body conversation was not bound: %v", err)
			}
			if _, ok, _ := store.Get(t.Context(), p.SubjectID, "conversation", "outer-conversation"); ok {
				t.Fatal("outer request forged a different source binding")
			}
		})
	}
}

func TestCloudGuardMainTurnStopMatchesCancelWithoutCreatingBindings(t *testing.T) {
	t.Parallel()
	p := iam.Principal{SubjectID: integrationOwner, WorkspaceIDs: []string{integrationWorkspace}}
	for _, operation := range []string{"cancel", api.OperationMainTurnStop} {
		store := &integrationBindings{values: map[string]executionenvironment.Binding{}}
		guard := cloudWorkspaceGuard{router: &executionenvironment.Router{Store: store}}
		q := api.Request{Operation: operation, WorkspaceID: integrationWorkspace, ConversationID: "main", ProjectID: "project"}
		if err := guard.ValidateConversation(t.Context(), p, q); err != nil || len(store.values) != 0 {
			t.Fatalf("stop created a source binding: %v %+v", err, store.values)
		}
		if err := store.Bind(t.Context(), p.SubjectID, "conversation", "main", executionenvironment.Binding{WorkspaceID: integrationWorkspace, MachineID: integrationMachine}); err != nil {
			t.Fatal(err)
		}
		if err := guard.ValidateConversation(t.Context(), p, q); !errors.Is(err, conversationworkspace.ErrUnavailable) || len(store.values) != 1 {
			t.Fatalf("stop replaced a retired source binding: %v %+v", err, store.values)
		}
	}
}
