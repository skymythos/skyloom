package remotetask

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	port "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runner "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type taskCLIContinuationRunner struct {
	*fakeRunner
	queue runner.SessionQueue
}

func (r *taskCLIContinuationRunner) ReadSessionComposer(context.Context, port.SessionComposerRequest) (json.RawMessage, error) {
	return json.Marshal(r.queue)
}
func continuationCLIFixture(t *testing.T) (*Manager, *taskCLIContinuationRunner, runner.TaskCLIRequest, string) {
	t.Helper()
	m, _, p, record := composerManagerFixture(t)
	record.Request.LarkConnectionID = "selected"
	record.RuntimeGeneration = 2
	record.ActiveExecutionGeneration = 3
	record.Creation.Status = CreationSucceeded
	now := time.Now()
	record.TerminalAt = &now
	m.now = time.Now
	m.tokenKey = []byte("task-cli-continuation-signing-key")
	m.records[record.TaskID] = record
	m.repository = newMemoryRecordRepository(record)
	m.authorizeCreation = func(ctx context.Context, _ CreateRequest) (context.Context, error) {
		return iam.WithPrincipal(ctx, p), nil
	}
	r := &taskCLIContinuationRunner{fakeRunner: &fakeRunner{snapshot: TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, RuntimeAvailable: true, RuntimeGeneration: 2, ExecutionGeneration: 3, WorkNodes: []StageSnapshot{{ID: "code", Status: StageCompleted, Attempt: 4}}}}, queue: runner.SessionQueue{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", SessionID: "native", Items: []runner.SessionQueueItem{{ID: "followup", Status: "running"}}}}
	m.routes[record.TaskID].runner = r
	q := runner.TaskCLIRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", Attempt: 4, RuntimeGeneration: 2, ExecutionGeneration: 3, SessionID: "native", MessageID: "followup"}
	return m, r, q, m.runnerToken(record.SandboxID)
}
func TestTaskCLIContinuationRequiresCurrentRunningMessage(t *testing.T) {
	changes := map[string]func(*Manager, *taskCLIContinuationRunner, *runner.TaskCLIRequest){
		"valid": func(*Manager, *taskCLIContinuationRunner, *runner.TaskCLIRequest) {},
		"queued": func(_ *Manager, r *taskCLIContinuationRunner, _ *runner.TaskCLIRequest) {
			r.queue.Items[0].Status = "queued"
		},
		"finished": func(_ *Manager, r *taskCLIContinuationRunner, _ *runner.TaskCLIRequest) {
			r.queue.Items[0].Status = "completed"
		},
		"paused": func(_ *Manager, r *taskCLIContinuationRunner, _ *runner.TaskCLIRequest) { r.queue.Paused = true },
		"queue workspace changed": func(_ *Manager, r *taskCLIContinuationRunner, _ *runner.TaskCLIRequest) {
			r.queue.WorkspaceID = "other"
		},
		"queue task changed": func(_ *Manager, r *taskCLIContinuationRunner, _ *runner.TaskCLIRequest) { r.queue.TaskID = "other" },
		"queue node changed": func(_ *Manager, r *taskCLIContinuationRunner, _ *runner.TaskCLIRequest) { r.queue.WorkNodeID = "other" },
		"session changed":    func(_ *Manager, _ *taskCLIContinuationRunner, q *runner.TaskCLIRequest) { q.SessionID = "old-native" },
		"message changed":    func(_ *Manager, _ *taskCLIContinuationRunner, q *runner.TaskCLIRequest) { q.MessageID = "other" },
		"runtime gone": func(m *Manager, _ *taskCLIContinuationRunner, q *runner.TaskCLIRequest) {
			m.routes[q.TaskID].lost = true
		},
		"attempt changed":   func(_ *Manager, _ *taskCLIContinuationRunner, q *runner.TaskCLIRequest) { q.Attempt-- },
		"runtime changed":   func(_ *Manager, _ *taskCLIContinuationRunner, q *runner.TaskCLIRequest) { q.RuntimeGeneration-- },
		"execution changed": func(_ *Manager, _ *taskCLIContinuationRunner, q *runner.TaskCLIRequest) { q.ExecutionGeneration-- },
		"not continuation": func(_ *Manager, _ *taskCLIContinuationRunner, q *runner.TaskCLIRequest) {
			q.SessionID = ""
			q.MessageID = ""
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			m, r, q, bearer := continuationCLIFixture(t)
			change(m, r, &q)
			_, selected, err := m.AuthorizeTaskCLI(t.Context(), bearer, q)
			if (err == nil) != (name == "valid") {
				t.Fatalf("authorization result: %v", err)
			}
			if err == nil && selected != "selected" {
				t.Fatal("selected connection changed")
			}
		})
	}
}

func TestTaskCLIRequiresAuthenticatedHumanOwner(t *testing.T) {
	for _, kind := range []string{"missing", "other owner", "service"} {
		t.Run(kind, func(t *testing.T) {
			m, _, q, bearer := continuationCLIFixture(t)
			m.authorizeCreation = func(ctx context.Context, request CreateRequest) (context.Context, error) {
				if kind == "missing" {
					return ctx, nil
				}
				principal := iam.Principal{SubjectID: request.CreatedByUserID, Kind: iam.UserKindService}
				if kind == "other owner" {
					principal.SubjectID = "other"
					principal.Kind = ""
				}
				return iam.WithPrincipal(ctx, principal), nil
			}
			if _, _, err := m.AuthorizeTaskCLI(t.Context(), bearer, q); err == nil {
				t.Fatal("unauthenticated or non-human owner acquired CLI lease")
			}
		})
	}
}
