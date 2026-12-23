package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestLocalCloneDispatcherRejectsMismatchedSubject(t *testing.T) {
	w := &localProjectCloneWorkspace{}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: &retryInputProjectAuthority{MemoryRepository: chattest.NewMemoryRepository()}}), Workspace: w})
	transport := &cloneCompletionTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: transport})
	repo.SetCloneDispatcher(app, clonePrincipalResolver{identity.Principal{SubjectID: "other-user", WorkspaceIDs: []string{"workspace-a"}}})
	repo.CloneDispatchForTest()(workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "job", Path: "repositories/repo"}, UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", BudgetTotal: "5m", URL: "https://git.example/repo.git"})
	if w.request.ProgressID != "" {
		t.Fatalf("foreign principal executed the accepted job: %+v", w.request)
	}
	if transport.completion.Status != workspaceagent.RepositoryCloneFailed || transport.completion.Title != "chat.repository_clone_failed" || transport.completion.TurnID != "job" {
		t.Fatalf("foreign principal did not fail the original job: %+v", transport.completion)
	}
}

func TestLocalCloneDispatcherRejectsMismatchedResultPath(t *testing.T) {
	w := &localProjectCloneWorkspace{}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: &retryInputProjectAuthority{MemoryRepository: chattest.NewMemoryRepository()}}), Workspace: w})
	transport := &cloneCompletionTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: transport})
	repo.SetCloneDispatcher(app, clonePrincipalResolver{identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}})
	repo.CloneDispatchForTest()(workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "job", Path: "repositories/expected"}, UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", BudgetTotal: "5m", URL: "https://git.example/repo.git"})
	if w.request.ProgressID != "job" {
		t.Fatal("path mismatch did not reach the workspace executor")
	}
	if transport.completion.Status != workspaceagent.RepositoryCloneFailed || transport.completion.Text != "repositories/expected" || transport.completion.Title != "chat.repository_clone_failed" {
		t.Fatalf("unexpected execution path was accepted: %+v", transport.completion)
	}
}

func TestLocalCloneReconcileRejectsMissingWorkspaces(t *testing.T) {
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: &cloneCompletionTransport{}, CloneDispatch: func(workspaceagent.RepositoryCloneRecord) { t.Error("invalid principal dispatched a clone") }})
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive}
	if err := repo.ReconcileRepositoryClones(t.Context(), principal); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("empty workspace authorization was admitted: %v", err)
	}
}
