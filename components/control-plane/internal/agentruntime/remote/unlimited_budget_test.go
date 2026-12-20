package remote

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

type unlimitedBudgetRuntime struct{}

func (unlimitedBudgetRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if request.Budget.MaxModelCalls != 0 || request.Budget.MaxToolCalls != 0 {
		return agentruntime.RuntimeResult{}, errors.New("unlimited call budgets were changed in transport")
	}
	for i := 0; i < 20; i++ {
		if _, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: "workspace_tasks__v1", Arguments: json.RawMessage(`{"resource":"tasks"}`)}); err != nil {
			return agentruntime.RuntimeResult{}, err
		}
	}
	return agentruntime.RuntimeResult{Text: "done", Usage: agentruntime.Usage{ModelCalls: 21, ToolCalls: 20}}, nil
}

func TestRemoteRuntimePreservesUnlimitedBudgetsAndToolCallbacks(t *testing.T) {
	client, cleanup := startTestServerWithRuntime(t, testToken, testToken, unlimitedBudgetRuntime{})
	defer cleanup()
	calls := 0
	request := testRequest(agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		calls++
		return json.RawMessage(`{"count":0}`), nil
	}))
	request.Budget.MaxModelCalls, request.Budget.MaxToolCalls = 0, 0
	result, err := client.Run(t.Context(), request)
	if err != nil || calls != 20 || result.Usage.ModelCalls != 21 || result.Usage.ToolCalls != 20 {
		t.Fatalf("result=%+v calls=%d err=%v", result, calls, err)
	}
}
