package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestSandboxDiagnosticQueryRejectsMismatchedLogIdentity(t *testing.T) {
	for _, scenario := range []string{"task", "node", "attempt", "generation"} {
		t.Run(scenario, func(t *testing.T) {
			f, bridge, delegate := newSandboxQueryFixture(t)
			wrapSandboxQueryExecutor(f, workspaceagent.AssistantTaskLogsToolName, func(ctx context.Context, call workspaceagent.QueryToolCall, original workspaceagent.QueryToolExecutor) (json.RawMessage, error) {
				output, err := original.ExecuteQuery(ctx, call)
				if err != nil {
					return nil, err
				}
				var logs workspaceagent.AssistantTaskLogsResult
				if err := json.Unmarshal(output, &logs); err != nil {
					return nil, err
				}
				switch scenario {
				case "task":
					logs.Diagnostic.TaskID = "other"
				case "node":
					logs.Diagnostic.WorkNodeID = "other"
				case "attempt":
					logs.Diagnostic.Attempt++
				case "generation":
					logs.Diagnostic.Generation++
				}
				return json.Marshal(logs)
			})
			delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				if output, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_task_logs__v1", `{"source":"attempt_error"}`); err == nil || output != nil {
					t.Fatal("mismatched log scope published")
				}
				return completedSandboxQueryReport(request), nil
			}
			if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSandboxDiagnosticQueriesRejectInitialTargetAuthorization(t *testing.T) {
	f, bridge, delegate := newSandboxQueryFixture(t)
	delegate.authorize = func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error) {
		return sandboxdiagnostic.Target{}, workspaceagent.ErrConflict
	}
	called := false
	delegate.run = func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		called = true
		return sandboxdiagnostic.Report{}, nil
	}
	if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err == nil || called || len(bridge.tools) != 0 {
		t.Fatalf("denied target opened bridge: err=%v called=%v", err, called)
	}
}

func TestSandboxDiagnosticQueriesCloseSuppressesInFlightRead(t *testing.T) {
	f, bridge, delegate := newSandboxQueryFixture(t)
	turn := f.tracker.CurrentLeaseForTest().Turn
	request := sandboxdiagnostic.Request{DelegationID: "lifetime", UserID: f.principal.SubjectID, Target: delegate.target}
	_, close, err := f.worker.OpenSandboxDiagnosticQueriesForTest(iam.WithPrincipal(t.Context(), f.principal), f.principal, turn, request)
	if err != nil {
		t.Fatal(err)
	}
	wrapSandboxQueryExecutor(f, workspaceagent.AssistantPageResourceToolName, func(ctx context.Context, call workspaceagent.QueryToolCall, original workspaceagent.QueryToolExecutor) (json.RawMessage, error) {
		output, err := original.ExecuteQuery(ctx, call)
		close()
		return output, err
	})
	if output, err := executeSandboxQuery(t.Context(), t, f, bridge, "assistant_page_resource__v1", `{}`); err == nil || output != nil || bridge.closed != 1 {
		t.Fatalf("closed in-flight query published output=%s closed=%d err=%v", output, bridge.closed, err)
	}
}
