package eino

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestOpenAIResponsesRuntimePreservesUsageWhenLaterRoundExhaustsToolBudget(t *testing.T) {
	requestCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requestCount++
		writer.Header().Set("Content-Type", "application/json")
		if requestCount == 1 {
			_, _ = io.WriteString(writer, `{"id":"resp_1","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{\"taskId\":\"task-1\"}"}],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`)
			return
		}
		_, _ = io.WriteString(writer, `{"id":"resp_2","object":"response","output":[{"id":"fc_2","type":"function_call","status":"completed","call_id":"call_2","name":"get_task_status__v1","arguments":"{\"taskId\":\"task-1\"}"}],"usage":{"input_tokens":7,"output_tokens":3,"total_tokens":10}}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: []byte(`{"status":"running"}`)}
	runtime, _ := NewOpenAIResponses()
	var calls []agentruntime.RuntimeCallObservation
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "fixture-secret", Model: "fixture-model",
		TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "fixture",
		AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{
			Name: "get_task_status", Version: "v1", Description: "fixture query",
			InputSchema:  []byte(`{"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"]}`),
			OutputSchema: []byte(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
		}, executor),
		Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 3, MaxToolCalls: 1},
		Observer: agentruntime.RuntimeObserverFunc(func(_ context.Context, call agentruntime.RuntimeCallObservation) {
			if call.Kind == agentruntime.RuntimeCallModel && call.Phase != agentruntime.RuntimeCallStarted {
				calls = append(calls, call)
			}
		}),
	})
	if !errors.Is(err, ErrToolBudgetExhausted) {
		t.Fatalf("Run() error = %v, want %v", err, ErrToolBudgetExhausted)
	}
	want := agentruntime.Usage{InputTokens: 17, OutputTokens: 5, TotalTokens: 22, ModelCalls: 2, ToolCalls: 1}
	if result.Usage != want || result.LastInputTokens != 7 {
		t.Fatalf("failed result usage = %+v lastInput=%d, want %+v lastInput=7", result.Usage, result.LastInputTokens, want)
	}
	if result.Presentation.FailureReason != "tool_budget_exhausted" {
		t.Fatalf("failure presentation = %+v", result.Presentation)
	}
	if len(calls) != 2 || calls[0].Usage.InputTokens != 10 || calls[1].Usage.InputTokens != 7 {
		t.Fatalf("per-call usage = %+v", calls)
	}
}
