package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type cloneResultWorkspace struct {
	blockingCloneWorkspace
	failure error
	budget  *string
}

func (w cloneResultWorkspace) CloneRepository(_ context.Context, _ identity.Principal, request workspace.RepositoryCloneRequest, _ workspace.RepositoryCloneCredential) (workspace.RepositoryCloneResult, error) {
	if w.budget != nil {
		*w.budget = request.BudgetTotal
	}
	return workspace.RepositoryCloneResult{Path: "repositories/repo"}, w.failure
}

type cloneCompletionTransport struct {
	completion api.Request
	requests   []api.Request
}

func (r *cloneCompletionTransport) CallAgentConversation(_ context.Context, _ string, q api.Request) (api.Response, error) {
	r.requests = append(r.requests, q)
	if q.Operation == "clone.list" {
		return api.Response{Data: []byte(`[]`)}, nil
	}
	if q.Operation == "clone.create" {
		var record workspaceagent.RepositoryCloneRecord
		_ = json.Unmarshal(q.Value, &record)
		data, err := json.Marshal(map[string]any{"record": record, "fresh": false})
		return api.Response{Data: data}, err
	}
	if q.Operation == "clone.complete" {
		r.completion = q
	}
	return api.Response{Data: []byte(`{"fresh":false}`)}, nil
}

func TestLocalCloneDispatcherPreservesFailureCode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		code    string
	}{
		{"network", workspace.ErrCloneNetwork, "chat.repository_clone_network"},
		{"authentication", workspace.ErrCloneAuthentication, "chat.repository_clone_authentication"},
		{"timeout", workspace.ErrCloneTimeout, "chat.repository_clone_timeout"},
		{"success", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turns, _ := workspaceagent.New(chattest.NewMemoryRepository())
			contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemorySnapshotForCloneTest()})
			app, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
			budget := ""
			_ = app.SetConversationWorkspace(&cloneResultWorkspace{failure: tc.failure, budget: &budget})
			_ = app.SetCloneProfileReader(&cloneProfilesFixture{minutes: map[string]int{"user-a": 45}})
			accepted, err := turns.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "clone", IdempotencyKey: "turn-clone", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAgentSession, CreateConversation: true})
			if err != nil {
				t.Fatal(err)
			}
			transport := &cloneCompletionTransport{}
			repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: transport})
			repo.SetCloneDispatcher(app, clonePrincipalResolver{identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}})
			repo.CloneDispatchForTest()(workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "job", Path: "repositories/repo"}, UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, URL: "https://git.example.test/team/repo.git"})
			if budget != "15m0s" {
				t.Fatalf("legacy frozen budget=%q", budget)
			}
			wantState := workspaceagent.RepositoryCloneFailed
			if tc.failure == nil {
				wantState = workspaceagent.RepositoryCloneSucceeded
			}
			if transport.completion.Operation != "clone.complete" || transport.completion.Title != tc.code || transport.completion.Status != wantState {
				t.Fatalf("completion status/code=%s/%s", transport.completion.Status, transport.completion.Title)
			}
		})
	}
}
