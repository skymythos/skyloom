package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type assistantLogsQueryFunc func(context.Context, identity.Principal, runnercontract.DiagnosticLogsRequest) (workspaceagent.AssistantTaskLogsResult, error)

func (query assistantLogsQueryFunc) QueryAssistantTaskLogs(ctx context.Context, principal identity.Principal, request runnercontract.DiagnosticLogsRequest) (workspaceagent.AssistantTaskLogsResult, error) {
	return query(ctx, principal, request)
}

func TestAssistantTaskLogsOutputBudgetKeepsTruncationAndInputUnchanged(t *testing.T) {
	result := workspaceagent.AssistantTaskLogsResult{Outcome: "found", Diagnostic: runnercontract.DiagnosticLogs{TaskID: "task-a", WorkNodeID: "node-a", Logs: []runnercontract.DiagnosticLog{}}, Limitations: []string{}, NextSteps: []string{}}
	for range 3 {
		result.Diagnostic.Logs = append(result.Diagnostic.Logs, runnercontract.DiagnosticLog{Source: "claude_debug", Name: "session.txt", Scope: "worknode_runtime", Text: strings.Repeat("<", runnercontract.MaxDiagnosticLogBytes)})
	}
	encoded, err := workspaceagent.MarshalAssistantTaskLogsResult(result)
	if err != nil || len(encoded) > workspaceagent.MaxQueryToolOutputBytes {
		t.Fatalf("encoded diagnostic exceeded tool budget: %d, %v", len(encoded), err)
	}
	var decoded workspaceagent.AssistantTaskLogsResult
	if err := json.Unmarshal(encoded, &decoded); err != nil || !decoded.Diagnostic.Logs[0].Truncated || result.Diagnostic.Logs[0].Truncated || len(result.Diagnostic.Logs[0].Text) != runnercontract.MaxDiagnosticLogBytes {
		t.Fatalf("truncation flag or immutable input failed: %#v, %v", decoded, err)
	}
}

func TestAssistantTaskLogsToolBindsWorkspaceAndRejectsPathsOrCommands(t *testing.T) {
	var received runnercontract.DiagnosticLogsRequest
	registration, err := workspaceagent.NewAssistantTaskLogsQueryTool(assistantLogsQueryFunc(func(_ context.Context, _ identity.Principal, request runnercontract.DiagnosticLogsRequest) (workspaceagent.AssistantTaskLogsResult, error) {
		received = request
		return workspaceagent.AssistantTaskLogsResult{Outcome: "found", Diagnostic: runnercontract.DiagnosticLogs{TaskID: request.TaskID, WorkNodeID: request.WorkNodeID, Attempt: 4, Generation: 1, Logs: []runnercontract.DiagnosticLog{{Source: request.Source, Name: "stderr", Scope: "attempt", Text: "missing executable"}}}, Limitations: []string{}, NextSteps: []string{}}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, _ := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: workspaceagent.AssistantTaskLogsToolName, Version: "v1"})
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	tools, err := registry.ResolveForTurn(ctx, authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-a", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	runtimeTools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: tools})
	if err != nil {
		t.Fatal(err)
	}
	call := agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: workspaceagent.AssistantTaskLogsToolName + "__v1", Arguments: json.RawMessage(`{"taskId":"task-a","workNodeId":"node-a","source":"attempt_error"}`)}
	output, err := runtimeTools[0].Execute(ctx, call)
	if err != nil || !runtimeTools[0].ValidateOutput(mustJSONValue(t, output)) || received.WorkspaceID != "workspace-a" || received.Limit != 4096 {
		t.Fatalf("bound logs query = %#v, %s, %v", received, output, err)
	}
	for _, invalid := range []string{
		`{"taskId":"task-a","workNodeId":"node-a","source":"attempt_error","workspaceId":"workspace-b"}`,
		`{"taskId":"task-a","workNodeId":"node-a","source":"attempt_error","path":"/etc/passwd"}`,
		`{"taskId":"task-a","workNodeId":"node-a","source":"attempt_error","command":"env"}`,
		`{"taskId":"task-a","workNodeId":"node-a","source":"shell"}`,
	} {
		call.Arguments = json.RawMessage(invalid)
		if _, err := runtimeTools[0].Execute(ctx, call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
			t.Fatalf("invalid input was accepted: %s: %v", invalid, err)
		}
	}
}

func TestAssistantTaskLogsExecutorPreservesFailuresAndAuthorization(t *testing.T) {
	if _, err := workspaceagent.NewAssistantTaskLogsQueryTool(nil); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
		t.Fatalf("nil service = %v", err)
	}
	registration, _ := workspaceagent.NewAssistantTaskLogsQueryTool(assistantLogsQueryFunc(func(context.Context, identity.Principal, runnercontract.DiagnosticLogsRequest) (workspaceagent.AssistantTaskLogsResult, error) {
		return workspaceagent.AssistantTaskLogsResult{}, context.DeadlineExceeded
	}))
	call := workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"workspaceId":"workspace-a","taskId":"task-a","workNodeId":"node-a","source":"attempt_error","limit":1024}`)}
	if _, err := registration.Executor.ExecuteQuery(t.Context(), call); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("unbound principal = %v", err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "u", WorkspaceIDs: []string{"workspace-a"}})
	if _, err := registration.Executor.ExecuteQuery(ctx, call); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("query failure = %v", err)
	}
	call.Arguments = json.RawMessage(`{"workspaceId":"other"}`)
	if _, err := registration.Executor.ExecuteQuery(ctx, call); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("workspace override = %v", err)
	}
	call.Arguments = json.RawMessage(`{"workspaceId":"workspace-a","source":"shell"}`)
	if _, err := registration.Executor.ExecuteQuery(ctx, call); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
		t.Fatalf("invalid source = %v", err)
	}
}
