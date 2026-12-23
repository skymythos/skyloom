package remotetask

import (
	"context"
	"errors"
	"reflect"
	"testing"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

type taskWorkspaceRunner struct {
	runnerport.Client
	request taskworkspace.Request
	actor   string
	calls   int
	err     error
}

func (r *taskWorkspaceRunner) TaskWorkspace(_ context.Context, request taskworkspace.Request, actor string) (taskworkspace.Response, error) {
	r.request, r.actor, r.calls = request, actor, r.calls+1
	return taskworkspace.Response{Target: request.Target, Area: request.Area, Payload: request.Payload}, r.err
}

func taskWorkspaceRequest(record persistedRecord) taskworkspace.Request {
	return taskworkspace.Request{
		Target: taskworkspace.Scope{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", Attempt: 4, ExecutionGeneration: 8, RuntimeGeneration: 2, SessionID: "session"},
		Area:   "code", Operation: "read", Payload: []byte(`{"path":"main.go"}`),
	}
}

func TestTaskWorkspaceAuthorizesLiveOwnerAndForwardsExactScope(t *testing.T) {
	m, _, principal, record := composerManagerFixture(t)
	runner := &taskWorkspaceRunner{}
	m.routes[record.TaskID].runner = runner
	var checked CreateRequest
	m.authorizeCreation = func(_ context.Context, request CreateRequest) (context.Context, error) {
		checked = request
		return context.Background(), nil
	}
	request := taskWorkspaceRequest(record)
	response, err := m.TaskWorkspace(t.Context(), principal, request)
	if err != nil || response.Target != request.Target || runner.calls != 1 {
		t.Fatalf("workspace call failed: response=%+v calls=%d err=%v", response, runner.calls, err)
	}
	if !reflect.DeepEqual(runner.request, request) || runner.actor != principal.SubjectID || checked.CreatedByUserID != principal.SubjectID {
		t.Fatalf("scope, payload, actor, or live authorization was lost: request=%+v actor=%q checked=%q", runner.request, runner.actor, checked.CreatedByUserID)
	}
	m.authorizeCreation = func(context.Context, CreateRequest) (context.Context, error) { return nil, taskpolicy.ErrForbidden }
	if _, err = m.TaskWorkspace(t.Context(), principal, request); !errors.Is(err, taskpolicy.ErrForbidden) || runner.calls != 1 {
		t.Fatalf("revoked live authorization reached Runner: calls=%d err=%v", runner.calls, err)
	}
}

func TestTaskWorkspaceRejectsNonOwnersAndUnavailableRecordsBeforeRPC(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Manager, *taskWorkspaceRunner, *iam.Principal, persistedRecord)
	}{
		{name: "viewer", change: func(_ *Manager, _ *taskWorkspaceRunner, p *iam.Principal, record persistedRecord) {
			p.SubjectID = "viewer"
			p.WorkspaceIDs = []string{record.WorkspaceID}
		}},
		{name: "foreign workspace", change: func(_ *Manager, _ *taskWorkspaceRunner, p *iam.Principal, _ persistedRecord) {
			p.WorkspaceIDs = []string{"other"}
		}},
		{name: "deleted", change: func(m *Manager, _ *taskWorkspaceRunner, _ *iam.Principal, record persistedRecord) {
			record.SandboxDeleted = true
			m.records[record.TaskID] = record
		}},
		{name: "lost", change: func(m *Manager, _ *taskWorkspaceRunner, _ *iam.Principal, record persistedRecord) {
			record.Lost = true
			m.records[record.TaskID] = record
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, principal, record := composerManagerFixture(t)
			runner := &taskWorkspaceRunner{}
			m.routes[record.TaskID].runner = runner
			tc.change(m, runner, &principal, record)
			_, err := m.TaskWorkspace(t.Context(), principal, taskWorkspaceRequest(record))
			if err == nil || runner.calls != 0 {
				t.Fatalf("ineligible request reached Runner: calls=%d err=%v", runner.calls, err)
			}
		})
	}
}

func TestTaskWorkspacePreservesTypedRunnerError(t *testing.T) {
	m, _, principal, record := composerManagerFixture(t)
	runner := &taskWorkspaceRunner{err: &runnerport.TaskWorkspaceError{Code: "stale_scope"}}
	m.routes[record.TaskID].runner = runner
	_, err := m.TaskWorkspace(t.Context(), principal, taskWorkspaceRequest(record))
	var typed *runnerport.TaskWorkspaceError
	if !errors.As(err, &typed) || typed.Code != "stale_scope" {
		t.Fatalf("typed Runner error was not preserved: %v", err)
	}
}
