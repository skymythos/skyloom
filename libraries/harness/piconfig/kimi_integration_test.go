package piconfig

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// URL 路径含 Moonshot 标识，使真实 Pi 的旧厂商检测也参与兼容配置验证。
func TestNativePiKimiReasoningRequests(t *testing.T) {
	cli := nativePiCLI(t)
	for _, level := range []string{"default", "off", "minimal", "low", "medium", "high", "xhigh", "max"} {
		t.Run(level, func(t *testing.T) {
			requests := make(chan map[string]any, 1)
			server := nativeProviderServer(t, ProtocolOpenAIChatCompletions, requests)
			model := nativeModel("kimi-k3", ProtocolOpenAIChatCompletions, server.URL+"/api.moonshot.cn")
			client := startNativePi(t, cli, []Model{model})
			assertNativeState(t, client, "kimi-k3", "default")
			assertNativeLevels(t, client, "default off minimal low medium high xhigh max")
			client.call(t, "set_thinking_level", map[string]any{"level": level})
			assertNativeState(t, client, "kimi-k3", level)
			client.call(t, "prompt", map[string]any{"message": "Reply only OK. Do not use tools."})
			assertKimiRequest(t, nativeRequest(t, client.ctx, requests), level)
			client.awaitAgentEnd(t)
		})
	}
}

func assertKimiRequest(t *testing.T, request map[string]any, effort string) {
	t.Helper()
	if request["model"] != "kimi-k3" || request["max_completion_tokens"] != float64(4096) {
		t.Fatalf("invalid Kimi model or token limit: %#v", request)
	}
	if effort == "default" {
		effort = ""
	}
	if effort == "off" {
		effort = "none"
	}
	actual, present := request["reasoning_effort"]
	if effort == "" && present || effort != "" && actual != effort {
		t.Fatalf("Kimi reasoning_effort = %#v, want %q", actual, effort)
	}
	for _, forbidden := range []string{"thinking", "enable_thinking", "store", "max_tokens", "temperature", "top_p"} {
		if _, exists := request[forbidden]; exists {
			t.Fatalf("Kimi request included %s: %#v", forbidden, request)
		}
	}
	assertNativeSystemRole(t, request)
}

// 验证直接 complete 省略参数时的默认推理行为，以及工具和后续轮保留推理内容。
func TestNativePiKimiDefaultAndPreservedReasoning(t *testing.T) {
	cli := nativePiCLI(t)
	requests := make(chan map[string]any, 3)
	server := kimiReasoningServer(t, requests)
	directory := writeNativePiConfig(t, []Model{nativeModel("kimi-k3", ProtocolOpenAIChatCompletions, server.URL+"/api.moonshot.cn")})
	core := filepath.Join(filepath.Dir(cli), "core")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "node", "--input-type=module", "-e", kimiPreservedRequestScript, core, directory)
	command.Dir, command.Env = directory, nativePiEnvironment(directory)
	output, err := command.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "Kimi default and preserved requests passed" {
		t.Fatalf("native Kimi complete: %v\n%s", err, output)
	}
	for index, effort := range []string{"", "high", "max"} {
		request := nativeRequest(t, ctx, requests)
		assertKimiRequest(t, request, effort)
		assertKimiStrictTool(t, request)
		if index > 0 {
			assertKimiPreservedMessages(t, request, index)
		}
	}
}

func assertKimiStrictTool(t *testing.T, request map[string]any) {
	t.Helper()
	tools, ok := request["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("missing Kimi strict tool: %#v", request)
	}
	tool, ok := tools[0].(map[string]any)
	if !ok {
		t.Fatalf("invalid Kimi tool: %#v", tools[0])
	}
	assertNativeObject(t, tool, "function", "strict", true)
}

func assertKimiPreservedMessages(t *testing.T, request map[string]any, turn int) {
	t.Helper()
	messages := request["messages"].([]any)
	var assistants []map[string]any
	var result map[string]any
	for _, value := range messages {
		message := value.(map[string]any)
		switch message["role"] {
		case "assistant":
			assistants = append(assistants, message)
		case "tool":
			result = message
		}
	}
	if len(assistants) != turn || assistants[0]["reasoning_content"] != "local tool reasoning" || result["tool_call_id"] != "kimi-call" || result["content"] != "tool OK" {
		t.Fatalf("lost Kimi reasoning or tool result: %#v", messages)
	}
	calls, ok := assistants[0]["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("lost Kimi tool call: %#v", assistants[0])
	}
	call := calls[0].(map[string]any)
	if call["id"] != "kimi-call" || call["type"] != "function" {
		t.Fatalf("changed Kimi tool call: %#v", call)
	}
	assertNativeObject(t, call, "function", "name", "noop")
	assertNativeObject(t, call, "function", "arguments", "{}")
	if turn == 2 && (assistants[1]["reasoning_content"] != "local answer reasoning" || assistants[1]["content"] != "OK") {
		t.Fatalf("lost Kimi later-turn reasoning: %#v", assistants[1])
	}
}

func kimiReasoningServer(t *testing.T, requests chan<- map[string]any) *httptest.Server {
	t.Helper()
	responses := make(chan string, 3)
	responses <- kimiToolSSE
	responses <- "data: {\"id\":\"chat-local\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"local answer reasoning\"},\"finish_reason\":null}]}\n\n" + nativeSSE(ProtocolOpenAIChatCompletions)
	responses <- nativeSSE(ProtocolOpenAIChatCompletions)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer func() {
			if err := request.Body.Close(); err != nil {
				t.Errorf("close Kimi request: %v", err)
			}
		}()
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode Kimi request: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case response := <-responses:
			requests <- body
			writer.Header().Set("Content-Type", "text/event-stream")
			if _, err := writer.Write([]byte(response)); err != nil {
				t.Errorf("write Kimi SSE: %v", err)
			}
		default:
			t.Error("unexpected additional Kimi request")
			writer.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

const kimiToolSSE = "data: {\"id\":\"chat-local\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"local tool reasoning\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"chat-local\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"kimi-call\",\"type\":\"function\",\"function\":{\"name\":\"noop\",\"arguments\":\"{}\"}}]},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"chat-local\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n" +
	"data: [DONE]\n\n"

const kimiPreservedRequestScript = `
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
const model = runtime.getModel('fusion-development-gateway', 'kimi-k3');
assert.ok(model);
const options = {apiKey:'offline-test-key',maxTokens:4096,maxRetries:0};
const context = {systemPrompt:'Reply OK.',messages:[{role:'user',content:'Call noop.',timestamp:0}],
  tools:[{name:'noop',description:'Return OK.',parameters:{type:'object',properties:{},additionalProperties:false},
    constrainedSampling:{type:'json_schema',strict:'require'}}]};
const first = await runtime.complete(model, context, options);
assert.equal(first.stopReason, 'toolUse');
context.messages.push(first, {role:'toolResult',toolCallId:'kimi-call',toolName:'noop',
  content:[{type:'text',text:'tool OK'}],isError:false,timestamp:1});
const second = await runtime.complete(model, context, {...options,reasoningEffort:'high'});
assert.equal(second.stopReason, 'stop');
context.messages.push(second, {role:'user',content:'Again.',timestamp:2});
const third = await runtime.complete(model, context, {...options,reasoningEffort:'max'});
assert.equal(third.stopReason, 'stop');
console.log('Kimi default and preserved requests passed');
`
