package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectPurgeGateProtectsMetadataWhileRunnerOwnsCloneAdmission(t *testing.T) {
	db, _, ws, user := newPostgresFixture(t, "purge-app-guards")
	runner := &purgeRunnerFake{MemoryRepository: chattest.NewMemoryRepository(), project: api.Project{ID: "p", UserID: user, WorkspaceID: ws, Name: "name", Revision: 7}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: runner}), Dispatches: db, Workspace: &projectCloneWorkspaceFake{}, RepositoryCloneJobs: db})
	p := iam.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}
	input := workspace.RepositoryCloneRequest{WorkspaceID: ws, ProjectID: "p", URL: "https://example.test/repo.git", Directory: "repo"}
	if _, err := app.CloneProjectRepository(t.Context(), p, input); err != nil {
		t.Fatalf("authorized clone=%v", err)
	}
	if _, err := app.StartProjectRepositoryClone(t.Context(), p, workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: input, RequestID: "clone"}); err != nil {
		t.Fatalf("enqueue=%v", err)
	}
	if _, err := db.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_repository_clone_jobs SET state='succeeded'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_agent_project_purges(user_id,workspace_id,project_id,request_sha256,state,failure_code) VALUES($1,$2,'p','legacy','failed','project.purge_incomplete')`, user, ws); err != nil {
		t.Fatal(err)
	}
	if _, err := app.CloneProjectRepository(t.Context(), p, input); err != nil {
		t.Fatalf("central metadata tombstone replaced Runner clone admission=%v", err)
	}
	if _, err := app.StartProjectRepositoryClone(t.Context(), p, workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: input, RequestID: "late"}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("enqueue after gate=%v", err)
	}
	target := testWorkbenchTarget(ws, user)
	target.Scope.ProjectID = "p"
	if _, err := db.CommitWorkbenchForTest(t.Context(), workspaceagent.WorkbenchRecord{Target: target}, api.ProjectWorkbenchSnapshot{}, nil, 0); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("background projection wrote after gate=%v", err)
	}
}

func TestProjectPurgeAuthorizationAndTargetRemainBeforeRunner(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-authority")
	if _, err := f.app.ProjectOperation(t.Context(), iam.Principal{SubjectID: f.p.SubjectID}, f.q); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("workspace authority=%v", err)
	}
	f.app.ValidateProjectTarget = func(context.Context, iam.Principal, string, string) error {
		return workspaceagent.ErrExecutionEnvironment
	}
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, workspaceagent.ErrExecutionEnvironment) {
		t.Fatalf("target authority=%v", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatal("unauthorized purge reached Runner")
	}
	f.app.ValidateProjectTarget = nil
	f.runner.project.UserID = "other"
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("Runner ownership=%v", err)
	}
	requireNoProjectPurgeTombstone(t, f)
}

func TestProjectPurgeRejectsInvalidProtocolAndMissingCapability(t *testing.T) {
	p := iam.Principal{SubjectID: "u", WorkspaceIDs: []string{"w"}}
	q := api.Request{Operation: "project.purge", WorkspaceID: "w", ProjectID: "p", ExpectedRevision: 7, IdempotencyKey: "k", Value: json.RawMessage(`{"confirmName":"name"}`)}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: chattest.NewMemoryRepository()})})
	if _, err := app.ProjectOperation(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing durable gate=%v", err)
	}
	for _, value := range []json.RawMessage{json.RawMessage(`{`), json.RawMessage(`{"confirmName":" "}`)} {
		bad := q
		bad.Value = value
		if _, err := app.ProjectOperation(t.Context(), p, bad); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("invalid public purge=%v", err)
		}
		if _, err := workspaceagent.ParseProjectPurge(bad, p); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("invalid payload=%v", err)
		}
	}
	if err := workspaceagent.NotStartedProjectPurgeError("unknown-proof"); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("unknown proof trusted %v", err)
	}
}
