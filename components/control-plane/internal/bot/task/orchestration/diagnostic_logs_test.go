package remotetask

import (
	"context"
	"errors"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type diagnosticRunner struct {
	runnerport.Client
	request runnercontract.DiagnosticLogsRequest
	err     error
}

func (runner *diagnosticRunner) ReadDiagnosticLogs(_ context.Context, request runnercontract.DiagnosticLogsRequest) (runnercontract.DiagnosticLogs, error) {
	runner.request = request
	return runnercontract.DiagnosticLogs{TaskID: request.TaskID, WorkNodeID: request.WorkNodeID, Logs: []runnercontract.DiagnosticLog{{Source: request.Source, Text: "missing executable"}}}, runner.err
}

func TestTaskDiagnosticLogsRouteToBoundRunnerWithoutMutation(t *testing.T) {
	runner := &diagnosticRunner{}
	manager := &Manager{routes: map[string]*route{"task-a": {workspaceID: "workspace-a", runner: runner}}}
	request := runnercontract.DiagnosticLogsRequest{WorkspaceID: "workspace-a", TaskID: "task-a", WorkNodeID: "node-a", Source: "attempt_error", Limit: 4096}
	result, err := manager.ReadDiagnosticLogs(t.Context(), request)
	if err != nil || runner.request != request || result.Logs[0].Text != "missing executable" {
		t.Fatalf("bound log route = %#v, %v", result, err)
	}
	request.WorkspaceID = "other"
	if _, err := manager.ReadDiagnosticLogs(t.Context(), request); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("foreign route = %v", err)
	}
	request.WorkspaceID, request.Source = "workspace-a", "shell"
	if _, err := manager.ReadDiagnosticLogs(t.Context(), request); !errors.Is(err, ErrInvalidStageFile) {
		t.Fatalf("arbitrary source = %v", err)
	}
	request.Source = "attempt_error"
	manager.routes["task-a"].runner = &frozenStartRunner{}
	if _, err := manager.ReadDiagnosticLogs(t.Context(), request); !errors.Is(err, runnercontract.ErrDiagnosticLogsUnavailable) {
		t.Fatalf("old runner = %v", err)
	}
}
