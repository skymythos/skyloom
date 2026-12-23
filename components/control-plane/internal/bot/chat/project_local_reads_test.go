package workspaceagent_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectLocalReadsSurviveUnavailableMetadataDatabase(t *testing.T) {
	repo, _, workspace, user := newPostgresFixture(t, "project-local-read-offline")
	repo.PoolForTest().Close()
	assertProjectLocalReads(t, repo, workspace, user)
}

func TestProjectLocalReadsIgnoreUnacceptedLegacyPurgeFailure(t *testing.T) {
	repo, _, workspace, user := newPostgresFixture(t, "project-local-read-legacy")
	_, err := repo.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_agent_project_purges(user_id,workspace_id,project_id,request_sha256,state,failure_code) VALUES($1,$2,'p','unaccepted-legacy-request','failed','runtime_unavailable')`, user, workspace)
	if err != nil {
		t.Fatal(err)
	}
	assertProjectLocalReads(t, repo, workspace, user)
}

func assertProjectLocalReads(t *testing.T, repo *workspaceagent.PostgresRepository, workspace, user string) {
	t.Helper()
	project := json.RawMessage(`{"id":"p","name":"local project","purgeState":"","purgeError":""}`)
	for _, operation := range []string{"project.list", "project.get"} {
		t.Run(operation, func(t *testing.T) {
			want := project
			if operation == "project.list" {
				want = append(append(json.RawMessage{'['}, project...), ']')
			}
			runner := &projectRuntimeRepository{MemoryRepository: chattest.NewMemoryRepository(), call: func(context.Context, api.Request) (json.RawMessage, error) {
				return want, nil
			}}
			app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: runner}), Dispatches: repo})
			principal := iam.Principal{SubjectID: user, WorkspaceIDs: []string{workspace}}
			request := api.Request{Operation: operation, WorkspaceID: workspace}
			if operation == "project.get" {
				request.ProjectID = "p"
			}
			got, err := app.ProjectOperation(t.Context(), principal, request)
			if err != nil {
				t.Fatalf("Runner query depended on central purge metadata: %v", err)
			}
			var expected, actual any
			if err = json.Unmarshal(want, &expected); err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(got, &actual); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("central metadata replaced Runner project facts: got=%s want=%s", got, want)
			}
		})
	}
}
