package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type assistantSandboxLogsFixture struct {
	assistantPageTaskReader
	request runnercontract.DiagnosticLogsRequest
	logs    []runnercontract.DiagnosticLog
	err     error
}

func (fixture *assistantSandboxLogsFixture) ReadDiagnosticLogs(_ context.Context, request runnercontract.DiagnosticLogsRequest) (runnercontract.DiagnosticLogs, error) {
	fixture.request = request
	return runnercontract.DiagnosticLogs{TaskID: request.TaskID, WorkNodeID: request.WorkNodeID, Attempt: 4, Generation: 2, Logs: fixture.logs}, fixture.err
}

func TestAssistantTaskLogsQueryDistinguishesUnavailableEmptyAndFound(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := runnercontract.DiagnosticLogsRequest{WorkspaceID: "workspace-a", TaskID: "task-a", WorkNodeID: "node-a", Source: "claude_debug", Limit: 4096}
	for _, test := range []struct {
		name, outcome string
		reader        *assistantSandboxLogsFixture
	}{
		{"unsupported", "unavailable", nil},
		{"runtime failure", "unavailable", &assistantSandboxLogsFixture{err: errors.New("password=secret-runtime-error")}},
		{"foreign task", "not_found", &assistantSandboxLogsFixture{err: taskcontract.ErrTaskNotFound}},
		{"missing attempt", "not_found", &assistantSandboxLogsFixture{err: taskcontract.ErrStageFileNotFound}},
		{"no log", "found", &assistantSandboxLogsFixture{logs: []runnercontract.DiagnosticLog{}}},
		{"log", "found", &assistantSandboxLogsFixture{logs: []runnercontract.DiagnosticLog{{Source: "claude_debug", Scope: "worknode_runtime", Text: "missing executable"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := &PageResourceQuery{}
			if test.reader != nil {
				query.Tasks = test.reader
			}
			result, err := query.QueryAssistantTaskLogs(t.Context(), principal, request)
			if err != nil || result.Outcome != test.outcome || len(result.Limitations) < 2 {
				t.Fatalf("logs result = %#v, %v", result, err)
			}
			encoded, _ := json.Marshal(result)
			if strings.Contains(string(encoded), "secret-runtime-error") {
				t.Fatal("dependency error leaked")
			}
		})
	}
}

func TestAssistantTaskLogsQueryRejectsForeignPrincipalAndCancellation(t *testing.T) {
	t.Parallel()
	fixture := &assistantSandboxLogsFixture{}
	query := &PageResourceQuery{Tasks: fixture}
	request := runnercontract.DiagnosticLogsRequest{WorkspaceID: "workspace-a", TaskID: "task-a", WorkNodeID: "node-a", Source: "attempt_error", Limit: 4096}
	if _, err := query.QueryAssistantTaskLogs(t.Context(), identity.Principal{}, request); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) || fixture.request.TaskID != "" {
		t.Fatalf("unbound principal read logs: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := query.QueryAssistantTaskLogs(ctx, identity.Principal{SubjectID: "u", WorkspaceIDs: []string{"workspace-a"}}, request)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation = %v", err)
	}
}
