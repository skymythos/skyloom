package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type sandboxQueryBridge struct {
	tools  []agentruntime.RuntimeTool
	closed int
	err    error
}

func (b *sandboxQueryBridge) Open(_ context.Context, p iam.Principal, scope, turn, workspace string, tools []agentruntime.RuntimeTool) (agentbotv1.MCPServer, func(), error) {
	b.tools = tools
	if b.err != nil {
		return agentbotv1.MCPServer{}, nil, b.err
	}
	return agentbotv1.MCPServer{URL: "http://diagnostic-bridge.invalid/mcp", Headers: []agentbotv1.HTTPHeader{{Name: "Authorization", Value: "bridge-test-secret"}}}, func() { b.closed++ }, nil
}

type sandboxQueryDelegate struct {
	target    sandboxdiagnostic.Target
	run       sandboxDiagnosticFunc
	authorize func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error)
}

func (d *sandboxQueryDelegate) DiagnoseSandbox(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	if d.run != nil {
		return d.run(ctx, p, request)
	}
	return completedSandboxQueryReport(request), nil
}

func (d *sandboxQueryDelegate) AuthorizeDiagnosticQueries(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error) {
	if d.authorize != nil {
		return d.authorize(ctx, p, request)
	}
	return d.target, nil
}

func completedSandboxQueryReport(request sandboxdiagnostic.Request) sandboxdiagnostic.Report {
	return sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Text: "bounded task evidence"}
}

func newSandboxQueryFixture(t *testing.T) (*assistantDelegationFixture, *sandboxQueryBridge, *sandboxQueryDelegate) {
	t.Helper()
	f := newAssistantDelegationFixture(t)
	bridge := &sandboxQueryBridge{}
	delegate := &sandboxQueryDelegate{target: sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "workspace-a", OwnerID: "user-a", Generation: 7, ExecutionGeneration: 1, WorkNodeID: "node-a", Attempt: 4}}
	f.worker.ConfigPtrForTest().SessionCapabilities, f.worker.ConfigPtrForTest().SandboxDiagnostics = bridge, delegate
	return f, bridge, delegate
}

func executeSandboxQuery(ctx context.Context, t *testing.T, f *assistantDelegationFixture, bridge *sandboxQueryBridge, name, arguments string) (json.RawMessage, error) {
	t.Helper()
	turn := f.tracker.CurrentLeaseForTest().Turn
	return localTool(bridge.tools, name).Execute(ctx, agentruntime.RuntimeToolCall{Name: name, TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Arguments: json.RawMessage(arguments)})
}

func TestSandboxDiagnosticQueryBridgeCallsOnlyFixedReadToolsAndRevokes(t *testing.T) {
	ctx := t.Context()
	f, bridge, delegate := newSandboxQueryFixture(t)
	delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		if len(bridge.tools) != 2 || request.Target != delegate.target || request.Queries == nil || request.Queries.Headers["Authorization"] != "bridge-test-secret" || !reflect.DeepEqual(request.Queries.Tools, map[string]string{"inspectTask": "assistant_page_resource__v1", "taskLogs": "assistant_task_logs__v1"}) {
			t.Fatalf("missing narrow bridge: %+v", request.Target)
		}
		for _, tool := range bridge.tools {
			if tool.Definition().Kind != agentruntime.RuntimeToolQuery {
				t.Fatal("write tool exposed")
			}
		}
		if _, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`); err != nil {
			t.Fatal(err)
		}
		output, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_task_logs__v1", `{"source":"attempt_error"}`)
		if err != nil {
			t.Fatal(err)
		}
		var logs workspaceagent.AssistantTaskLogsResult
		if json.Unmarshal(output, &logs) != nil || logs.Diagnostic.TaskID != "task-a" || logs.Diagnostic.Generation != 1 || logs.Diagnostic.Attempt != 4 || logs.Diagnostic.WorkNodeID != "node-a" {
			t.Fatalf("log scope lost: %s", output)
		}
		return completedSandboxQueryReport(request), nil
	}
	receipt, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`)
	if err != nil || receipt.Status != "completed" || bridge.closed != 1 || !reflect.DeepEqual(f.queryCalls, []string{"page:task-a", "logs:attempt_error"}) {
		t.Fatalf("receipt=%+v calls=%v closed=%d err=%v", receipt, f.queryCalls, bridge.closed, err)
	}
	if _, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("closed bridge callable: %v", err)
	}
	detail, err := f.repository.GetConversation(t.Context(), "user-a", "workspace-a", f.tracker.CurrentLeaseForTest().Turn.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(detail)
	if strings.Contains(string(encoded), "bridge-test-secret") || strings.Contains(string(encoded), "diagnostic-bridge.invalid") {
		t.Fatal("bridge credential entered diagnostic events")
	}
}

func TestSandboxDiagnosticQueryArgumentsCannotEscapeTaskScope(t *testing.T) {
	cases := []struct{ name, tool, arguments string }{
		{"foreign inspect task", "assistant_page_resource__v1", `{"taskId":"other"}`},
		{"inspect resource selector", "assistant_page_resource__v1", `{"kind":"task","id":"task-a"}`},
		{"inspect path", "assistant_page_resource__v1", `{"path":"/tmp"}`},
		{"foreign log task", "assistant_task_logs__v1", `{"taskId":"other","source":"attempt_error"}`},
		{"foreign node", "assistant_task_logs__v1", `{"workNodeId":"node-b","source":"attempt_error"}`},
		{"foreign attempt", "assistant_task_logs__v1", `{"attempt":5,"source":"attempt_error"}`},
		{"runtime instead of execution generation", "assistant_task_logs__v1", `{"generation":7,"source":"attempt_error"}`},
		{"invalid source", "assistant_task_logs__v1", `{"source":"shell"}`},
		{"path selector", "assistant_task_logs__v1", `{"source":"codex_log","path":"/tmp"}`},
		{"address selector", "assistant_task_logs__v1", `{"source":"codex_log","address":"localhost"}`},
		{"workspace selector", "assistant_task_logs__v1", `{"source":"codex_log","workspaceId":"other"}`},
		{"limit high", "assistant_task_logs__v1", `{"source":"codex_log","limit":16385}`},
		{"limit low", "assistant_task_logs__v1", `{"source":"codex_log","limit":0}`},
		{"fractional attempt", "assistant_task_logs__v1", `{"source":"codex_log","attempt":4.5}`},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			f, bridge, delegate := newSandboxQueryFixture(t)
			delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				if _, err := executeSandboxQuery(ctx, t, f, bridge, test.tool, test.arguments); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
					t.Fatalf("scope escape accepted: %v", err)
				}
				return completedSandboxQueryReport(request), nil
			}
			if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err != nil || len(f.queryCalls) != 0 || bridge.closed != 1 {
				t.Fatalf("queries=%v closed=%d err=%v", f.queryCalls, bridge.closed, err)
			}
		})
	}
}

func TestSandboxDiagnosticQueryRevocationAndTargetChangesSuppressReport(t *testing.T) {
	for _, scenario := range []string{"principal", "turn", "runtime generation", "execution generation", "cancellation"} {
		t.Run(scenario, func(t *testing.T) {
			f, bridge, delegate := newSandboxQueryFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				switch scenario {
				case "principal":
					f.principals.principal = iam.Principal{SubjectID: "user-a"}
				case "turn":
					lease := f.tracker.CurrentLeaseForTest()
					if _, _, err := f.repository.Apply(ctx, lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "canceled", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
						t.Fatal(err)
					}
				case "runtime generation":
					delegate.target.Generation++
				case "execution generation":
					delegate.target.ExecutionGeneration++
				case "cancellation":
					cancel()
				}
				if _, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`); err == nil {
					t.Fatal("query survived revoked scope")
				}
				return completedSandboxQueryReport(request), nil
			}
			turn := f.tracker.CurrentLeaseForTest().Turn
			output, err := diagnosticFixtureTool(t, f).Execute(iam.WithPrincipal(ctx, f.principal), agentruntime.RuntimeToolCall{Name: workspaceagent.SandboxDiagnosticToolName, WorkspaceID: turn.WorkspaceID, TurnID: turn.ID, Arguments: json.RawMessage(`{"question":"inspect","target":{"kind":"task","id":"task-a"}}`)})
			if err == nil || len(output) != 0 || len(f.queryCalls) != 0 || bridge.closed != 1 {
				t.Fatalf("revoked result published: output=%s calls=%v closed=%d err=%v", output, f.queryCalls, bridge.closed, err)
			}
		})
	}
}
