package agentruntime_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func TestConfigureClaudeIncludesMaxOutputTokensAndCachingPolicy(t *testing.T) {
	t.Parallel()

	readEnv := func(maxOutput uint64) map[string]string {
		t.Helper()
		cfg, err := agentruntime.Configure("claude", agentruntime.ModelConfiguration{
			ModelID:         "claude-haiku-5-5",
			BaseURL:         "https://gateway.invalid",
			Protocol:        agentruntime.ProtocolAnthropicMessages,
			APIKeyEnv:       "FUSION_LLM_GATEWAY_API_KEY",
			MaxOutputTokens: maxOutput,
		})
		if err != nil {
			t.Fatalf("Configure: %v", err)
		}
		var parsed struct {
			Environment map[string]string `json:"env"`
		}
		if err := json.Unmarshal(cfg.Files[0].Content, &parsed); err != nil {
			t.Fatalf("Unmarshal settings.json: %v", err)
		}
		return parsed.Environment
	}

	capped := readEnv(16384)
	if capped["CLAUDE_CODE_MAX_OUTPUT_TOKENS"] != "16384" || capped["DISABLE_PROMPT_CACHING"] != "1" {
		t.Fatalf("expected max output tokens and disable prompt caching, got %#v", capped)
	}
	uncapped := readEnv(0)
	if _, exists := uncapped["CLAUDE_CODE_MAX_OUTPUT_TOKENS"]; exists || uncapped["DISABLE_PROMPT_CACHING"] != "1" {
		t.Fatalf("unexpected CLAUDE_CODE_MAX_OUTPUT_TOKENS when 0: %#v", uncapped)
	}
}

func TestConfigureForwardsInputModalitiesToPiAndDeepSeek(t *testing.T) {
	t.Parallel()

	piCfg, err := agentruntime.Configure("pi", agentruntime.ModelConfiguration{
		ModelID:             "kimi-k2.5",
		BaseURL:             "https://gateway.invalid/v1",
		Protocol:            agentruntime.ProtocolOpenAIResponses,
		APIKeyEnv:           "FUSION_MODEL_API_KEY",
		ContextWindowTokens: 128000,
		MaxOutputTokens:     8192,
		InputModalities:     []string{"text", "image"},
	})
	if err != nil {
		t.Fatalf("Configure pi: %v", err)
	}
	var modelsJSON string
	for _, f := range piCfg.Files {
		if f.Path == "models.json" {
			modelsJSON = string(f.Content)
		}
	}
	if !strings.Contains(modelsJSON, `"image"`) {
		t.Fatalf("expected pi models.json to contain image modality, got %s", modelsJSON)
	}

	dshCfg, err := agentruntime.Configure("deepseek", agentruntime.ModelConfiguration{
		ModelID:             "deepseek-vl",
		BaseURL:             "https://gateway.invalid/v1",
		Protocol:            agentruntime.ProtocolOpenAIChatCompletions,
		APIKeyEnv:           "FUSION_MODEL_API_KEY",
		ContextWindowTokens: 128000,
		MaxOutputTokens:     4096,
		InputModalities:     []string{"text", "image"},
	})
	if err != nil {
		t.Fatalf("Configure deepseek: %v", err)
	}
	if len(dshCfg.Files) == 0 || !strings.Contains(string(dshCfg.Files[0].Content), `"image"`) {
		t.Fatalf("expected deepseek config to contain image modality, got %+v", dshCfg.Files)
	}

	if _, err := agentruntime.Configure("pi", agentruntime.ModelConfiguration{
		ModelID:         "bad",
		BaseURL:         "https://gateway.invalid/v1",
		Protocol:        agentruntime.ProtocolOpenAIResponses,
		APIKeyEnv:       "FUSION_MODEL_API_KEY",
		InputModalities: []string{"audio"},
	}); err == nil {
		t.Fatal("expected invalid input modality to fail Configure")
	}
}
