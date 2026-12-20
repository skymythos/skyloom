package piconfig

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 型号与旧别名不能改变 Chat Completions 的显式 effort。
func TestNativePiZhipuProtocolReasoningRequests(t *testing.T) {
	cli := nativePiCLI(t)
	for _, model := range []string{"glm-5.2", "glm-5.3", "glm-5.3-flash", "glm-5.3-flashx"} {
		t.Run(model, func(t *testing.T) {
			runNativeProtocolThinkingCase(t, cli, model, ProtocolOpenAIChatCompletions)
		})
	}
}

// 直接调用 SDK 不传 reasoningEffort 时，三个协议都不添加强度控制。
func TestNativePiDefaultProviderRequests(t *testing.T) {
	cli := nativePiCLI(t)
	for _, protocol := range []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions} {
		t.Run(protocol, func(t *testing.T) {
			const model = "unregistered-model"
			requests := make(chan map[string]any, 1)
			server := nativeProviderServer(t, protocol, requests)
			directory := writeNativePiConfig(t, []Model{nativeModel(model, protocol, server.URL)})
			core := filepath.Join(filepath.Dir(cli), "core")
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, "node", "--input-type=module", "-e", nativeDefaultRequestScript, core, directory, model)
			command.Dir, command.Env = directory, nativePiEnvironment(directory)
			output, err := command.CombinedOutput()
			if err != nil || strings.TrimSpace(string(output)) != "default request passed" {
				t.Fatalf("native default provider request: %v\n%s", err, output)
			}
			request := nativeRequest(t, ctx, requests)
			if request["model"] != model {
				t.Fatalf("default provider changed model: %#v", request)
			}
			assertNativeDefaultRequest(t, request)
		})
	}
}

const nativeDefaultRequestScript = `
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
const model = runtime.getModel('fusion-development-gateway', process.argv[3]);
assert.ok(model);
const result = await runtime.complete(model, {systemPrompt:'Reply OK.', messages:[
  {role:'user',content:'OK',timestamp:0}]}, {apiKey:'offline-test-key',maxTokens:4096,maxRetries:0});
assert.equal(result.stopReason,'stop');
console.log('default request passed');
`
