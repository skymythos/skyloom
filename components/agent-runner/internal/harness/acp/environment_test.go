package acpharness

import (
	"slices"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
)

func TestTaskClaudeModelOptionPreservesFrozenIDOnlyForManagedRoute(t *testing.T) {
	model := harness.Model{ModelID: "claude-sonnet-5-5", MaxOutputTokens: 16384}
	for _, local := range []bool{false, true} {
		model.LocalCLI = local
		environment := TaskEnvironment("claude", model, nil, nil)
		if !slices.Contains(environment, "ANTHROPIC_MODEL="+model.ModelID) {
			t.Fatal("frozen model was lost", environment)
		}
		if custom := slices.Contains(environment, "ANTHROPIC_CUSTOM_MODEL_OPTION="+model.ModelID); custom == local {
			t.Fatal("managed model option crossed the local CLI boundary", environment)
		}
		if capped := slices.Contains(environment, "CLAUDE_CODE_MAX_OUTPUT_TOKENS=16384") && slices.Contains(environment, "DISABLE_PROMPT_CACHING=1"); capped == local {
			t.Fatal("managed claude limits crossed local CLI boundary", environment)
		}
	}
	botEnv := BotEnvironment(t.TempDir(), "claude", model, nil, CodexModelCatalog{}, "")
	if !slices.Contains(botEnv, "CLAUDE_CODE_MAX_OUTPUT_TOKENS=16384") || !slices.Contains(botEnv, "DISABLE_PROMPT_CACHING=1") {
		t.Fatalf("BotEnvironment(claude) missing limits: %v", botEnv)
	}
}

func TestQwenEnvironmentIncludesKeyAndIsolatedHome(t *testing.T) {
	model := harness.Model{
		ModelID:  "qwen3-coder-plus",
		Protocol: "openai-chat-completions",
		BaseURL:  "https://gateway.example/v1",
		APIKey:   "qwen-secret",
	}
	taskEnv := TaskEnvironment("qwen", model, nil, nil)
	if !slices.Contains(taskEnv, "FUSION_LLM_GATEWAY_API_KEY=qwen-secret") {
		t.Fatalf("TaskEnvironment(qwen) missing key: %v", taskEnv)
	}
	home := t.TempDir()
	botEnv := BotEnvironment(home, "qwen", model, nil, CodexModelCatalog{}, "")
	if !slices.Contains(botEnv, "QWEN_HOME="+home+"/.qwen") || !slices.Contains(botEnv, "FUSION_LLM_GATEWAY_API_KEY=qwen-secret") {
		t.Fatalf("BotEnvironment(qwen) = %v", botEnv)
	}
	prepared, err := PrepareGatewayEnvironment("qwen", "", []string{"HOME=" + home, "QWEN_HOME=/ambient"}, model)
	if err != nil || slices.Contains(prepared, "QWEN_HOME=/ambient") || !slices.Contains(prepared, "QWEN_HOME="+home+"/.qwen") {
		t.Fatalf("PrepareGatewayEnvironment(qwen) = %v, %v", prepared, err)
	}
}
