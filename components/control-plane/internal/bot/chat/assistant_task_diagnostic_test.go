package workspaceagent_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestAssistantTaskDiagnosticSchemaAcceptsBoundedEvidence(t *testing.T) {
	diagnostic := &workspaceagent.AssistantTaskDiagnostic{
		RuntimeAvailable: true, WorkNodeCount: 3, FailedWorkNodeCount: 3, TelemetryAvailability: "partial", Truncated: true,
		Limitations: []string{"仅固定错误特征"}, Creation: &workspaceagent.AssistantTaskCreation{Status: "failed", Phase: "starting", Attempt: 1},
		WorkNodes: []workspaceagent.AssistantTaskWorkNode{},
	}
	for range 3 {
		node := workspaceagent.AssistantTaskWorkNode{ID: strings.Repeat("中", 256), Title: strings.Repeat("中", 160), Status: "failed", Attempt: 4, Generation: 1, Attempts: []workspaceagent.AssistantTaskAttempt{}}
		for range 3 {
			node.Attempts = append(node.Attempts, workspaceagent.AssistantTaskAttempt{Attempt: 4, Generation: 1, Status: "failed",
				Failure: &workspaceagent.AssistantTaskFailure{Category: "agent_process_exit", Phase: "session_create", LastRecordedPhase: "prepare-query",
					Signals: []string{"Agent process exited with code 1", "fusion-agent-bridge: EOF"}, Limitations: []string{"尚未确认根因"}, NextSteps: []string{"查看受控日志"}},
				Telemetry: &workspaceagent.AssistantTaskTelemetry{DurationMS: 233},
			})
		}
		diagnostic.WorkNodes = append(diagnostic.WorkNodes, node)
	}
	registration, err := workspaceagent.NewAssistantPageResourceQueryTool(assistantPageQueryServiceFunc(func(_ context.Context, _ identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
		return workspaceagent.AssistantPageResourceDiagnostic{Outcome: "found", Kind: request.Kind, ID: request.ID, Title: "Task", Status: "failed", NextSteps: []string{}, TaskDiagnosis: diagnostic}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	runtimeTools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: []workspaceagent.AuthorizedQueryTool{workspaceagent.AuthorizedQueryToolForTest(workspaceagent.TestAuthorizedQueryTool{Definition: registration.Definition, Executor: registration.Executor})}})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := registration.Executor.ExecuteQuery(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}), workspaceagent.QueryToolCall{
		WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"workspaceId":"workspace-a","kind":"task","id":"task-a"}`),
	})
	if err != nil || len(encoded) > registration.Definition.MaxOutputBytes || !runtimeTools[0].ValidateOutput(mustJSONValue(t, encoded)) {
		t.Fatalf("diagnostic schema or output bound failed: %v, %s", err, encoded)
	}
	// 最大条目数属于运行合同，不能仅在服务投影中限量。
	diagnostic.WorkNodes = append(diagnostic.WorkNodes, diagnostic.WorkNodes[0])
	encoded, _ = json.Marshal(workspaceagent.AssistantPageResourceDiagnostic{Outcome: "found", Kind: "task", ID: "task-a", Title: "Task", Status: "failed", NextSteps: []string{}, TaskDiagnosis: diagnostic})
	if runtimeTools[0].ValidateOutput(mustJSONValue(t, encoded)) {
		t.Fatal("schema accepted more than three nodes")
	}
}
