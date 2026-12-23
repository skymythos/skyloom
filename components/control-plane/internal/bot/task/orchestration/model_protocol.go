package remotetask

import (
	"fmt"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// newTaskModelCapabilities 只将新 Task 的旧模型解析结果升级为显式能力集合。
// 历史记录保留 nil，避免恢复时改变原来的协议与 Runtime 摘要。
func newTaskModelCapabilities(model llmgateway.ResolvedModel) llmgateway.ResolvedModel {
	if model.SupportedProtocols == nil {
		model.SupportedProtocols = []runnerv1.ModelProtocol{model.Protocol}
	}
	return model
}

func modelProtocolStrings(protocols []runnerv1.ModelProtocol) []string {
	if protocols == nil {
		return nil
	}
	result := make([]string, len(protocols))
	for i, protocol := range protocols {
		result[i] = string(protocol)
	}
	return result
}

func frozenSupportedProtocols(model ModelSelection) []runnerv1.ModelProtocol {
	if model.SupportedProtocols == nil {
		return nil
	}
	result := make([]runnerv1.ModelProtocol, len(model.SupportedProtocols))
	for i, protocol := range model.SupportedProtocols {
		result[i] = runnerv1.ModelProtocol(protocol)
	}
	return result
}

func normalizedModelProtocols(protocols []runnerv1.ModelProtocol) []string {
	result := modelProtocolStrings(protocols)
	slices.Sort(result)
	return slices.Compact(result)
}

func selectTaskCLIProtocol(model llmgateway.ResolvedModel, runtimeID string) (runnerv1.ModelProtocol, bool) {
	descriptor, exists := agentruntime.Lookup(runtimeID)
	if !exists {
		return "", false
	}
	return llmgateway.SelectCLIProtocol(model.SupportedProtocols, descriptor.ModelProtocols)
}

func modelTokenCapacityAvailable(model llmgateway.ResolvedModel) bool {
	return model.ContextWindowTokens > 0 && model.MaxOutputTokens > 0
}

// freezeTaskModelProtocol 在副作用前验证每个 Stage 的协议；混合 CLI 保留模型默认协议，节点分别冻结。
func freezeTaskModelProtocol(request CreateRequest, model llmgateway.ResolvedModel) (llmgateway.ResolvedModel, error) {
	flow, err := frozenExecutableFlow(request)
	if err != nil {
		return model, err
	}
	protocols := map[runnerv1.ModelProtocol]bool{}
	for _, stage := range flow.WorkNodes {
		runtimeID := strings.TrimSpace(stage.AgentRuntime.Name)
		if runtimeID == "" {
			runtimeID = agentruntime.DefaultTaskRuntimeID
		}
		protocol, err := taskStageProtocol(model, stage.ID, runtimeID)
		if err != nil {
			return model, err
		}
		protocols[protocol] = true
	}
	if len(protocols) == 0 {
		return model, fmt.Errorf("task has no executable model protocol")
	}
	if len(protocols) == 1 {
		for protocol := range protocols {
			model.Protocol = protocol
		}
	}
	model.BaseURL = llmgateway.RuntimeBaseURL(taskModelBaseURL(model), model.Protocol)
	return model, nil
}

// refreshedFrozenModel 只续期凭据；目录协议变化不能改写既有 Task 的执行合同。
// 旧 Responses 任务遇到当前 Messages 目录 → 仍使用 Responses，且不注入新能力集合。
func refreshedFrozenModel(frozen ModelSelection, live llmgateway.ResolvedModel) llmgateway.ResolvedModel {
	live.Protocol = frozenModelProtocol(frozen)
	live.SupportedProtocols = frozenSupportedProtocols(frozen)
	live.ContextWindowTokens = frozen.ContextWindowTokens
	live.MaxOutputTokens = frozen.MaxOutputTokens
	live.InputModalities = slices.Clone(frozen.InputModalities)
	live.Pricing = frozen.Pricing
	live.BaseURL = llmgateway.RuntimeBaseURL(taskModelBaseURL(live), live.Protocol)
	return live
}

func taskStageProtocol(model llmgateway.ResolvedModel, stageID, runtimeID string) (runnerv1.ModelProtocol, error) {
	protocol, ok := selectTaskCLIProtocol(model, runtimeID)
	if !ok {
		return "", fmt.Errorf("worknode %q Agent Runtime %q has no compatible model protocol", stageID, runtimeID)
	}
	if agentruntime.RequiresTokenCapacities(runtimeID) && !modelTokenCapacityAvailable(model) {
		return "", fmt.Errorf("worknode %q Agent Runtime %q requires positive model context window and maximum output tokens", stageID, runtimeID)
	}
	return protocol, nil
}

func taskModelBaseURL(model llmgateway.ResolvedModel) string {
	if model.RawBaseURL != "" {
		return model.RawBaseURL
	}
	return model.BaseURL
}
