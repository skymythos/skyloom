package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

const plannerCommitOutput = `{"status":"committed","operationId":"op-3","candidateRevision":2,"receiptRef":"receipt-1"}`

func plannerPolicyRequest(baseURL string, protocol modelconfig.ModelProtocol, executor agentruntime.RuntimeToolExecutor) agentruntime.RuntimeRequest {
	definitions := []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolCommand, Name: "flow_candidate_add", Version: "v1", Description: "add", InputSchema: json.RawMessage(`{"type":"object","required":["title"],"properties":{"title":{"type":"string"}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status"],"properties":{"status":{"type":"string"}}}`), Timeout: time.Second, MaxOutputBytes: 1024},
		{Kind: agentruntime.RuntimeToolCommand, Name: "flow_candidate_finalize", Version: "v1", Description: "finish", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status","operationId","candidateRevision","receiptRef"],"properties":{"status":{"type":"string"},"operationId":{"type":"string"},"candidateRevision":{"type":"integer"},"receiptRef":{"type":"string"}}}`), Timeout: time.Second, MaxOutputBytes: 1024},
	}
	return agentruntime.RuntimeRequest{Protocol: protocol, BaseURL: baseURL, APIKey: "test-secret", Model: "test-model", MaxOutputTokens: 4096, TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "make workflow", ToolDefinitions: definitions, ToolExecutor: executor, PlannerToolPolicy: &agentruntime.PlannerToolPolicy{ToolNames: []string{"flow_candidate_add__v1", "flow_candidate_finalize__v1"}, FinalizeToolName: "flow_candidate_finalize__v1"}, Budget: agentruntime.RuntimeBudget{MaxModelCalls: 4, MaxToolCalls: 3, Timeout: 5 * time.Second}}
}

func plannerToolResponse(protocol modelconfig.ModelProtocol, name, arguments string, call int) string {
	id := fmt.Sprintf("call-%d", call)
	switch protocol {
	case modelconfig.ModelProtocolOpenAIChatCompletions:
		return fmt.Sprintf(`{"id":"chat-%d","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":%q,"type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}]}`, call, id, name, arguments)
	case modelconfig.ModelProtocolAnthropicMessages:
		return fmt.Sprintf(`{"id":"msg-%d","type":"message","role":"assistant","model":"claude-test","content":[{"type":"tool_use","id":%q,"name":%q,"input":%s}],"stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":1}}`, call, id, name, arguments)
	default:
		return fmt.Sprintf(`{"id":"resp-%d","object":"response","output":[{"id":"fc-%d","type":"function_call","status":"completed","call_id":%q,"name":%q,"arguments":%q}]}`, call, call, id, name, arguments)
	}
}

func TestPlannerPolicyCorrectsArgumentsAcrossProtocolsAndStopsAtReceipt(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			calls := 0
			var toolCalls []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 2 {
					body := make([]byte, r.ContentLength)
					_, _ = r.Body.Read(body)
					if !strings.Contains(string(body), "tool_arguments.schema_mismatch") {
						t.Errorf("second request lacks diagnostic: %s", body)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				switch calls {
				case 1:
					_, _ = w.Write([]byte(plannerToolResponse(protocol, "flow_candidate_add__v1", `{}`, calls)))
				case 2:
					_, _ = w.Write([]byte(plannerToolResponse(protocol, "flow_candidate_add__v1", `{"title":"build"}`, calls)))
				case 3:
					_, _ = w.Write([]byte(plannerToolResponse(protocol, "flow_candidate_finalize__v1", `{}`, calls)))
				default:
					t.Error("model called after commit")
				}
			}))
			defer server.Close()
			executor := agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				toolCalls = append(toolCalls, call.Name)
				if call.Name == "flow_candidate_finalize__v1" {
					return json.RawMessage(plannerCommitOutput), nil
				}
				// A non-finalize tool may return identical JSON, but it cannot
				// terminate the generation loop.
				return json.RawMessage(plannerCommitOutput), nil
			})
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), plannerPolicyRequest(server.URL, protocol, executor))
			var receipt struct {
				Status, OperationID, ReceiptRef string
				CandidateRevision               int64
			}
			decodeErr := json.Unmarshal([]byte(result.Text), &receipt)
			if err != nil || decodeErr != nil || calls != 3 || len(toolCalls) != 2 || toolCalls[0] != "flow_candidate_add__v1" || toolCalls[1] != "flow_candidate_finalize__v1" || result.Usage.ToolCalls != 2 || receipt.Status != "committed" || receipt.ReceiptRef != "receipt-1" {
				t.Fatalf("result=%#v err=%v providerCalls=%d toolCalls=%v", result, err, calls, toolCalls)
			}
		})
	}
}

func TestPlannerPolicyRejectsWorkspaceBindingAndMixedFinalizeBeforeWrite(t *testing.T) {
	for _, test := range []struct{ name, response string }{
		{"wrong workspace", plannerToolResponse(modelconfig.ModelProtocolOpenAIResponses, "flow_candidate_add__v1", `{"title":"ok","workspaceId":"other"}`, 1)},
		{"mixed finalize", `{"id":"resp-1","object":"response","output":[{"id":"fc-1","type":"function_call","status":"completed","call_id":"call-1","name":"flow_candidate_add__v1","arguments":"{\"title\":\"ok\"}"},{"id":"fc-2","type":"function_call","status":"completed","call_id":"call-2","name":"flow_candidate_finalize__v1","arguments":"{}"}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.response))
			}))
			defer server.Close()
			called := false
			runtime, _ := New()
			request := plannerPolicyRequest(server.URL, modelconfig.ModelProtocolOpenAIResponses, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				called = true
				return nil, nil
			}))
			_, err := runtime.Run(t.Context(), request)
			if !errors.Is(err, ErrInvalidRequest) || called {
				t.Fatalf("err=%v executorCalled=%v", err, called)
			}
		})
	}
}

func TestPlannerPolicyStopsRepeatedInvalidArgumentsWithoutExecuting(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		arguments := `{"title":`
		if calls == 2 {
			arguments = `{}`
		}
		_, _ = w.Write([]byte(plannerToolResponse(modelconfig.ModelProtocolOpenAIResponses, "flow_candidate_add__v1", arguments, calls)))
	}))
	defer server.Close()
	executed := false
	runtime, _ := New()
	request := plannerPolicyRequest(server.URL, modelconfig.ModelProtocolOpenAIResponses, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		executed = true
		return nil, nil
	}))
	_, err := runtime.Run(t.Context(), request)
	if !errors.Is(err, ErrToolNoProgress) || calls != 2 || executed {
		t.Fatalf("err=%v modelCalls=%d executorCalled=%v", err, calls, executed)
	}
}

// 流式响应即使已经包含 callId 和完整参数，也必须等 provider 明确结束该
// 响应，避免网络截断时把尚未确认的工具调用执行为候选写入。
func TestPlannerPolicyDoesNotExecuteTruncatedStreamingToolCalls(t *testing.T) {
	for _, test := range []struct {
		protocol modelconfig.ModelProtocol
		stream   string
		reason   string
	}{
		{modelconfig.ModelProtocolOpenAIResponses,
			"event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"object\":\"response\",\"status\":\"in_progress\",\"output\":[]}}\n\n" +
				"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"id\":\"fc-1\",\"type\":\"function_call\",\"status\":\"in_progress\",\"call_id\":\"call-1\",\"name\":\"flow_candidate_add__v1\",\"arguments\":\"\"}}\n\n" +
				"event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"item_id\":\"fc-1\",\"output_index\":0,\"delta\":\"{\\\"title\\\":\\\"build\\\"}\"}\n\n", "incomplete_tool_call"},
		{modelconfig.ModelProtocolOpenAIChatCompletions,
			"data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call-1\",\"type\":\"function\",\"function\":{\"name\":\"flow_candidate_add__v1\",\"arguments\":\"{\\\"title\\\":\\\"build\\\"}\"}}]},\"finish_reason\":null}]}\n\ndata: [DONE]\n\n", "empty_response"},
		{modelconfig.ModelProtocolAnthropicMessages,
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"type\":\"message\",\"id\":\"msg\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude\",\"stop_reason\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"call-1\",\"name\":\"flow_candidate_add__v1\",\"input\":{\"title\":\"build\"}}}\n\n" +
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n", "empty_response"},
	} {
		t.Run(string(test.protocol), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(test.stream))
			}))
			defer server.Close()
			executed := false
			request := plannerPolicyRequest(server.URL, test.protocol, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				executed = true
				return json.RawMessage(`{"status":"applied"}`), nil
			}))
			request.OnTextDelta = func(context.Context, string) error { return nil }
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), request)
			if err == nil || executed || result.Presentation.FailureReason != test.reason {
				t.Fatalf("truncated stream err=%v executorCalled=%v presentation=%#v", err, executed, result.Presentation)
			}
		})
	}
}

func TestPlannerPolicyExecutesCompletedResponsesToolStream(t *testing.T) {
	call := map[string]any{"id": "fc-1", "type": "function_call", "status": "completed", "call_id": "call-1", "name": "flow_candidate_add__v1", "arguments": `{"title":"build"}`}
	encodedCall, err := json.Marshal(call)
	if err != nil {
		t.Fatal(err)
	}
	stream := "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"object\":\"response\",\"status\":\"in_progress\",\"output\":[]}}\n\n" +
		"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"id\":\"fc-1\",\"type\":\"function_call\",\"status\":\"in_progress\",\"call_id\":\"call-1\",\"name\":\"flow_candidate_add__v1\",\"arguments\":\"\"}}\n\n" +
		"event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"item_id\":\"fc-1\",\"output_index\":0,\"delta\":\"{\\\"title\\\":\\\"build\\\"}\"}\n\n" +
		fmt.Sprintf("event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":%s}\n\n", encodedCall) +
		fmt.Sprintf("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"object\":\"response\",\"status\":\"completed\",\"output\":[%s]}}\n\n", encodedCall)
	providerCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		providerCalls++
		w.Header().Set("Content-Type", "text/event-stream")
		if providerCalls == 1 {
			_, _ = w.Write([]byte(stream))
		} else {
			_, _ = w.Write([]byte(openAIResponsesTextStream()))
		}
	}))
	defer server.Close()
	executed := 0
	request := plannerPolicyRequest(server.URL, modelconfig.ModelProtocolOpenAIResponses, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		executed++
		return json.RawMessage(`{"status":"applied"}`), nil
	}))
	request.OnTextDelta = func(context.Context, string) error { return nil }
	runtime, _ := New()
	result, err := runtime.Run(t.Context(), request)
	if err != nil || executed != 1 || providerCalls != 2 || result.Usage.ToolCalls != 1 {
		t.Fatalf("result=%#v err=%v providerCalls=%d executed=%d", result, err, providerCalls, executed)
	}
}
