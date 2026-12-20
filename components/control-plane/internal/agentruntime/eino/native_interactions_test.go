package eino

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestNativeAskUserEndsInferenceBeforeFurtherToolCalls(t *testing.T) {
	for _, remote := range []bool{false, true} {
		t.Run(map[bool]string{false: "本地工具", true: "远程定义回调"}[remote], func(t *testing.T) {
			requests := 0
			executed := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"resp_question","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"skymythos_ask_user__v1","arguments":"{\"message\":\"输出格式？\"}"},{"id":"fc_2","type":"function_call","status":"completed","call_id":"call_2","name":"unexpected_followup","arguments":"{}"}]}`)
			}))
			defer server.Close()
			definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_ask_user", Version: "v1", Description: "询问信息", InputSchema: json.RawMessage(`{"type":"object","required":["message"],"properties":{"message":{"type":"string"}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 4096}
			executor := agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				executed++
				if call.TurnID != "turn-1" || call.WorkspaceID != "workspace-1" {
					t.Error("工具归属丢失")
				}
				return json.RawMessage(`{"status":"awaiting_user","question":{"id":"q1","message":"输出格式？","options":["Markdown"]}}`), nil
			})
			request := agentruntime.RuntimeRequest{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "test", Model: "model", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "帮我处理", Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 3, MaxToolCalls: 3}}
			if remote {
				request.ToolDefinitions = []agentruntime.RuntimeToolDefinition{definition}
				request.ToolExecutor = executor
			} else {
				tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, executor)
				if err != nil {
					t.Fatal(err)
				}
				request.AdditionalTools = tools
			}
			runtime, _ := NewOpenAIResponses()
			result, err := runtime.Run(t.Context(), request)
			if err != nil || requests != 1 || executed != 1 || result.Usage.ToolCalls != 1 || result.Text != "输出格式？\n- Markdown" {
				t.Fatalf("提问后继续执行或结果丢失: result=%#v err=%v requests=%d executed=%d", result, err, requests, executed)
			}
		})
	}
}
