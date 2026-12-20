package piconfig

import (
	"strings"
	"testing"
)

// 真实 CLI 验证同一型号的不同协议选项，以及每个档位的请求原值。
func TestNativePiDeepSeekProtocolThinkingRequests(t *testing.T) {
	cli := nativePiCLI(t)
	for _, modelID := range []string{"deepseek-v4.1-flash", "deepseek-v4.1-flash-1017"} {
		for _, protocol := range []string{ProtocolOpenAIChatCompletions, ProtocolOpenAIResponses, ProtocolAnthropicMessages} {
			t.Run(modelID+"/"+protocol, func(t *testing.T) {
				runNativeProtocolThinkingCase(t, cli, modelID, protocol)
			})
		}
	}
}

func runNativeProtocolThinkingCase(t *testing.T, cli, modelID, protocol string) {
	t.Helper()
	levels := "default off minimal low medium high xhigh max"
	if protocol == ProtocolAnthropicMessages {
		levels = "default off low medium high xhigh max"
	}
	requests := make(chan map[string]any, 1)
	server := nativeProviderServer(t, protocol, requests)
	client := startNativePi(t, cli, []Model{nativeModel(modelID, protocol, server.URL)})
	assertNativeState(t, client, modelID, "default")
	assertNativeLevels(t, client, levels)

	// 首次请求不调用 set_thinking_level，避免仅证明显式 default 的行为。
	requestNativeDeepSeekPrompt(t, client, requests, nativeReasoningCase{model: modelID, protocol: protocol, level: "default"})
	for level := range strings.FieldsSeq(levels) {
		if level == "default" {
			continue
		}
		client.call(t, "set_thinking_level", map[string]any{"level": level})
		assertNativeState(t, client, modelID, level)
		requestNativeDeepSeekPrompt(t, client, requests, nativeReasoningCase{model: modelID, protocol: protocol, level: level})
	}
	// 显式选择后再恢复 default，历史选择不能继续影响请求。
	client.call(t, "set_thinking_level", map[string]any{"level": "default"})
	assertNativeState(t, client, modelID, "default")
	requestNativeDeepSeekPrompt(t, client, requests, nativeReasoningCase{model: modelID, protocol: protocol, level: "default"})
}

func requestNativeDeepSeekPrompt(t *testing.T, client *nativeRPCClient, requests <-chan map[string]any, test nativeReasoningCase) {
	t.Helper()
	client.call(t, "prompt", map[string]any{"message": "Reply only OK. Do not use tools."})
	assertNativeRequest(t, test, nativeRequest(t, client.ctx, requests))
	client.awaitAgentEnd(t)
}
