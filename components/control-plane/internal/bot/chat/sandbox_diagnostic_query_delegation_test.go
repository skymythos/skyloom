package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestSandboxDiagnosticQueryBridgeUsesDelegatedParentScope(t *testing.T) {
	f, bridge, delegate := newSandboxQueryFixture(t)
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = &localEventRepository{Repository: f.repository}
	f.app.SandboxDiagnostics, f.app.SidecarForTest().SessionCapabilities = delegate, bridge
	delegate.authorize = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error) {
		if request.Target.ID != "task-a" || request.Target.WorkNodeID != "node-a" || request.Target.Attempt != 4 || request.Target.ExecutionGeneration != 1 {
			t.Fatalf("parent authorization scope lost: %+v", request.Target)
		}
		return delegate.target, nil
	}
	delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		if request.Queries == nil || request.Target != delegate.target {
			t.Fatal("delegated diagnostic bridge missing")
		}
		if _, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`); err != nil {
			t.Fatal(err)
		}
		return completedSandboxQueryReport(request), nil
	}
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		tool := localTool(request.AdditionalTools, workspaceagent.SandboxDiagnosticToolName)
		_, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{Name: workspaceagent.SandboxDiagnosticToolName, TurnID: request.TurnID, WorkspaceID: request.WorkspaceID,
			Arguments: json.RawMessage(`{"question":"inspect","target":{"kind":"task","id":"task-a"}}`)})
		if err != nil {
			t.Fatal(err)
		}
		return agentruntime.RuntimeResult{Text: "checked bounded evidence"}, nil
	})
	receipt := f.call(t, `{"question":"inspect","target":{"kind":"task","id":"task-a","workNodeId":"node-a","attempt":4,"generation":1}}`)
	if receipt.Status != "completed" || bridge.closed != 1 || len(f.queryCalls) != 1 {
		t.Fatalf("status=%s closed=%d calls=%v", receipt.Status, bridge.closed, f.queryCalls)
	}
}

func TestSandboxDiagnosticQueryBridgeRequiresOptionalCapabilities(t *testing.T) {
	for _, scenario := range []string{"no bridge", "no queries", "no authorizer", "legacy delegate", "non task"} {
		t.Run(scenario, func(t *testing.T) {
			f, bridge, delegate := newSandboxQueryFixture(t)
			kind := "task"
			delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				if request.Queries != nil {
					t.Fatal("unavailable query capability exposed")
				}
				return completedSandboxQueryReport(request), nil
			}
			switch scenario {
			case "no bridge":
				f.worker.ConfigPtrForTest().SessionCapabilities = nil
			case "no queries":
				f.worker.ConfigPtrForTest().QueryTools = nil
			case "no authorizer":
				f.worker.ConfigPtrForTest().ToolAuthorizer = nil
			case "legacy delegate":
				f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(delegate.run)
			case "non task":
				kind = "project"
			}
			if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"`+kind+`","id":"task-a"}}`); err != nil || len(bridge.tools) != 0 {
				t.Fatalf("legacy capability failed: %v", err)
			}
		})
	}
}

func TestSandboxDiagnosticQueriesRespectRegistrationAndCallBindings(t *testing.T) {
	f, bridge, delegate := newSandboxQueryFixture(t)
	f.worker.ConfigPtrForTest().ToolAuthorizer = &fixedQueryAuthorizer{refs: []workspaceagent.QueryToolRef{{Name: workspaceagent.AssistantPageResourceToolName, Version: "v1"}}}
	delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		if len(bridge.tools) != 1 || len(request.Queries.Tools) != 1 || request.Queries.Tools["taskLogs"] != "" {
			t.Fatal("unregistered capability exposed")
		}
		turn := f.tracker.CurrentLeaseForTest().Turn
		for _, call := range []agentruntime.RuntimeToolCall{
			{Name: "assistant_page_resource__v1", TurnID: "other", WorkspaceID: turn.WorkspaceID, Arguments: json.RawMessage(`{}`)},
			{Name: "assistant_page_resource__v1", TurnID: turn.ID, WorkspaceID: "other", Arguments: json.RawMessage(`{}`)},
		} {
			if _, err := bridge.tools[0].Execute(ctx, call); err == nil {
				t.Fatal("foreign call scope accepted")
			}
		}
		return completedSandboxQueryReport(request), nil
	}
	if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err != nil || len(f.queryCalls) != 0 {
		t.Fatalf("calls=%v err=%v", f.queryCalls, err)
	}
}

func TestSandboxDiagnosticQueryBridgeFailureStopsDispatch(t *testing.T) {
	f, bridge, delegate := newSandboxQueryFixture(t)
	bridge.err = errors.New("bridge unavailable")
	calls := 0
	delegate.run = func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		calls++
		return sandboxdiagnostic.Report{}, nil
	}
	if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err == nil || calls != 0 {
		t.Fatalf("dispatch survived bridge failure: %v calls=%d", err, calls)
	}
}
