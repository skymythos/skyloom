package workspaceagent_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func wrapSandboxQueryExecutor(f *assistantDelegationFixture, name string, wrap func(context.Context, workspaceagent.QueryToolCall, workspaceagent.QueryToolExecutor) (json.RawMessage, error)) {
	ref := workspaceagent.QueryToolRef{Name: name, Version: "v1"}
	registered := f.worker.ConfigPtrForTest().QueryTools.RegistrationsForTest()[ref]
	original := registered.RegistrationForTest().Executor
	(*registered.RegistrationPtrForTest()).Executor = workspaceagent.QueryToolExecutorFunc(func(ctx context.Context, call workspaceagent.QueryToolCall) (json.RawMessage, error) {
		return wrap(ctx, call, original)
	})
	(*f.worker.ConfigPtrForTest().QueryTools.RegistrationsPtrForTest())[ref] = registered
}

func TestSandboxDiagnosticQueryRejectsInvalidOrOversizedOutput(t *testing.T) {
	for _, output := range []string{`{"secret":"unprojected"}`, `null`, `{"outcome":"found","kind":"task","id":"other","title":"task","status":"failed","nextSteps":[]}`, strings.Repeat("x", 25<<10)} {
		t.Run(output[:min(len(output), 30)], func(t *testing.T) {
			f, bridge, delegate := newSandboxQueryFixture(t)
			wrapSandboxQueryExecutor(f, workspaceagent.AssistantPageResourceToolName, func(context.Context, workspaceagent.QueryToolCall, workspaceagent.QueryToolExecutor) (json.RawMessage, error) {
				return json.RawMessage(output), nil
			})
			delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				if result, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`); err == nil || result != nil {
					t.Fatal("unsafe output published")
				}
				return completedSandboxQueryReport(request), nil
			}
			if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSandboxDiagnosticQueryRechecksAuthorizationAfterRead(t *testing.T) {
	for _, scenario := range []string{"principal", "runtime", "execution", "tool registration"} {
		t.Run(scenario, func(t *testing.T) {
			f, bridge, delegate := newSandboxQueryFixture(t)
			wrapSandboxQueryExecutor(f, workspaceagent.AssistantPageResourceToolName, func(ctx context.Context, call workspaceagent.QueryToolCall, original workspaceagent.QueryToolExecutor) (json.RawMessage, error) {
				output, err := original.ExecuteQuery(ctx, call)
				switch scenario {
				case "principal":
					f.principals.principal = iam.Principal{SubjectID: "user-a"}
				case "runtime":
					delegate.target.Generation++
				case "execution":
					delegate.target.ExecutionGeneration++
				case "tool registration":
					f.worker.ConfigPtrForTest().ToolAuthorizer = &fixedQueryAuthorizer{refs: []workspaceagent.QueryToolRef{{Name: workspaceagent.AssistantTaskLogsToolName, Version: "v1"}}}
				}
				return output, err
			})
			delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				if output, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`); err == nil || output != nil {
					t.Fatal("revoked query output published")
				}
				return completedSandboxQueryReport(request), nil
			}
			_, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`)
			if scenario != "tool registration" && err == nil {
				t.Fatal("revoked report published")
			}
			if len(f.queryCalls) != 1 || bridge.closed != 1 {
				t.Fatalf("calls=%v closed=%d", f.queryCalls, bridge.closed)
			}
		})
	}
}

func TestSandboxDiagnosticQueryHonorsRegisteredTimeout(t *testing.T) {
	f, bridge, delegate := newSandboxQueryFixture(t)
	ref := workspaceagent.QueryToolRef{Name: workspaceagent.AssistantPageResourceToolName, Version: "v1"}
	registered := f.worker.ConfigPtrForTest().QueryTools.RegistrationsForTest()[ref]
	(*registered.RegistrationPtrForTest()).Definition.Timeout = time.Millisecond
	(*f.worker.ConfigPtrForTest().QueryTools.RegistrationsPtrForTest())[ref] = registered
	wrapSandboxQueryExecutor(f, workspaceagent.AssistantPageResourceToolName, func(ctx context.Context, _ workspaceagent.QueryToolCall, _ workspaceagent.QueryToolExecutor) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		if _, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`); err == nil {
			t.Fatal("query timeout ignored")
		}
		return completedSandboxQueryReport(request), nil
	}
	if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err != nil {
		t.Fatal(err)
	}
}

func TestSandboxDiagnosticQueriesFilterWorkNodeAndAttemptEvidence(t *testing.T) {
	f, bridge, delegate := newSandboxQueryFixture(t)
	page := workspaceagent.AssistantPageResourceDiagnostic{Outcome: "found", Kind: "task", ID: "task-a", Title: "task", Status: "failed", NextSteps: []string{}, TaskDiagnosis: &workspaceagent.AssistantTaskDiagnostic{
		WorkNodeCount: 4, FailedWorkNodeCount: 4, Truncated: true, TelemetryAvailability: "partial", Limitations: []string{"bounded existing projection"},
		WorkNodes: []workspaceagent.AssistantTaskWorkNode{
			{ID: "node-a", Attempt: 4, Generation: 1, Attempts: []workspaceagent.AssistantTaskAttempt{{Attempt: 4, Generation: 1}, {Attempt: 3, Generation: 1}}},
			{ID: "node-b", Attempt: 4, Generation: 1, Attempts: []workspaceagent.AssistantTaskAttempt{}},
		},
	}}
	wrapSandboxQueryExecutor(f, workspaceagent.AssistantPageResourceToolName, func(context.Context, workspaceagent.QueryToolCall, workspaceagent.QueryToolExecutor) (json.RawMessage, error) {
		return json.Marshal(page)
	})
	delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		output, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`)
		var result workspaceagent.AssistantPageResourceDiagnostic
		if err != nil || json.Unmarshal(output, &result) != nil {
			t.Fatalf("output=%s err=%v", output, err)
		}
		nodes := result.TaskDiagnosis.WorkNodes
		if len(nodes) != 1 || nodes[0].ID != "node-a" || len(nodes[0].Attempts) != 1 || nodes[0].Attempts[0].Attempt != 4 || !result.TaskDiagnosis.Truncated {
			t.Fatalf("scope lost: %+v", result.TaskDiagnosis)
		}
		return completedSandboxQueryReport(request), nil
	}
	if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err != nil {
		t.Fatal(err)
	}
}
