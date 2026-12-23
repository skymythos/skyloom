package agentconversation

import (
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestRunnerDispatchVersionedGrantCompatibility(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	var allowed atomic.Bool
	allowed.Store(true)
	endpoint := sessionToolAuthorization(t, &allowed)
	base := []string{native.SessionToolSkillRead, native.SessionToolPresentUI, native.SessionToolAskUser}
	project := []string{native.SessionToolProjectMemoryRecall, native.SessionToolProjectMemoryRemember, native.SessionToolProjectThreadGet, native.SessionToolProjectThreadDeliveryGet, native.SessionToolProjectThreadDeliveryCapture, native.SessionToolProjectThreadReview}
	dispatch := []string{native.SessionToolProjectThreadDispatch, native.SessionToolProjectThreadDispatchGet, native.SessionToolProjectThreadDispatchStop}
	server := &Server{store: f.store, generation: 7}
	for _, test := range []struct {
		name          string
		version       int
		names         []string
		withAuthority bool
	}{
		{"v1", native.SessionToolsVersion, base, false},
		{"v2", native.SessionToolsProjectVersion, append(append([]string{}, base...), project...), false},
		{"v3", native.SessionToolsDispatchVersion, dispatch, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			grant := &native.SessionTools{Version: test.version, Tools: test.names, Authorization: endpoint}
			if test.withAuthority {
				grant.Dispatch = &f.authority
			}
			request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 7, SessionTools: grant})
			if err != nil {
				t.Fatal(err)
			}
			defer closeTools()
			found := map[string]bool{}
			for _, local := range request.MCPServers {
				client := sessionToolClient(t, local)
				directory, err := client.ListTools(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, tool := range directory.Tools {
					found[tool.Name] = true
				}
			}
			if len(found) != len(test.names) {
				t.Fatalf("unexpected directory: %+v", found)
			}
			for _, name := range test.names {
				if !found[name] {
					t.Fatalf("missing %s: %+v", name, found)
				}
			}
			if !test.withAuthority && (found[native.SessionToolProjectThreadDispatch] || found[native.SessionToolProjectThreadDispatchGet] || found[native.SessionToolProjectThreadDispatchStop]) {
				t.Fatal("dispatch appeared in legacy grant")
			}
		})
	}
	for _, version := range []int{native.SessionToolsVersion, native.SessionToolsProjectVersion} {
		grant := &native.SessionTools{Version: version, Tools: dispatch, Authorization: endpoint}
		if _, _, err := server.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 7, SessionTools: grant}); err == nil {
			t.Fatalf("v%d accepted dispatch", version)
		}
	}
}
