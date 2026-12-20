package workspaceagent_test

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type creationBindingResolver struct {
	denied bool
	calls  int
}

func (r *creationBindingResolver) ResolveRepositoryCloneCredential(context.Context, string, string, string) (conversationworkspace.RepositoryCloneCredential, error) {
	return conversationworkspace.RepositoryCloneCredential{Username: "git", Token: "execution-only-secret"}, nil
}
func (r *creationBindingResolver) ResolveRepositoryBinding(_ context.Context, p iam.Principal, b api.RepositoryBinding) (api.RepositoryBinding, error) {
	r.calls++
	if r.denied || p.SubjectID != "user-a" {
		return api.RepositoryBinding{}, workspaceagent.ErrForbidden
	}
	return api.RepositoryBinding{ConnectorID: b.ConnectorID, RepositoryURL: b.RepositoryURL, FullName: "team/repository", Provider: "github"}, nil
}

type creationFailQueue struct {
	*memoryCloneJobs
	fail bool
}

func (q *creationFailQueue) CreateRepositoryClone(ctx context.Context, v workspaceagent.RepositoryCloneRecord, limit int) (workspaceagent.RepositoryCloneRecord, error) {
	if q.fail {
		return workspaceagent.RepositoryCloneRecord{}, workspaceagent.ErrCapabilityUnavailable
	}
	return q.memoryCloneJobs.CreateRepositoryClone(ctx, v, limit)
}

func TestRepositoryBindingsPreserveNamesAndLegacyReplay(t *testing.T) {
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{RepositoryCredentials: &creationBindingResolver{}, RepositoryCloneJobs: &memoryCloneJobs{}})
	principal := iam.Principal{SubjectID: "user-a"}
	input := []api.RepositoryBinding{
		{ConnectorID: "company", RepositoryURL: "https://git.example/OwnerA/MyRepo.git"},
		{ConnectorID: "company", RepositoryURL: "https://git.example/OwnerB/MyRepo.git"},
	}
	bindings, err := app.ResolveRepositoryBindingsForTest(t.Context(), principal, input)
	if err != nil {
		t.Fatal(err)
	}
	if bindings[0].Directory == bindings[1].Directory || path.Base(bindings[0].Directory) != "MyRepo" || path.Base(bindings[1].Directory) != "MyRepo" {
		t.Fatalf("repository paths=%+v", bindings)
	}
	legacy := append([]api.RepositoryBinding(nil), bindings...)
	for i := range legacy {
		legacy[i].Directory = strings.SplitN(legacy[i].Directory, "/", 2)[0]
	}
	if !workspaceagent.SameRepositoryBindings(legacy, bindings) {
		t.Fatal("legacy binding cannot be replayed")
	}
	legacy[0].ConnectorID = "different"
	if workspaceagent.SameRepositoryBindings(legacy, bindings) {
		t.Fatal("different binding accepted on replay")
	}
}

func TestSingleCreationValidatesAndPersistsManyRepositoriesAndRecoversQueueFailure(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	turns, _ := workspaceagent.New(repository)
	workspace := &fakeConversationWorkspace{}
	resolver := &creationBindingResolver{}
	queue := &creationFailQueue{memoryCloneJobs: &memoryCloneJobs{}, fail: true}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: turns, Workspace: workspace, AgentSessions: workspaceagent.BuiltinAgentSessionResolver{}, RepositoryCredentials: resolver, RepositoryCloneJobs: queue})
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	req := workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace-a", IdempotencyKey: "with-repositories"}
	for i := range 3 {
		req.Repositories = append(req.Repositories, api.RepositoryBinding{ConnectorID: "company", RepositoryURL: fmt.Sprintf("https://git.example/team/repo-%d.git", i), Directory: "forged", Provider: "forged"})
	}
	if _, err := app.PrepareConversation(t.Context(), principal, req); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("queue failure reported success: %v", err)
	}
	queue.fail = false
	got, err := app.PrepareConversation(t.Context(), principal, req)
	if err != nil || got.Conversation.ProjectID != "" || len(got.Conversation.Repositories) != 3 || len(queue.jobs) != 3 || workspace.prepareCalls != 1 {
		t.Fatalf("recovery: %+v jobs=%d prepared=%d err=%v", got, len(queue.jobs), workspace.prepareCalls, err)
	}
	for _, b := range got.Conversation.Repositories {
		if b.Provider != "github" || b.Directory == "forged" {
			t.Fatalf("trusted user metadata: %+v", b)
		}
	}
	replay, err := app.PrepareConversation(t.Context(), principal, req)
	if err != nil || replay.Conversation.ID != got.Conversation.ID || len(queue.jobs) != 3 {
		t.Fatalf("replay: %+v %v jobs=%d", replay, err, len(queue.jobs))
	}
	listed, listErr := app.ListConversationRepositoryClones(t.Context(), principal, req.WorkspaceID, got.Conversation.ID)
	if listErr != nil || len(listed) != 3 {
		t.Fatalf("clone list: %+v %v", listed, listErr)
	}
	for _, job := range listed {
		if job.RetryInput == nil || job.Path != "repositories/"+job.RetryInput.Directory || job.RetryInput.ConnectorID != "company" {
			t.Fatalf("missing durable retry input: %+v", job)
		}
	}
	req.Repositories[0].ConnectorID = "other"
	if _, err = app.PrepareConversation(t.Context(), principal, req); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("changed replay accepted: %v", err)
	}
	resolver.denied = true
	req.IdempotencyKey = "denied"
	if _, err = app.PrepareConversation(t.Context(), principal, req); !errors.Is(err, workspaceagent.ErrForbidden) || workspace.prepareCalls != 1 {
		t.Fatalf("remote denial created workspace: %v calls=%d", err, workspace.prepareCalls)
	}
}
