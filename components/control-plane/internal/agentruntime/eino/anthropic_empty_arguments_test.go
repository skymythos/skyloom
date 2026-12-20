package eino

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestAnthropicEmptyObjectToolArgumentsReachGovernedExecutor(t *testing.T) {
	for _, test := range []struct {
		name        string
		inputSchema json.RawMessage
		valid       bool
	}{
		{"no parameters", json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), true},
		{"required parameter missing", json.RawMessage(`{"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"]}`), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/messages" {
					t.Errorf("unexpected path %q", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if requests.Add(1) == 1 {
					_, _ = io.WriteString(w, `{"id":"m1","type":"message","role":"assistant","model":"glm-5.2","content":[{"type":"tool_use","id":"call_1","name":"get_status__v1","input":{}}],"stop_reason":"tool_use","usage":{"input_tokens":7,"output_tokens":2}}`)
					return
				}
				var body struct {
					Messages []struct {
						Role    string
						Content []struct {
							Type  string
							ID    string
							Input json.RawMessage
						}
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				found := false
				for _, message := range body.Messages {
					for _, part := range message.Content {
						if part.Type == "tool_use" && part.ID == "call_1" {
							found = string(part.Input) == "{}"
						}
					}
				}
				if !found {
					t.Error("assistant history did not preserve tool input={}")
				}
				_, _ = io.WriteString(w, `{"id":"m2","type":"message","role":"assistant","model":"glm-5.2","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":1}}`)
			}))
			defer server.Close()
			executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
			runtime, _ := New()
			request := agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "test-key", Model: "glm-5.2", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "status", AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{Name: "get_status", Version: "v1", Description: "status", InputSchema: test.inputSchema, OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}, executor), Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 2, MaxToolCalls: 1}}
			result, err := runtime.Run(t.Context(), request)
			if !test.valid {
				if err == nil || result.Presentation.FailureReason != "invalid_tool_arguments" || result.Presentation.ToolArgumentFailure == nil || result.Presentation.ToolArgumentFailure.Issue != "schema_mismatch" || requests.Load() != 1 || len(executor.calls) != 0 {
					t.Fatalf("missing required field bypassed binding: err=%v presentation=%#v requests=%d calls=%d", err, result.Presentation, requests.Load(), len(executor.calls))
				}
				return
			}
			if err != nil || result.Text != "done" || requests.Load() != 2 || len(executor.calls) != 1 {
				t.Fatalf("valid Anthropic input={} must execute: err=%v stage=%s reason=%s modelCalls=%d toolCalls=%d", err, result.Presentation.FailureStage, result.Presentation.FailureReason, requests.Load(), len(executor.calls))
			}
		})
	}
}
