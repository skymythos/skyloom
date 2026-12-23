package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type assistantThreadReaderFunc func(context.Context, identity.Principal, api.Request) (json.RawMessage, error)

func (read assistantThreadReaderFunc) ProjectOperation(ctx context.Context, p identity.Principal, q api.Request) (json.RawMessage, error) {
	return read(ctx, p, q)
}

func TestAssistantThreadDiagnosticReachesAuthorizedTool(t *testing.T) {
	t.Parallel()
	query := &PageResourceQuery{Threads: assistantThreadReaderFunc(func(_ context.Context, p identity.Principal, q api.Request) (json.RawMessage, error) {
		if p.SubjectID != "user-a" || q.WorkspaceID != "workspace-a" || q.ConversationID != "thread-a" || q.Operation != api.ThreadDiagnosticOperation || q.ProjectID != "" {
			t.Fatalf("diagnosis binding changed: %+v %+v", p, q)
		}
		return json.Marshal(assistantThreadDiagnosticFixture())
	})}
	tool := assistantThreadRuntimeTool(t, query)
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "assistant_page_resource__v1", Arguments: json.RawMessage(`{"kind":"thread","id":"thread-a"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var result workspaceagent.AssistantPageResourceDiagnostic
	if err = json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	d := result.ThreadDiagnosis
	if result.Outcome != "found" || result.Status != "failed" || result.FailureCategory != "execution_failed" || d == nil || d.LastTurnStatus != "succeeded" || d.FailedTurns[0].FailureCode != "agent_server_interrupted" {
		t.Fatalf("authoritative evidence lost: %s", output)
	}
	if result.TaskDiagnosis != nil || !strings.Contains(result.Reason, "同代失败") || strings.Contains(result.Reason, "JWT") {
		t.Fatalf("Thread failure reinterpreted as Task or authentication failure: %s", output)
	}
	_, err = tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-b", Name: "assistant_page_resource__v1", Arguments: json.RawMessage(`{"kind":"thread","id":"thread-a"}`)})
	if err == nil {
		t.Fatal("cross-workspace diagnostic allowed")
	}
}

func assistantThreadRuntimeTool(t *testing.T, query *PageResourceQuery) agentruntime.RuntimeTool {
	t.Helper()
	registration, err := workspaceagent.NewAssistantPageResourceQueryTool(query)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: "assistant_page_resource", Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	tools, err := registry.ResolveForTurn(ctx, authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-a", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	runtimeTools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: tools})
	if err != nil {
		t.Fatal(err)
	}
	return runtimeTools[0]
}

func assistantThreadDiagnosticFixture() api.ThreadDiagnostic {
	return api.ThreadDiagnostic{ID: "thread-a", ProjectID: "project-a", Title: "修复 Skills", State: api.ThreadActive,
		ExecutionState: "failed", ReviewState: "pending", BoardColumn: "blocked", BlockerCode: "failed", BlockerOwner: "main_agent",
		ExecutionGeneration: 1, RequirementsRevision: 1, OperationRevision: 1, LastTurnStatus: "succeeded", CurrentTurnCount: 2, FailedTurnCount: 1,
		FailedTurns:  []api.ThreadTurnDiagnostic{{ID: "old-failed", Status: "failed", ExecutionGeneration: 1, FailureCode: "agent_server_interrupted"}},
		RecentTurns:  []api.ThreadTurnDiagnostic{{ID: "latest-success", Status: "succeeded", ExecutionGeneration: 1}},
		Repositories: []api.ThreadRepositoryDiagnostic{{Index: 0, RegistrationIssues: []string{"missing_branch"}}}, Limitations: []string{},
		Delivery: &api.ThreadDeliveryDiagnostic{ID: "delivery-a", TurnID: "latest-success", ExecutionStatus: "succeeded", MissingEvidence: []string{"repository_snapshot"}, TestsStatus: "not_run"}}
}

func TestAssistantThreadDiagnosticFailureClassesAndGaps(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ code, state, category string }{
		{"workspace_failed", "unknown", "workspace_failed"}, {"missing_delivery", "succeeded", "missing_delivery"},
		{"changes_requested", "succeeded", "changes_requested"}, {"input_required", "waiting_input", "input_required"},
		{"", "unknown", "execution_unknown"}, {"", "succeeded", ""},
	} {
		t.Run(test.code+test.state, func(t *testing.T) {
			d := assistantThreadDiagnosticFixture()
			d.BlockerCode, d.ExecutionState = test.code, test.state
			query := &PageResourceQuery{Threads: assistantThreadReaderFunc(func(context.Context, identity.Principal, api.Request) (json.RawMessage, error) {
				return json.Marshal(d)
			})}
			result, err := query.QueryAssistantPageResource(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "thread", ID: d.ID})
			if err != nil || result.FailureCategory != test.category {
				t.Fatalf("wrong category: %+v %v", result, err)
			}
		})
	}
}

func TestAssistantThreadDiagnosticErrorsDoNotExposeDependencies(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, raw, outcome string
		err                error
	}{
		{"not found", "", "not_found", workspaceagent.ErrNotFound},
		{"forbidden", "", "forbidden", workspaceagent.ErrForbidden},
		{"dependency", "", "unavailable", errors.New("password=private-marker")},
		{"malformed", "private-marker", "unavailable", nil},
		{"wrong identity", `{"id":"other","projectId":"p"}`, "unavailable", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := &PageResourceQuery{Threads: assistantThreadReaderFunc(func(context.Context, identity.Principal, api.Request) (json.RawMessage, error) {
				return json.RawMessage(test.raw), test.err
			})}
			result, err := query.thread(t.Context(), identity.Principal{SubjectID: "user-a"}, workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-a", Kind: "thread", ID: "thread-a"})
			encoded, _ := json.Marshal(result)
			if err != nil || result.Outcome != test.outcome || strings.Contains(string(encoded), "private-marker") {
				t.Fatalf("error projection: %s %v", encoded, err)
			}
		})
	}
	result, err := (&PageResourceQuery{}).thread(t.Context(), identity.Principal{}, workspaceagent.AssistantPageResourceQueryRequest{ID: "thread-a"})
	if err != nil || result.Outcome != "unavailable" {
		t.Fatalf("missing reader: %+v %v", result, err)
	}
}
