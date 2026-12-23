package llmgateway

import (
	"slices"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// SelectAgentProtocol 在接受 Turn 前按能力选择协议，不在调用失败后切换。
// Messages 优先于 Responses，Chat Completions 最后；能力集合缺失或为空时拒绝执行。
func SelectAgentProtocol(supported []runnerv1.ModelProtocol) (runnerv1.ModelProtocol, bool) {
	for _, preferred := range []runnerv1.ModelProtocol{
		runnerv1.ModelProtocolAnthropicMessages,
		runnerv1.ModelProtocolOpenAIResponses,
		runnerv1.ModelProtocolOpenAIChatCompletions,
	} {
		for _, protocol := range supported {
			if protocol == preferred {
				return preferred, true
			}
		}
	}
	return "", false
}

// SelectCLIProtocol 按适配器的协议顺序选择模型声明能力的交集。
// 同时支持 Messages 与 Responses 的模型绑定 Codex 时返回 Responses；能力缺失或无交集时返回 false。
func SelectCLIProtocol(supported []runnerv1.ModelProtocol, adapterProtocols []string) (runnerv1.ModelProtocol, bool) {
	for _, adapterProtocol := range adapterProtocols {
		for _, protocol := range supported {
			if string(protocol) == adapterProtocol && protocol.Valid() {
				return protocol, true
			}
		}
	}
	return "", false
}

// SelectAgentRuntime 根据模型声明的协议选择默认 Harness；缺少所需容量时拒绝新执行。
func SelectAgentRuntime(supported []runnerv1.ModelProtocol, contextTokens, outputTokens int) (string, bool) {
	for _, preferred := range []runnerv1.ModelProtocol{
		runnerv1.ModelProtocolAnthropicMessages,
		runnerv1.ModelProtocolOpenAIResponses,
		runnerv1.ModelProtocolOpenAIChatCompletions,
	} {
		if !slices.Contains(supported, preferred) {
			continue
		}
		runtime, ok := agentruntime.Default(preferred)
		if !ok || agentruntime.RequiresTokenCapacities(runtime.RuntimeID) && (contextTokens <= 0 || outputTokens <= 0) {
			continue
		}
		return runtime.RuntimeID, true
	}
	return "", false
}

// selectCompatibleAgentRuntime 返回已注册且协议、容量均满足的 Harness。
func selectCompatibleAgentRuntime(runtimeID string, supported []runnerv1.ModelProtocol, contextTokens, outputTokens int) (string, bool) {
	runtime, ok := agentruntime.Lookup(runtimeID)
	if !ok {
		return "", false
	}
	if _, compatible := SelectCLIProtocol(supported, runtime.ModelProtocols); !compatible {
		return "", false
	}
	if agentruntime.RequiresTokenCapacities(runtime.RuntimeID) && (contextTokens <= 0 || outputTokens <= 0) {
		return "", false
	}
	return runtime.RuntimeID, true
}
