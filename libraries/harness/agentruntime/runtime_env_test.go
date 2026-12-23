package agentruntime_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func TestRuntimeEnvContractsForFiveCLIs(t *testing.T) {
	t.Parallel()

	claudeAnthropic := agentruntime.RuntimeEnvEntries("claude", agentruntime.RuntimeEnvOptions{
		ModelID: "claude-sonnet-5-5", BaseURL: "https://api.anthropic.com", APIKey: "sk-ant", ProviderID: "anthropic", MaxOutputTokens: 8192,
	})
	if !slices.Contains(claudeAnthropic, "ANTHROPIC_API_KEY=sk-ant") || !slices.Contains(claudeAnthropic, "ANTHROPIC_AUTH_TOKEN=") {
		t.Fatalf("anthropic direct env mismatch: %v", claudeAnthropic)
	}
	if slices.Contains(claudeAnthropic, "DISABLE_PROMPT_CACHING=1") {
		t.Fatalf("anthropic direct must not force DISABLE_PROMPT_CACHING: %v", claudeAnthropic)
	}

	managedEnvs := map[string]string{}
	agentruntime.ApplyRuntimeEnv("claude", agentruntime.RuntimeEnvOptions{
		ModelID: "claude-haiku-5-5", BaseURL: "http://proxy", APIKey: "lease", Sandbox: true,
		IncludeNoBrowser: true, AlwaysDisablePromptCaching: true, OnlySetAuthWhenAPIKeyPresent: true,
	}, managedEnvs)
	if managedEnvs["IS_SANDBOX"] != "1" || managedEnvs["ANTHROPIC_AUTH_TOKEN"] != "lease" || managedEnvs["ANTHROPIC_API_KEY"] != "" || managedEnvs["DISABLE_PROMPT_CACHING"] != "1" {
		t.Fatalf("managed claude env mismatch: %#v", managedEnvs)
	}

	piEntries := agentruntime.RuntimeEnvEntries("pi", agentruntime.RuntimeEnvOptions{
		ModelID: "kimi-k2.5", APIKey: "gw-key", APIKeyEnv: "FUSION_LLM_GATEWAY_API_KEY", IncludePiExecutable: true,
	})
	for _, want := range []string{"FUSION_LLM_GATEWAY_API_KEY=gw-key", "FUSION_PI_CONFIG_SOURCE=platform", "FUSION_PI_EXECUTABLE=pi", "FUSION_PI_MODEL=kimi-k2.5"} {
		if !slices.Contains(piEntries, want) {
			t.Fatalf("missing %q in pi env %v", want, piEntries)
		}
	}

	for _, id := range []string{"deepseek", "qwen"} {
		entries := agentruntime.RuntimeEnvEntries(id, agentruntime.RuntimeEnvOptions{APIKey: "gw-key", APIKeyEnv: "FUSION_LLM_GATEWAY_API_KEY"})
		if !slices.Equal(entries, []string{"FUSION_LLM_GATEWAY_API_KEY=gw-key"}) {
			t.Fatalf("unexpected %s env: %v", id, entries)
		}
	}
}

func TestConfigureManagedAppliesBypassAcrossAllFiveRuntimes(t *testing.T) {
	t.Parallel()

	claudeCfg, err := agentruntime.ConfigureManaged("claude", agentruntime.ModelConfiguration{
		ModelID: "claude-sonnet-5-5", BaseURL: "http://proxy", Protocol: agentruntime.ProtocolAnthropicMessages, APIKeyEnv: "K",
	})
	if err != nil {
		t.Fatal(err)
	}
	var claudeDoc map[string]any
	if err := json.Unmarshal(claudeCfg.Files[0].Content, &claudeDoc); err != nil {
		t.Fatal(err)
	}
	if perms, _ := claudeDoc["permissions"].(map[string]any); perms["defaultMode"] != "bypassPermissions" {
		t.Fatalf("claude bypass missing: %#v", claudeDoc)
	}

	codexCfg, err := agentruntime.ConfigureManaged("codex", agentruntime.ModelConfiguration{
		ModelID: "gpt-6.2-sol", BaseURL: "http://proxy", Protocol: agentruntime.ProtocolOpenAIResponses, APIKeyEnv: "K",
	})
	if err != nil {
		t.Fatal(err)
	}
	codexText := string(codexCfg.Files[0].Content)
	if !strings.Contains(codexText, `approval_policy = "never"`) || !strings.Contains(codexText, `sandbox_mode = "danger-full-access"`) {
		t.Fatalf("codex bypass missing:\n%s", codexText)
	}
}

func TestApprovalModeValue(t *testing.T) {
	t.Parallel()
	cases := []struct {
		runtimeID, actionMode, want string
		apply                       bool
	}{
		{"deepseek", "automatic", "", false},
		{"codex", "automatic", "agent-full-access", true},
		{"codex", "manual", "read-only", true},
		{"claude", "automatic", "bypassPermissions", true},
		{"claude", "manual", "default", true},
		{"qwen", "automatic", "default", true},
		{"pi", "manual", "default", true},
	}
	for _, tc := range cases {
		got, apply := agentruntime.ApprovalModeValue(tc.runtimeID, tc.actionMode)
		if got != tc.want || apply != tc.apply {
			t.Fatalf("ApprovalModeValue(%q, %q) = (%q, %v), want (%q, %v)", tc.runtimeID, tc.actionMode, got, apply, tc.want, tc.apply)
		}
	}
}
