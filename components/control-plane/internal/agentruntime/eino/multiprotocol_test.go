package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestRuntimeZeroTimeoutLeavesEveryProviderRequestWithoutDeadline(t *testing.T) {
	originalTransport := http.DefaultTransport
	transport := &deadlineRecordingForwardTransport{base: originalTransport}
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = originalTransport }()
	tests := []struct {
		protocol modelconfig.ModelProtocol
		path     string
		response string
	}{
		{modelconfig.ModelProtocolOpenAIResponses, "/v1/responses", openAIResponsesTextStream()},
		{modelconfig.ModelProtocolOpenAIChatCompletions, "/v1/chat/completions", "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"},
		{modelconfig.ModelProtocolAnthropicMessages, "/v1/messages", anthropicTextStream("done")},
	}
	for _, test := range tests {
		t.Run(string(test.protocol), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != test.path {
					http.Error(w, "unexpected path", http.StatusNotFound)
					return
				}
				time.Sleep(30 * time.Millisecond)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, test.response)
			}))
			defer server.Close()

			runtime, _ := New()
			result, err := runtime.Run(context.Background(), agentruntime.RuntimeRequest{
				MaxOutputTokens: 65536, Protocol: test.protocol, BaseURL: server.URL, APIKey: "secret", Model: "model", UserMessage: "hi",
				Budget: agentruntime.RuntimeBudget{MaxModelCalls: 1},
			})
			wantText := "done"
			if test.protocol == modelconfig.ModelProtocolOpenAIResponses {
				wantText = "hello split-secret done"
			}
			if err != nil || result.Text != wantText {
				t.Fatalf("Run() result=%#v err=%v", result, err)
			}
			if transport.hasDeadline {
				t.Fatal("zero RuntimeBudget.Timeout added an HTTP request deadline")
			}
		})
	}
}

func TestRuntimeStreamsVisibleTextForEveryProviderAndRedactsSplitCredential(t *testing.T) {
	secret := "split-secret"
	tests := []struct {
		protocol       modelconfig.ModelProtocol
		path, response string
	}{
		{modelconfig.ModelProtocolOpenAIChatCompletions, "/v1/chat/completions", "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello split-\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"secret done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"},
		{modelconfig.ModelProtocolAnthropicMessages, "/v1/messages", anthropicTextStream("hello split-")[:strings.Index(anthropicTextStream("hello split-"), "event: content_block_stop")] + "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"secret done\"}}\n\n" + anthropicTextStream("")[strings.Index(anthropicTextStream(""), "event: content_block_stop"):]},
		{modelconfig.ModelProtocolOpenAIResponses, "/v1/responses", "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"object\":\"response\",\"status\":\"in_progress\",\"output\":[]}}\n\nevent: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"status\":\"in_progress\",\"content\":[]}}\n\nevent: response.content_part.added\ndata: {\"type\":\"response.content_part.added\",\"item_id\":\"m\",\"output_index\":0,\"content_index\":0,\"part\":{\"type\":\"output_text\",\"text\":\"\"}}\n\nevent: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"m\",\"output_index\":0,\"content_index\":0,\"delta\":\"hello split-\"}\n\nevent: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"m\",\"output_index\":0,\"content_index\":0,\"delta\":\"secret done\"}\n\nevent: response.output_text.done\ndata: {\"type\":\"response.output_text.done\",\"item_id\":\"m\",\"output_index\":0,\"content_index\":0,\"text\":\"hello split-secret done\"}\n\nevent: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"hello split-secret done\"}]}}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"object\":\"response\",\"status\":\"completed\",\"output\":[{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"hello split-secret done\"}]}}}\n\n"},
	}
	for _, test := range tests {
		t.Run(string(test.protocol), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != test.path {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				response := test.response
				if test.protocol == modelconfig.ModelProtocolOpenAIResponses {
					response = openAIResponsesTextStream()
				}
				_, _ = io.WriteString(w, response)
			}))
			defer server.Close()
			runtime, _ := New()
			var deltas []string
			_, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: test.protocol, BaseURL: server.URL, APIKey: secret, Model: "model", UserMessage: "hi", Budget: agentruntime.RuntimeBudget{MaxModelCalls: 1}, OnTextDelta: func(_ context.Context, delta string) error { deltas = append(deltas, delta); return nil }})
			visible := strings.Join(deltas, "")
			if err != nil || visible != "hello [REDACTED] done" || strings.Contains(visible, secret) {
				t.Fatalf("Run() visible=%q err=%v deltas=%q", visible, err, deltas)
			}
		})
	}
}

func openAIResponsesTextStream() string {
	message := map[string]any{"id": "m", "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": "hello split-secret done"}}}
	response := map[string]any{"id": "r", "object": "response", "status": "completed", "model": "model", "created_at": 1, "parallel_tool_calls": true, "tool_choice": "auto", "tools": []any{}, "output": []any{message}}
	events := []struct {
		name string
		data map[string]any
	}{
		{"response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "r", "object": "response", "status": "in_progress", "output": []any{}}}},
		{"response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "m", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}}},
		{"response.content_part.added", map[string]any{"type": "response.content_part.added", "item_id": "m", "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": ""}}},
		{"response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "m", "output_index": 0, "content_index": 0, "delta": "hello split-"}},
		{"response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "m", "output_index": 0, "content_index": 0, "delta": "secret done"}},
		{"response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": message}},
		{"response.completed", map[string]any{"type": "response.completed", "response": response}},
	}
	var stream strings.Builder
	for _, event := range events {
		payload, _ := json.Marshal(event.data)
		fmt.Fprintf(&stream, "event: %s\ndata: %s\n\n", event.name, payload)
	}
	return stream.String()
}

func TestRuntimeTextDeltaCallbackFailureStopsEveryProvider(t *testing.T) {
	wantErr := errors.New("publish progress failed")
	tests := []struct {
		protocol       modelconfig.ModelProtocol
		path, response string
	}{
		{modelconfig.ModelProtocolOpenAIChatCompletions, "/v1/chat/completions", "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"visible text\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"},
		{modelconfig.ModelProtocolAnthropicMessages, "/v1/messages", anthropicTextStream("visible text")},
		{modelconfig.ModelProtocolOpenAIResponses, "/v1/responses", openAIResponsesTextStream()},
	}
	for _, test := range tests {
		t.Run(string(test.protocol), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, test.response)
			}))
			defer server.Close()
			runtime, _ := New()
			_, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: test.protocol, BaseURL: server.URL, APIKey: "secret", Model: "model", UserMessage: "hi", Budget: agentruntime.RuntimeBudget{MaxModelCalls: 1}, OnTextDelta: func(context.Context, string) error { return wantErr }})
			if !errors.Is(err, wantErr) {
				t.Fatalf("Run() error = %v, want callback failure", err)
			}
		})
	}
}

func TestRuntimeZeroTimeoutStillPropagatesParentCancellation(t *testing.T) {
	tests := []struct {
		protocol modelconfig.ModelProtocol
		path     string
	}{
		{modelconfig.ModelProtocolOpenAIResponses, "/v1/responses"},
		{modelconfig.ModelProtocolOpenAIChatCompletions, "/v1/chat/completions"},
		{modelconfig.ModelProtocolAnthropicMessages, "/v1/messages"},
	}
	for _, test := range tests {
		t.Run(string(test.protocol), func(t *testing.T) {
			started := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != test.path {
					http.Error(w, "unexpected path", http.StatusNotFound)
					return
				}
				close(started)
				select {
				case <-r.Context().Done():
				case <-time.After(100 * time.Millisecond):
				}
			}))
			defer server.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime, _ := New()
			done := make(chan error, 1)
			go func() {
				_, err := runtime.Run(ctx, agentruntime.RuntimeRequest{
					MaxOutputTokens: 65536, Protocol: test.protocol, BaseURL: server.URL, APIKey: "secret", Model: "model", UserMessage: "hi",
					Budget: agentruntime.RuntimeBudget{MaxModelCalls: 1},
				})
				done <- err
			}()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("provider request did not start")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Run() error=%v, want context canceled", err)
				}
			case <-time.After(time.Second):
				t.Fatal("Run() did not stop after parent cancellation")
			}
		})
	}
}

func TestRuntimeZeroTimeoutAnthropicStreamPreservesToolLoopUsage(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "text/event-stream")
		if requests == 1 {
			_, _ = io.WriteString(w, anthropicToolStream())
			return
		}
		_, _ = io.WriteString(w, anthropicTextStream("done"))
	}))
	defer server.Close()
	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	runtime, _ := New()
	result, err := runtime.Run(context.Background(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "secret", Model: "model", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "status",
		AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{Name: "get_status", Version: "v1", Description: "status", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}, executor),
		Budget:          agentruntime.RuntimeBudget{MaxModelCalls: 2, MaxToolCalls: 1},
	})
	if err != nil || result.Text != "done" || result.Usage.ModelCalls != 2 || result.Usage.ToolCalls != 1 || len(executor.calls) != 1 || requests != 2 {
		t.Fatalf("Run() result=%#v err=%v executor=%d requests=%d", result, err, len(executor.calls), requests)
	}
}

func TestRuntimeZeroTimeoutAnthropicStreamRejectsMissingFinish(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"type\":\"message\",\"id\":\"msg\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude\",\"stop_reason\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n"+"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"partial\"}}\n\n")
	}))
	defer server.Close()
	runtime, _ := New()
	_, err := runtime.Run(context.Background(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "secret", Model: "model", UserMessage: "hi", Budget: agentruntime.RuntimeBudget{MaxModelCalls: 1}})
	if !errors.Is(err, ErrInvocation) {
		t.Fatalf("Run() error=%v, want invocation failure", err)
	}
}

func TestRuntimeZeroTimeoutAnthropicStreamRejectsTokenTruncation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Replace(anthropicTextStream("partial"), "end_turn", "max_tokens", 1))
	}))
	defer server.Close()
	runtime, _ := New()
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "secret", Model: "model", UserMessage: "hi", Budget: agentruntime.RuntimeBudget{MaxModelCalls: 1}})
	if err == nil || result.Presentation.FailureReason != "output_token_limit" {
		t.Fatalf("截断输出不能作为完整结果：result=%#v err=%v", result, err)
	}
}

type deadlineRecordingForwardTransport struct {
	base        http.RoundTripper
	hasDeadline bool
}

func (transport *deadlineRecordingForwardTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	_, transport.hasDeadline = request.Context().Deadline()
	return transport.base.RoundTrip(request)
}

func anthropicTextStream(text string) string {
	encoded, _ := json.Marshal(text)
	return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"type\":\"message\",\"id\":\"msg\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude\",\"stop_reason\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":" + string(encoded) + "}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
}

func anthropicToolStream() string {
	return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"type\":\"message\",\"id\":\"msg\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude\",\"stop_reason\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"call_1\",\"name\":\"get_status__v1\",\"input\":{}}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
}

func TestRuntimeChatProtocolsPreserveHistoryStructuredOutputAndUsage(t *testing.T) {
	tests := []struct {
		name, protocol, path, response, formatNeedle string
	}{
		{name: "OpenAI Chat Completions", protocol: string(modelconfig.ModelProtocolOpenAIChatCompletions), path: "/v1/chat/completions", formatNeedle: `"json_schema"`, response: `{"id":"chatcmpl_1","object":"chat.completion","model":"gpt-test","choices":[{"index":0,"message":{"role":"assistant","content":"{\"status\":\"ok\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":4,"total_tokens":15}}`},
		{name: "Anthropic Messages", protocol: string(modelconfig.ModelProtocolAnthropicMessages), path: "/v1/messages", formatNeedle: `"output_config"`, response: `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"{\"status\":\"ok\"}"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":11,"output_tokens":4}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var body []byte
			var authHeader, apiKeyHeader, anthropicVersion string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != test.path {
					http.Error(w, r.URL.Path, http.StatusNotFound)
					return
				}
				body, _ = io.ReadAll(r.Body)
				authHeader, apiKeyHeader, anthropicVersion = r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), r.Header.Get("Anthropic-Version")
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, test.response)
			}))
			defer server.Close()
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
				MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocol(test.protocol), BaseURL: server.URL + "/v1", APIKey: "secret", Model: strings.ToLower(strings.Fields(test.name)[0]) + "-test",
				SystemPrompt: "system", History: []agentruntime.RuntimeMessage{{Role: "user", Text: "old user"}, {Role: "assistant", Text: "old assistant"}}, UserMessage: "new user",
				StructuredOutput: &agentruntime.StructuredOutput{Name: "status", Description: "status result", Strict: true, Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["status"],"properties":{"status":{"type":"string"}}}`)},
				Budget:           agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1},
			})
			if err != nil {
				t.Fatalf("Run() error = %v, body=%s", err, body)
			}
			if result.Text != `{"status":"ok"}` || result.Usage.InputTokens != 11 || result.Usage.OutputTokens != 4 || result.Usage.TotalTokens != 15 || result.LastInputTokens != 11 {
				t.Fatalf("result = %#v", result)
			}
			encoded := string(body)
			for _, needle := range []string{"system", "old user", "old assistant", "new user", test.formatNeedle} {
				if !strings.Contains(encoded, needle) {
					t.Errorf("request %s missing %q", encoded, needle)
				}
			}
			if !strings.Contains(encoded, `"status"`) {
				t.Errorf("request %s missing JSON schema", encoded)
			}
			expectedModel := strings.ToLower(strings.Fields(test.name)[0]) + "-test"
			if !strings.Contains(encoded, `"model":"`+expectedModel+`"`) {
				t.Errorf("request %s missing model %q", encoded, expectedModel)
			}
			if modelconfig.ModelProtocol(test.protocol) == modelconfig.ModelProtocolAnthropicMessages {
				if apiKeyHeader != "secret" || anthropicVersion == "" {
					t.Errorf("Anthropic headers: x-api-key=%q version=%q", apiKeyHeader, anthropicVersion)
				}
			} else if authHeader != "Bearer secret" {
				t.Errorf("OpenAI Authorization=%q", authHeader)
			}
		})
	}
}

type sequenceTransport struct{ calls atomic.Int32 }

func (t *sequenceTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if t.calls.Add(1) == 1 {
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: request}, nil
}

func TestSingleAttemptTransportCancelsOnlyFailedGenerate(t *testing.T) {
	base := &sequenceTransport{}
	guard := &singleAttemptTransport{base: base}
	firstCtx, finishFirst := guard.begin(t.Context())
	request, _ := http.NewRequestWithContext(firstCtx, http.MethodPost, "https://provider.test", nil)
	if _, err := guard.RoundTrip(request); err == nil {
		t.Fatal("first RoundTrip error=nil")
	}
	if firstCtx.Err() == nil {
		t.Fatal("failed exchange did not cancel Generate context")
	}
	finishFirst()
	secondCtx, finishSecond := guard.begin(t.Context())
	defer finishSecond()
	request, _ = http.NewRequestWithContext(secondCtx, http.MethodPost, "https://provider.test", nil)
	response, err := guard.RoundTrip(request)
	if err != nil || response.StatusCode != http.StatusOK || secondCtx.Err() != nil || base.calls.Load() != 2 {
		t.Fatalf("second exchange response=%#v err=%v ctx=%v calls=%d", response, err, secondCtx.Err(), base.calls.Load())
	}
}

func TestAnthropicBaseURLAcceptsGatewayPrefixes(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"https://gateway.test", "https://gateway.test"},
		{"https://gateway.test/v1", "https://gateway.test"},
		{"https://gateway.test/anthropic", "https://gateway.test/anthropic"},
		{"https://gateway.test/anthropic/v1/", "https://gateway.test/anthropic"},
	} {
		if got := anthropicBaseURL(test.input); got != test.want {
			t.Errorf("anthropicBaseURL(%q)=%q, want %q", test.input, got, test.want)
		}
	}
}

func TestRuntimeRejectsMalformedProviderResponsesWithoutPanic(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{}`)
			}))
			defer server.Close()
			runtime, _ := New()
			_, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: protocol, BaseURL: server.URL, APIKey: "secret", Model: "model", UserMessage: "hi", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
			if err == nil {
				t.Fatal("Run() error=nil")
			}
		})
	}
}

func TestRuntimeChatProtocolsUseSingleGovernedToolLoop(t *testing.T) {
	tests := []struct {
		name                              string
		protocol                          modelconfig.ModelProtocol
		path, first, second, resultNeedle string
	}{
		{name: "openai", protocol: modelconfig.ModelProtocolOpenAIChatCompletions, path: "/v1/chat/completions", first: `{"id":"c1","object":"chat.completion","model":"gpt-test","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_status__v1","arguments":"{\"taskId\":\"t1\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`, second: `{"id":"c2","object":"chat.completion","model":"gpt-test","choices":[{"index":0,"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`, resultNeedle: `"role":"tool"`},
		{name: "anthropic", protocol: modelconfig.ModelProtocolAnthropicMessages, path: "/v1/messages", first: `{"id":"m1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"tool_use","id":"call_1","name":"get_status__v1","input":{"taskId":"t1"}}],"stop_reason":"tool_use","usage":{"input_tokens":7,"output_tokens":2}}`, second: `{"id":"m2","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":1}}`, resultNeedle: `"type":"tool_result"`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var requests atomic.Int32
			var secondBody string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != test.path {
					http.Error(w, "path", 404)
					return
				}
				n := requests.Add(1)
				raw, _ := io.ReadAll(r.Body)
				if n == 2 {
					secondBody = string(raw)
				}
				w.Header().Set("Content-Type", "application/json")
				if n == 1 {
					_, _ = io.WriteString(w, test.first)
				} else {
					_, _ = io.WriteString(w, test.second)
				}
			}))
			defer server.Close()
			executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: test.protocol, BaseURL: server.URL, APIKey: "secret", Model: test.name + "-test", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "status", AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{Name: "get_status", Version: "v1", Description: "status", InputSchema: json.RawMessage(`{"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"]}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}, executor), Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 2, MaxToolCalls: 1}})
			if err != nil {
				t.Fatalf("Run() error=%v second=%s", err, secondBody)
			}
			if result.Text != "done" || result.Usage.ToolCalls != 1 || requests.Load() != 2 || len(executor.calls) != 1 || !strings.Contains(secondBody, test.resultNeedle) || !strings.Contains(secondBody, "running") {
				t.Fatalf("result=%#v requests=%d calls=%#v second=%s", result, requests.Load(), executor.calls, secondBody)
			}
		})
	}
}

func TestRuntimeChatProtocolsAllowUnlimitedToolLoops(t *testing.T) {
	const toolCalls = 17
	tests := []struct {
		name     string
		protocol modelconfig.ModelProtocol
		path     string
		tool     string
		final    string
	}{
		{name: "openai chat completions", protocol: modelconfig.ModelProtocolOpenAIChatCompletions, path: "/v1/chat/completions", tool: `{"id":"tool","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_status__v1","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`, final: `{"id":"final","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`},
		{name: "anthropic messages", protocol: modelconfig.ModelProtocolAnthropicMessages, path: "/v1/messages", tool: `{"id":"tool","type":"message","role":"assistant","model":"claude-test","content":[{"type":"tool_use","id":"call_1","name":"get_status__v1","input":{}}],"stop_reason":"tool_use"}`, final: `{"id":"final","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path != test.path {
					http.Error(writer, "unexpected path", http.StatusNotFound)
					return
				}
				requests++
				writer.Header().Set("Content-Type", "application/json")
				if requests <= toolCalls {
					_, _ = io.WriteString(writer, test.tool)
					return
				}
				_, _ = io.WriteString(writer, test.final)
			}))
			defer server.Close()

			executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
				MaxOutputTokens: 65536, Protocol: test.protocol, BaseURL: server.URL, APIKey: "secret", Model: "model", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "status",
				AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{Name: "get_status", Version: "v1", Description: "status", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}, executor),
				Budget:          agentruntime.RuntimeBudget{Timeout: 5 * time.Second},
			})
			if err != nil || result.Text != "done" || result.Usage.ModelCalls != toolCalls+1 || result.Usage.ToolCalls != toolCalls || len(executor.calls) != toolCalls || requests != toolCalls+1 {
				t.Fatalf("result=%#v err=%v executor=%d requests=%d", result, err, len(executor.calls), requests)
			}
		})
	}
}

func TestRuntimeDoesNotExecuteToolCallsTruncatedAtOutputLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"chat_limited_tool","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_status__v1","arguments":"{\"taskId\":\"t1\"}"}}]},"finish_reason":"length"}],"usage":{"prompt_tokens":3,"completion_tokens":4096,"total_tokens":4099}}`)
	}))
	defer server.Close()

	executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
	runtime, _ := New()
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolOpenAIChatCompletions, BaseURL: server.URL, APIKey: "fixture-secret", Model: "fixture-model", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "status", AdditionalTools: authorizedTestQueryTools(t, workspaceagent.QueryToolDefinition{Name: "get_status", Version: "v1", Description: "status", InputSchema: json.RawMessage(`{"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"]}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}, executor), Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 2, MaxToolCalls: 1}})
	if !errors.Is(err, ErrInvocation) || result.Presentation.FailureReason != "output_token_limit" || len(executor.calls) != 0 {
		t.Fatalf("Run() result=%#v err=%v tool calls=%#v", result, err, executor.calls)
	}
}

func TestRuntimeDoesNotRetryProviderErrorsOrLeakSecrets(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages} {
		for _, statusCode := range []int{http.StatusInternalServerError, http.StatusTooManyRequests} {
			t.Run(string(protocol)+"/"+http.StatusText(statusCode), func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					http.Error(w, "secret leaked", statusCode)
				}))
				defer server.Close()
				runtime, _ := New()
				_, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: protocol, BaseURL: server.URL, APIKey: "secret", Model: "model", UserMessage: "hi", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
				if err == nil || err.Error() != ErrInvocation.Error() || strings.Contains(err.Error(), "secret") || calls.Load() != 1 {
					t.Fatalf("err=%v calls=%d", err, calls.Load())
				}
			})
		}
	}
}

func TestChatProtocolsDoNotRetryNetworkErrors(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				connection, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = connection.Close()
				}
			}))
			defer server.Close()
			runtime, _ := New()
			_, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: protocol, BaseURL: server.URL, APIKey: "secret", Model: "model", UserMessage: "hi", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
			if err == nil || calls.Load() != 1 {
				t.Fatalf("Run() error=%v, upstream calls=%d", err, calls.Load())
			}
		})
	}
}
