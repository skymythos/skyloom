package workspaceagent_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectCloneReturnsRetryInputForStartAndPersistedFailure(t *testing.T) {
	queue := &retryInputCloneQueue{}
	authority := &retryInputProjectAuthority{MemoryRepository: chattest.NewMemoryRepository()}
	application := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: authority}), RepositoryCloneJobs: queue})
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: conversationworkspace.RepositoryCloneRequest{
		WorkspaceID: "workspace-a", ProjectID: "project-a", URL: "https://github.com/example/repo.git", Branch: "release/v1", ConnectorID: "github",
	}, RequestID: "first-attempt"}
	started, err := application.StartProjectRepositoryClone(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	assertRetryInput := func(job workspaceagent.RepositoryCloneJob) {
		t.Helper()
		data, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		var response struct {
			RetryInput map[string]string `json:"retryInput"`
		}
		if err = json.Unmarshal(data, &response); err != nil {
			t.Fatal(err)
		}
		for field, expected := range map[string]string{"url": request.URL, "branch": request.Branch, "directory": "repo", "connectorId": "github"} {
			if response.RetryInput[field] != expected {
				t.Fatalf("retryInput[%s] = %q, want %q", field, response.RetryInput[field], expected)
			}
		}
	}
	assertRetryInput(started)
	queue.jobs[0].State = workspaceagent.RepositoryCloneFailed
	jobs, err := application.ListProjectRepositoryClones(t.Context(), principal, "workspace-a", "project-a")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("list = %v, %v", jobs, err)
	}
	assertRetryInput(jobs[0])
	request.RequestID, request.Branch = "edited-attempt", "main"
	retried, err := application.StartProjectRepositoryClone(t.Context(), principal, request)
	if err != nil || retried.ID == started.ID || len(queue.jobs) != 2 {
		t.Fatalf("retry = %v, %v", retried, err)
	}
	if queue.jobs[0].Branch != "release/v1" || queue.jobs[0].State != workspaceagent.RepositoryCloneFailed {
		t.Fatal("retry changed the historical failure")
	}
}

func TestProjectCloneListOmitsUnsafeHistoricalRetryInput(t *testing.T) {
	for _, remote := range []string{"https://user:secret@github.com/example/repo.git", "https://github.com/example/repo.git?token=secret", "https://github.com/example/repo.git#secret"} {
		t.Run(remote, func(t *testing.T) {
			queue := &retryInputCloneQueue{jobs: []workspaceagent.RepositoryCloneRecord{{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "old", Path: "repositories/repo", State: workspaceagent.RepositoryCloneFailed}, UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", URL: remote, DestinationKey: "repo"}}}
			authority := &retryInputProjectAuthority{MemoryRepository: chattest.NewMemoryRepository()}
			application := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: authority}), RepositoryCloneJobs: queue})
			jobs, err := application.ListProjectRepositoryClones(t.Context(), iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "project-a")
			if err != nil || len(jobs) != 1 {
				t.Fatalf("list = %v, %v", jobs, err)
			}
			data, err := json.Marshal(jobs)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "retryInput") || strings.Contains(string(data), "secret") {
				t.Fatalf("unsafe retry input exposed: %s", data)
			}
		})
	}
}

// 只替换持久化和项目权威边界，公开 Application 方法完成投影与授权。
type retryInputCloneQueue struct {
	workspaceagent.RepositoryCloneJobRepository
	jobs []workspaceagent.RepositoryCloneRecord
}

func (q *retryInputCloneQueue) CreateRepositoryClone(_ context.Context, record workspaceagent.RepositoryCloneRecord, _ int) (workspaceagent.RepositoryCloneRecord, error) {
	q.jobs = append(q.jobs, record)
	return record, nil
}
func (q *retryInputCloneQueue) ListProjectRepositoryClones(_ context.Context, userID, workspaceID, projectID, machineID string) ([]workspaceagent.RepositoryCloneRecord, error) {
	var records []workspaceagent.RepositoryCloneRecord
	for _, record := range q.jobs {
		if record.UserID == userID && record.WorkspaceID == workspaceID && record.ProjectID == projectID && record.MachineID == machineID {
			records = append(records, record)
		}
	}
	return records, nil
}

type retryInputProjectAuthority struct{ *chattest.MemoryRepository }

func (r *retryInputProjectAuthority) CallProject(_ context.Context, user string, request api.Request) (json.RawMessage, error) {
	return json.Marshal(api.Project{ID: request.ProjectID, UserID: user, WorkspaceID: request.WorkspaceID})
}
