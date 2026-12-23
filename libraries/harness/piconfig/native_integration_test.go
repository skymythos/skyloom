package piconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type nativeReasoningCase struct {
	name, model, protocol, level, defaultLevel, levels string
}

// 验证 Build 的配置经过固定 Pi CLI、会话状态与厂商请求适配后仍然成立。
func TestNativePiReasoningRequests(t *testing.T) {
	cli := nativePiCLI(t)
	cases := []nativeReasoningCase{
		{"unknown-responses-default", "new-responses-model", ProtocolOpenAIResponses, "default", "default", "default off minimal low medium high xhigh max"},
		{"unknown-responses-off", "new-responses-model", ProtocolOpenAIResponses, "off", "default", "default off minimal low medium high xhigh max"},
		{"unknown-chat-default", "new-chat-model", ProtocolOpenAIChatCompletions, "default", "default", "default off minimal low medium high xhigh max"},
		{"unknown-chat-medium", "new-chat-model", ProtocolOpenAIChatCompletions, "medium", "default", "default off minimal low medium high xhigh max"},
		{"unknown-messages-default", "new-messages-model", ProtocolAnthropicMessages, "default", "default", "default off low medium high xhigh max"},
		{"unknown-messages-xhigh", "new-messages-model", ProtocolAnthropicMessages, "xhigh", "default", "default off low medium high xhigh max"},
		{"sonnet55-medium", "claude-sonnet-5-5", ProtocolAnthropicMessages, "medium", "default", "default off low medium high xhigh max"},
		{"haiku55-max", "claude-haiku-5-5", ProtocolAnthropicMessages, "max", "default", "default off low medium high xhigh max"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) { runNativeReasoningCase(t, cli, test) })
	}
}

func runNativeReasoningCase(t *testing.T, cli string, test nativeReasoningCase) {
	t.Helper()
	requests := make(chan map[string]any, 1)
	server := nativeProviderServer(t, test.protocol, requests)
	model := nativeModel(test.model, test.protocol, server.URL)
	client := startNativePi(t, cli, []Model{model})
	assertNativeState(t, client, test.model, test.defaultLevel)
	assertNativeLevels(t, client, test.levels)
	client.call(t, "set_thinking_level", map[string]any{"level": test.level})
	assertNativeState(t, client, test.model, test.level)
	client.call(t, "prompt", map[string]any{"message": "Reply only OK. Do not use tools."})
	request := nativeRequest(t, client.ctx, requests)
	assertNativeRequest(t, test, request)
	client.awaitAgentEnd(t)
	state := client.call(t, "get_state", nil)
	if state["isStreaming"] != false || state["pendingMessageCount"] != float64(0) {
		t.Fatalf("Pi did not settle: %#v", state)
	}
}

func nativeModel(id, protocol, baseURL string) Model {
	return Model{Route: Route{ProviderID: ProviderID, ModelID: id}, BaseURL: baseURL + "/v1",
		Protocol: protocol, APIKeyEnvironment: "FUSION_PI_TEST_KEY", ContextWindowTokens: 128000,
		MaxOutputTokens: 4096, Inputs: []string{"text"}}
}

func assertNativeState(t *testing.T, client *nativeRPCClient, model, level string) {
	t.Helper()
	state := client.call(t, "get_state", nil)
	selected, ok := state["model"].(map[string]any)
	if !ok || selected["id"] != model || selected["provider"] != ProviderID || state["thinkingLevel"] != level {
		t.Fatalf("Pi state model=%s level=%s: %#v", model, level, state)
	}
}

func assertNativeLevels(t *testing.T, client *nativeRPCClient, levels string) {
	t.Helper()
	result := client.call(t, "get_available_thinking_levels", nil)
	encoded, err := json.Marshal(result["levels"])
	if err != nil {
		t.Fatal(err)
	}
	var actual []string
	if err := json.Unmarshal(encoded, &actual); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, strings.Fields(levels)) {
		t.Fatalf("Pi levels = %v, want %s", actual, levels)
	}
}

func assertNativeRequest(t *testing.T, test nativeReasoningCase, request map[string]any) {
	t.Helper()
	if request["model"] != test.model {
		t.Fatalf("model = %#v", request)
	}
	if test.protocol == ProtocolOpenAIResponses {
		assertNativeResponsesStrictFlag(t, request)
	}
	if test.level == "default" {
		assertNativeDefaultRequest(t, request)
		return
	}
	switch test.protocol {
	case ProtocolOpenAIResponses:
		effort := test.level
		if effort == "off" {
			effort = "none"
		}
		assertNativeObject(t, request, "reasoning", "effort", effort)
	case ProtocolAnthropicMessages:
		assertNativeMessagesRequest(t, test.level, request)
	case ProtocolOpenAIChatCompletions:
		assertNativeChatRequest(t, test.level, request)
	}
}

func assertNativeResponsesStrictFlag(t *testing.T, request map[string]any) {
	t.Helper()
	tools, ok := request["tools"].([]any)
	if !ok || len(tools) == 0 {
		t.Fatalf("missing Responses tools: %#v", request)
	}
	for _, value := range tools {
		tool, ok := value.(map[string]any)
		if !ok || tool["type"] != "function" {
			continue
		}
		if _, isBool := tool["strict"].(bool); !isBool {
			t.Fatalf("Responses function tool omitted strict flag: %#v", tool)
		}
	}
}

func TestNativePiResponsesUnconstrainedToolSendsStrictFalse(t *testing.T) {
	cli := nativePiCLI(t)
	requests := make(chan map[string]any, 1)
	server := nativeProviderServer(t, ProtocolOpenAIResponses, requests)
	model := nativeModel("gpt-6.1-terra", ProtocolOpenAIResponses, server.URL)
	directory := writeNativePiConfig(t, []Model{model})
	core := filepath.Join(filepath.Dir(cli), "core")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	script := `
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
const core = pathToFileURL(process.argv[1] + '/');
const cwd = process.argv[2];
const load = name => import(new URL(name + '.js', core));
const {ModelRuntime} = await load('model-runtime');
const {AuthStorage} = await load('auth-storage');
const {InMemoryCodingAgentModelsStore} = await load('models-store');
const runtime = await ModelRuntime.create({modelsPath:cwd + '/models.json',
  credentials:AuthStorage.inMemory(),modelsStore:new InMemoryCodingAgentModelsStore(),allowModelNetwork:false});
const model = runtime.getModel('fusion-development-gateway', 'gpt-6.1-terra');
assert.ok(model);
const context = {systemPrompt:'Reply OK.',messages:[{role:'user',content:'Hello.',timestamp:0}],
  tools:[{name:'project_thread_dispatch__v1',description:'Dispatch',parameters:{type:'object',required:['workItemId'],properties:{workItemId:{type:'string'},modelRef:{type:'object'}},additionalProperties:false}}]};
const res = await runtime.complete(model, context, {apiKey:'offline-test-key',maxTokens:256,maxRetries:0});
assert.equal(res.stopReason, 'stop');
`
	command := exec.CommandContext(ctx, "node", "--input-type=module", "-e", script, core, directory)
	command.Dir, command.Env = directory, nativePiEnvironment(directory)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("native responses tool check: %v\n%s", err, output)
	}
	req := nativeRequest(t, ctx, requests)
	tools, ok := req["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("unexpected tools: %#v", req["tools"])
	}
	tool := tools[0].(map[string]any)
	if strict, present := tool["strict"]; !present || strict != false {
		t.Fatalf("unconstrained MCP tool did not send strict=false: %#v", tool)
	}
}

func assertNativeDefaultRequest(t *testing.T, request map[string]any) {
	t.Helper()
	for _, field := range []string{"thinking", "output_config", "reasoning", "reasoning_effort", "enable_thinking"} {
		if _, present := request[field]; present {
			t.Fatalf("default request imposed %s: %#v", field, request)
		}
	}
}

func assertNativeMessagesRequest(t *testing.T, level string, request map[string]any) {
	t.Helper()
	if level == "off" {
		assertNativeObject(t, request, "thinking", "type", "disabled")
		if _, exists := request["output_config"]; exists {
			t.Fatalf("disabled thinking sent effort: %#v", request)
		}
		return
	}
	assertNativeObject(t, request, "thinking", "type", "adaptive")
	assertNativeObject(t, request, "output_config", "effort", level)
}

func assertNativeChatRequest(t *testing.T, level string, request map[string]any) {
	t.Helper()
	effort := level
	if effort == "off" {
		effort = "none"
	}
	if request["reasoning_effort"] != effort {
		t.Fatalf("reasoning effort = %#v, want %s", request, effort)
	}
	for _, forbidden := range []string{"thinking", "enable_thinking", "store", "max_completion_tokens"} {
		if _, exists := request[forbidden]; exists {
			t.Fatalf("DeepSeek request included %s: %#v", forbidden, request)
		}
	}
	if request["max_tokens"] != float64(4096) {
		t.Fatalf("DeepSeek max_tokens = %#v", request["max_tokens"])
	}
	assertNativeSystemRole(t, request)
}

func assertNativeSystemRole(t *testing.T, request map[string]any) {
	t.Helper()
	messages, ok := request["messages"].([]any)
	if !ok || len(messages) == 0 {
		t.Fatalf("missing chat messages: %#v", request)
	}
	first, ok := messages[0].(map[string]any)
	if !ok || first["role"] != "system" {
		t.Fatalf("DeepSeek requires system role: %#v", messages)
	}
	for _, value := range messages {
		message, ok := value.(map[string]any)
		if !ok || message["role"] == "developer" {
			t.Fatalf("invalid DeepSeek message: %#v", value)
		}
	}
}

func assertNativeObject(t *testing.T, body map[string]any, object, key string, expected any) {
	t.Helper()
	value, ok := body[object].(map[string]any)
	if !ok || value[key] != expected {
		t.Fatalf("%s.%s = %#v, want %#v; request=%#v", object, key, value, expected, body)
	}
}

func nativeRequest(t *testing.T, ctx context.Context, requests <-chan map[string]any) map[string]any {
	t.Helper()
	select {
	case request := <-requests:
		return request
	case <-ctx.Done():
		t.Fatalf("Pi did not reach local provider: %v", ctx.Err())
		return nil
	}
}

func nativeProviderServer(t *testing.T, protocol string, requests chan<- map[string]any) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer func() {
			if err := request.Body.Close(); err != nil {
				t.Errorf("close provider request: %v", err)
			}
		}()
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode provider request: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case requests <- body:
		default:
			t.Error("unexpected additional provider request")
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		if _, err := writer.Write([]byte(nativeSSE(protocol))); err != nil {
			t.Errorf("write local provider SSE: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// 受管协议拒绝非法值；不同型号不再改变同一协议的档位和默认值。
func TestNativePiRejectsUnsupportedLevelOnModelSwitch(t *testing.T) {
	cli := nativePiCLI(t)
	models := []Model{nativeModel("gpt-6.1-sol", ProtocolOpenAIResponses, "http://127.0.0.1:1"), nativeModel("unregistered-model", ProtocolOpenAIResponses, "http://127.0.0.1:1")}
	client := startNativePi(t, cli, models)
	for _, level := range []string{"off", "minimal", "medium", "xhigh"} {
		client.call(t, "set_thinking_level", map[string]any{"level": level})
		assertNativeState(t, client, "gpt-6.1-sol", level)
	}
	for _, level := range []string{"invalid", "none", ""} {
		response := client.response(t, "set_thinking_level", map[string]any{"level": level})
		if response["success"] != false || response["error"] == nil {
			t.Fatalf("invalid effort %q was accepted: %#v", level, response)
		}
		assertNativeState(t, client, "gpt-6.1-sol", "xhigh")
	}
	client.call(t, "set_model", map[string]any{"provider": ProviderID, "modelId": "unregistered-model"})
	assertNativeState(t, client, "unregistered-model", "default")
	assertNativeLevels(t, client, "default off minimal low medium high xhigh max")
	client.call(t, "set_thinking_level", map[string]any{"level": "off"})
	assertNativeState(t, client, "unregistered-model", "off")
	client.call(t, "set_model", map[string]any{"provider": ProviderID, "modelId": "gpt-6.1-sol"})
	assertNativeState(t, client, "gpt-6.1-sol", "default")
}

func TestNativePiProviderRejectsEffortWithoutFallback(t *testing.T) {
	cli := nativePiCLI(t)
	for _, protocol := range []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions} {
		t.Run(protocol, func(t *testing.T) {
			requests := make(chan map[string]any, 2)
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				defer func() { _ = request.Body.Close() }()
				var body map[string]any
				if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
					t.Errorf("decode rejected provider request: %v", err)
				}
				requests <- body
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusBadRequest)
				_, _ = writer.Write([]byte(`{"error":{"type":"invalid_request_error","message":"effort xhigh rejected by fixture"}}`))
			}))
			defer server.Close()
			client := startNativePi(t, cli, []Model{nativeModel("unregistered-model", protocol, server.URL)})
			client.call(t, "set_thinking_level", map[string]any{"level": "xhigh"})
			client.call(t, "prompt", map[string]any{"message": "Reply OK."})
			assertNativeRequest(t, nativeReasoningCase{model: "unregistered-model", protocol: protocol, level: "xhigh"}, nativeRequest(t, client.ctx, requests))
			for {
				event := client.next(t)
				if event["type"] != "agent_end" {
					continue
				}
				messages, ok := event["messages"].([]any)
				if !ok || len(messages) == 0 {
					t.Fatalf("provider rejection disappeared: %#v", event)
				}
				message, ok := messages[len(messages)-1].(map[string]any)
				if !ok || message["stopReason"] != "error" || !strings.Contains(fmt.Sprint(message["errorMessage"]), "effort xhigh rejected by fixture") {
					t.Fatalf("provider rejection was not reported: %#v", message)
				}
				break
			}
			select {
			case request := <-requests:
				t.Fatalf("provider rejection triggered a fallback: %#v", request)
			default:
			}
			assertNativeState(t, client, "unregistered-model", "xhigh")
		})
	}
}
