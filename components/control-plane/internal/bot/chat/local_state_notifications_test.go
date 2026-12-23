package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type stateNotificationTransport struct {
	request api.Request
	value   api.StateChangeSnapshot
}

func (s *stateNotificationTransport) CallAgentConversation(_ context.Context, _ string, request api.Request) (api.Response, error) {
	s.request = request
	data, err := json.Marshal(s.value)
	return api.Response{Data: data}, err
}

func TestWatchLocalStateChangesUsesBaselineThenWatchAndRejectsMalformedScope(t *testing.T) {
	transport := &stateNotificationTransport{value: api.StateChangeSnapshot{SourceEpoch: "source", RuntimeGeneration: 7, WorkspaceID: "workspace", Versions: []api.StateChangeVersion{
		{Topic: "chat.projects", Version: 1}, {Topic: "chat.conversations", Version: 2}, {Topic: "chat.threads", Version: 3}, {Topic: "chat.roles", Version: 4},
	}}}
	repository := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: transport})
	baseline, err := repository.WatchLocalStateChanges(t.Context(), "owner", "workspace", nil)
	if err != nil || transport.request.Operation != api.OperationStateSnapshot {
		t.Fatalf("baseline: %+v %v", baseline, err)
	}
	if _, err = repository.WatchLocalStateChanges(t.Context(), "owner", "workspace", &baseline); err != nil || transport.request.Operation != api.OperationStateWatch {
		t.Fatalf("watch: %+v %v", transport.request, err)
	}
	for _, mutate := range []func(*api.StateChangeSnapshot){
		func(s *api.StateChangeSnapshot) { s.WorkspaceID = "another-workspace" },
		func(s *api.StateChangeSnapshot) { s.RuntimeGeneration = 0 },
		func(s *api.StateChangeSnapshot) { s.SourceEpoch = "" },
		func(s *api.StateChangeSnapshot) { s.Versions = s.Versions[:3] },
		func(s *api.StateChangeSnapshot) { s.Versions[0].Topic = s.Versions[1].Topic },
	} {
		transport.value = baseline
		transport.value.Versions = append([]api.StateChangeVersion(nil), baseline.Versions...)
		mutate(&transport.value)
		if _, err = repository.WatchLocalStateChanges(t.Context(), "owner", "workspace", nil); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
			t.Fatalf("invalid baseline accepted: %+v %v", transport.value, err)
		}
	}
}
