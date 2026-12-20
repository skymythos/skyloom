package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectRuntimeRepository struct {
	*chattest.MemoryRepository
	project api.Project
	call    func(context.Context, api.Request) (json.RawMessage, error)
}

func (r *projectRuntimeRepository) CallProject(ctx context.Context, _ string, q api.Request) (json.RawMessage, error) {
	if r.call != nil {
		return r.call(ctx, q)
	}
	if q.Operation == "project.get" {
		return json.Marshal(r.project)
	}
	return json.RawMessage(`{}`), nil
}

// projectMetadataAdmission 仅验证中心元数据事务的闸，不用于 Runner 准入。
func projectMetadataAdmission(ctx context.Context, r *workspaceagent.PostgresRepository, scope workspaceagent.ProjectMutationScope) error {
	tx, err := r.PoolForTest().Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = workspaceagent.CheckProjectWriteTx(ctx, tx, scope); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func TestProjectRuntimeOperationsDoNotWaitForCentralMetadataLock(t *testing.T) {
	db, _, ws, user := newPostgresFixture(t, "project-local-admission")
	tx, err := db.PoolForTest().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if err = workspaceagent.LockProjectMutation(t.Context(), tx, workspaceagent.ProjectScope(user, ws, "p")); err != nil {
		t.Fatal(err)
	}
	runner := &projectRuntimeRepository{MemoryRepository: chattest.NewMemoryRepository(), project: api.Project{ID: "p", UserID: user, WorkspaceID: ws}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: runner}), Dispatches: db, Workspace: &projectTestWorkspace{}})
	p := iam.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err = app.ProjectOperation(ctx, p, api.Request{Operation: "project.memory.delete", WorkspaceID: ws, ProjectID: "p"}); err != nil {
		t.Fatalf("Runner project operation waited for PG: %v", err)
	}
	if _, err = app.PrepareProjectWorkspaceForTest(ctx, p, ws, "conversation", "p"); err != nil {
		t.Fatalf("workspace prepare waited for PG: %v", err)
	}
	(*app.WorkspacePtrForTest()) = &projectCloneBudgetWorkspace{clone: func(context.Context) error { return nil }}
	if _, err = app.CloneProjectRepository(ctx, p, workspace.RepositoryCloneRequest{WorkspaceID: ws, ProjectID: "p", URL: "https://example.test/repo.git", Directory: "repo"}); err != nil {
		t.Fatalf("clone execution waited for PG: %v", err)
	}
}

func TestProjectRuntimeMutationPreservesCallerLifecycleWithoutPostgres(t *testing.T) {
	db, _, ws, user := newPostgresFixture(t, "project-pg-unavailable")
	db.PoolForTest().Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runner := &projectRuntimeRepository{MemoryRepository: chattest.NewMemoryRepository(), call: func(call context.Context, _ api.Request) (json.RawMessage, error) {
		if call.Done() != ctx.Done() {
			t.Error("ordinary project mutation replaced the caller lifecycle")
		}
		return json.RawMessage(`{}`), nil
	}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: runner}), Dispatches: db})
	p := iam.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}
	if _, err := app.ProjectOperation(ctx, p, api.Request{Operation: "project.memory.delete", WorkspaceID: ws, ProjectID: "p"}); err != nil {
		t.Fatalf("ordinary Runner mutation depended on unavailable metadata pool: %v", err)
	}
}
