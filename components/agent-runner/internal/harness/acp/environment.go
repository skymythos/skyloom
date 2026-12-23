package acpharness

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func TaskEnvironment(runtimeID string, resolved harness.Model, nativeCommands map[string]string, environment []string) []string {
	values := append([]string(nil), environment...)
	values = append(values, "NO_BROWSER=1")
	piNative := strings.TrimSpace(nativeCommands["pi"])
	if piNative == "" {
		piNative = "pi"
	}
	if resolved.LocalCLI {
		return append(values, localEnvironment(runtimeID, resolved, nativeCommands, piNative)...)
	}
	if runtimeID == "codex" {
		codexConfig, _ := json.Marshal(map[string]any{"model": resolved.ModelID, "web_search": "disabled", "developer_instructions": systemskills.CodeNavigationInstructions})
		values = append(values, "CODEX_CONFIG="+string(codexConfig))
	}
	return append(values, agentruntime.RuntimeEnvEntries(runtimeID, agentruntime.RuntimeEnvOptions{
		ModelID:                 resolved.ModelID,
		BaseURL:                 resolved.BaseURL,
		APIKey:                  resolved.APIKey,
		APIKeyEnv:               runnerv1.RunnerModelAPIKeyEnv,
		ProviderID:              resolved.ProviderID,
		MaxOutputTokens:         resolved.MaxOutputTokens,
		PiExecutable:            piNative,
		IncludeInitialAgentMode: true,
		IncludePiExecutable:     true,
	})...)
}

// BotEnvironment 返回 Bot 原生会话的模型环境，输入只在当前调用内使用。
func BotEnvironment(home, runtimeID string, model harness.Model, nativeCommands map[string]string, catalog CodexModelCatalog, questionInstructions string) []string {
	switch runtimeID {
	case "claude", "pi":
		return agentruntime.RuntimeEnvEntries(runtimeID, agentruntime.RuntimeEnvOptions{
			ModelID:             model.ModelID,
			BaseURL:             model.BaseURL,
			APIKey:              model.APIKey,
			APIKeyEnv:           runnerv1.RunnerModelAPIKeyEnv,
			ProviderID:          model.ProviderID,
			MaxOutputTokens:     model.MaxOutputTokens,
			PiExecutable:        nativeCommands[runtimeID],
			IncludePiExecutable: true,
		})
	case "deepseek":
		env := []string{"DSH_HOME=" + filepath.Join(home, ".dsh"), "DSH_AGENTS_HOME=" + filepath.Join(home, ".agents")}
		return append(env, agentruntime.RuntimeEnvEntries(runtimeID, agentruntime.RuntimeEnvOptions{APIKey: model.APIKey, APIKeyEnv: runnerv1.RunnerModelAPIKeyEnv})...)
	case "qwen":
		env := []string{"QWEN_HOME=" + filepath.Join(home, ".qwen")}
		return append(env, agentruntime.RuntimeEnvEntries(runtimeID, agentruntime.RuntimeEnvOptions{APIKey: model.APIKey, APIKeyEnv: runnerv1.RunnerModelAPIKeyEnv})...)
	}
	// Gateway 的协议声明不包含托管 WebSearch 能力；禁止把 Codex 默认搜索工具
	// 隐式加入模型请求。平台显式提供的 MCP 工具仍由会话能力合同传入。
	config, _ := json.Marshal(catalog.Settings(home, model, questionInstructions))
	return []string{"CODEX_CONFIG=" + string(config)}
}

func localEnvironment(runtimeID string, resolved harness.Model, nativeCommands map[string]string, piNative string) []string {
	var values []string
	switch runtimeID {
	case "codex":
		values = append(values, "CODEX_PATH="+nativeCommands["codex"], "INITIAL_AGENT_MODE=agent-full-access")
		if resolved.ModelID != "" {
			raw, _ := json.Marshal(map[string]string{"model": resolved.ModelID})
			values = append(values, "CODEX_CONFIG="+string(raw))
		}
	case "claude":
		values = append(values, "CLAUDE_CODE_EXECUTABLE="+nativeCommands["claude"])
		if resolved.ModelID != "" {
			values = append(values, "ANTHROPIC_MODEL="+resolved.ModelID)
		}
	case "pi":
		values = append(values, "FUSION_PI_CONFIG_SOURCE=local_cli", "FUSION_PI_EXECUTABLE="+piNative, "FUSION_PI_MODEL="+resolved.ModelID)
	}
	return values
}
