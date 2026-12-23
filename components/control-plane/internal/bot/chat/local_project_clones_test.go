package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

func TestLocalProjectCloneCreateAndListNeverRequirePostgres(t *testing.T) {
	transport := &cloneCompletionTransport{}
	// nil PG 在旧分流实现中会失败；新项目仅消费 Sandbox RPC。
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: transport, CloneDispatch: func(workspaceagent.RepositoryCloneRecord) { t.Error("non-fresh job dispatched") }})
	record := workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "job", Path: "repositories/repo"}, UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", RequestID: "request", RequestSHA256: "digest", URL: "https://git.example/repo.git"}
	created, err := repo.CreateRepositoryClone(t.Context(), record, 20)
	if err != nil || created.ID != record.ID || created.BudgetTotal == "" {
		t.Fatalf("create=%+v: %v", created, err)
	}
	if _, err = repo.ListProjectRepositoryClones(t.Context(), record.UserID, record.WorkspaceID, record.ProjectID, ""); err != nil {
		t.Fatal(err)
	}
	want := []string{"clone.create", "clone.list"}
	if len(transport.requests) != len(want) {
		t.Fatalf("requests=%+v", transport.requests)
	}
	for i, q := range transport.requests {
		if q.Operation != want[i] || q.ProjectID != record.ProjectID || q.ConversationID != "" || q.WorkspaceID != record.WorkspaceID {
			t.Fatalf("wrong project scope: %+v", q)
		}
	}
}

type localProjectCloneWorkspace struct {
	workspaceagent.ConversationWorkspaceService
	request workspace.RepositoryCloneRequest
}

func (w *localProjectCloneWorkspace) CloneRepository(_ context.Context, _ identity.Principal, q workspace.RepositoryCloneRequest, _ workspace.RepositoryCloneCredential) (workspace.RepositoryCloneResult, error) {
	w.request = q
	return workspace.RepositoryCloneResult{Path: "repositories/repo"}, nil
}

func TestLocalProjectCloneDispatchCompletesAndClaimsProjectScope(t *testing.T) {
	t.Setenv(clonebudget.TimeoutEnvironment, "1s")
	authority := &retryInputProjectAuthority{MemoryRepository: chattest.NewMemoryRepository()}
	w := &localProjectCloneWorkspace{}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: authority}), Workspace: w})
	transport := &cloneCompletionTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: transport})
	repo.SetCloneDispatcher(app, clonePrincipalResolver{identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}})
	record := workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "job", Path: "repositories/repo"}, UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", BudgetTotal: "30m", URL: "https://git.example/repo.git"}
	repo.CloneDispatchForTest()(record)
	if w.request.ProjectID != record.ProjectID || w.request.ConversationID != "" || w.request.BudgetTotal != "30m0s" {
		t.Fatalf("project execution not called: %+v", w.request)
	}
	if transport.completion.Status != workspaceagent.RepositoryCloneSucceeded || transport.completion.ProjectID != record.ProjectID {
		t.Fatalf("wrong completion: %+v", transport.completion)
	}
	last := transport.requests[len(transport.requests)-1]
	if last.Operation != "clone.claim" || last.ProjectID != record.ProjectID || last.ConversationID != "" {
		t.Fatalf("wrong claim: %+v", last)
	}
}

func TestLocalCloneReconcileFindsProjectQueueWithoutConversation(t *testing.T) {
	transport := &cloneCompletionTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: transport, CloneDispatch: func(workspaceagent.RepositoryCloneRecord) {}})
	p := identity.Principal{SubjectID: "user-a", Status: identity.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	if err := repo.ReconcileRepositoryClones(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if len(transport.requests) != 1 || transport.requests[0].Operation != "clone.reconcile" || transport.requests[0].ConversationID != "" || transport.requests[0].ProjectID != "" {
		t.Fatalf("reconcile scope=%+v", transport.requests)
	}
}

func TestLocalFreshProjectCloneDispatchesOnceAfterDurableAcceptance(t *testing.T) {
	completed := make(chan api.Request, 1)
	transport := localTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
		var out any = map[string]any{"fresh": false}
		if q.Operation == "clone.create" {
			var record workspaceagent.RepositoryCloneRecord
			_ = json.Unmarshal(q.Value, &record)
			record.State = workspaceagent.RepositoryCloneRunning
			out = map[string]any{"record": record, "fresh": true}
		}
		if q.Operation == "clone.complete" {
			completed <- q
		}
		data, err := json.Marshal(out)
		return api.Response{Data: data}, err
	})
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: &retryInputProjectAuthority{MemoryRepository: chattest.NewMemoryRepository()}}), Workspace: &localProjectCloneWorkspace{}})
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: transport})
	repo.SetCloneDispatcher(app, clonePrincipalResolver{identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}})
	record := workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "job", Path: "repositories/repo"}, UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", URL: "https://git.example/repo.git"}
	if _, err := repo.CreateRepositoryClone(t.Context(), record, 20); err != nil {
		t.Fatal(err)
	}
	select {
	case q := <-completed:
		if q.ProjectID != record.ProjectID || q.Status != workspaceagent.RepositoryCloneSucceeded || q.TurnID != record.ID {
			t.Fatalf("fresh project receipt not dispatched: %+v", q)
		}
	case <-time.After(time.Second):
		t.Fatal("durable fresh acceptance was never dispatched")
	}
}

func TestLocalProjectCloneListsLegacyPGHistory(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "legacy-clone-read")
	history := projectClonePathRecord(ws, user, "repo-1111111111111111/MyRepo")
	if _, err := pg.CreateRepositoryClone(t.Context(), history, 20); err != nil {
		t.Fatal(err)
	}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: &legacyCloneTransport{}})
	jobs, err := repo.ListProjectRepositoryClones(t.Context(), user, ws, history.ProjectID, "")
	if err != nil || len(jobs) != 1 || jobs[0].ID != history.ID {
		t.Fatalf("legacy history lost: %+v: %v", jobs, err)
	}
}
