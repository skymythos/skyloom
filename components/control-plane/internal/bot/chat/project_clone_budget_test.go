package workspaceagent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

type projectCloneBudgetWorkspace struct {
	workspaceagent.ConversationWorkspaceService
	clone       func(context.Context) error
	budgetTotal string
}

func (w *projectCloneBudgetWorkspace) CloneRepository(ctx context.Context, _ iam.Principal, q workspace.RepositoryCloneRequest, _ workspace.RepositoryCloneCredential) (workspace.RepositoryCloneResult, error) {
	w.budgetTotal = q.BudgetTotal
	return workspace.RepositoryCloneResult{Path: "repositories/repo"}, w.clone(ctx)
}

func projectCloneBudgetFixture(t *testing.T, clone func(context.Context) error) (*workspaceagent.Application, iam.Principal, workspace.RepositoryCloneRequest) {
	t.Helper()
	db, _, ws, user := newPostgresFixture(t, "clone-budget")
	runner := &purgeRunnerFake{MemoryRepository: chattest.NewMemoryRepository(), project: api.Project{ID: "p", UserID: user, WorkspaceID: ws}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: runner}), Dispatches: db, Workspace: &projectCloneBudgetWorkspace{clone: clone}})
	return app, iam.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}, workspace.RepositoryCloneRequest{WorkspaceID: ws, ProjectID: "p", URL: "https://example.test/repo.git", Directory: "repo"}
}

func TestProjectCloneHonorsParentCancellationAndDeadline(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "deadline"}[deadline], func(t *testing.T) {
			started := make(chan struct{})
			app, principal, request := projectCloneBudgetFixture(t, func(ctx context.Context) error {
				close(started)
				<-ctx.Done()
				return ctx.Err()
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := context.Canceled
			if deadline {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 250*time.Millisecond)
				defer stop()
				want = context.DeadlineExceeded
			}
			completed := make(chan error, 1)
			go func() { _, err := app.CloneProjectRepository(ctx, principal, request); completed <- err }()
			select {
			case <-started:
			case err := <-completed:
				t.Fatalf("clone did not start: %v", err)
			}
			if !deadline {
				cancel()
			}
			if err := <-completed; !errors.Is(err, want) {
				t.Fatalf("clone error=%v, want %v", err, want)
			}
		})
	}
}

func TestProjectCloneRejectsInvalidBudgetBeforeWriting(t *testing.T) {
	t.Setenv(clonebudget.TimeoutEnvironment, "invalid")
	app, principal, request := projectCloneBudgetFixture(t, func(context.Context) error {
		t.Fatal("clone started with invalid budget")
		return nil
	})
	if _, err := app.CloneProjectRepository(t.Context(), principal, request); err == nil {
		t.Fatal("invalid clone budget was accepted")
	}
}

func TestProjectClonePreservesSharedBudgetWithoutCentralDeadline(t *testing.T) {
	for _, total := range []string{"", "30m"} {
		t.Run("total="+total, func(t *testing.T) {
			t.Setenv(clonebudget.TimeoutEnvironment, total)
			budget, err := clonebudget.ParseBudget(total)
			if err != nil {
				t.Fatal(err)
			}
			app, principal, request := projectCloneBudgetFixture(t, func(ctx context.Context) error {
				deadline, ok := ctx.Deadline()
				remaining := time.Until(deadline)
				if !ok || remaining < budget.JobTimeout()-5*time.Second || remaining > budget.JobTimeout() {
					t.Errorf("clone deadline remaining=%s, want shared job budget %s", remaining, budget.JobTimeout())
				}
				return nil
			})
			if _, err := app.CloneProjectRepository(t.Context(), principal, request); err != nil {
				t.Fatal(err)
			}
			if got := app.WorkspaceForTest().(*projectCloneBudgetWorkspace).budgetTotal; got != budget.Total.String() {
				t.Fatalf("transport budget=%q, want %s", got, budget.Total)
			}
		})
	}
}

func TestProjectCloneFrozenBudgetSurvivesConfigurationChanges(t *testing.T) {
	for _, configured := range []string{"1m", "invalid"} {
		t.Run(configured, func(t *testing.T) {
			t.Setenv(clonebudget.TimeoutEnvironment, configured)
			app, principal, request := projectCloneBudgetFixture(t, func(ctx context.Context) error {
				deadline, ok := ctx.Deadline()
				if remaining := time.Until(deadline); !ok || remaining < 31*time.Minute-5*time.Second || remaining > 31*time.Minute {
					t.Errorf("frozen clone deadline remaining=%s", remaining)
				}
				return nil
			})
			request.BudgetTotal = "30m"
			if _, err := app.CloneProjectRepository(t.Context(), principal, request); err != nil {
				t.Fatalf("frozen job budget changed with environment: %v", err)
			}
			if got := app.WorkspaceForTest().(*projectCloneBudgetWorkspace).budgetTotal; got != "30m0s" {
				t.Fatalf("transport lost frozen budget: %q", got)
			}
		})
	}
}
