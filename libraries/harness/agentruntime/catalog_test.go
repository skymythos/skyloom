package agentruntime

import (
	"reflect"
	"testing"
)

func TestAgentRuntimeCatalogDefaultsToBundledPermissiveHarnesses(t *testing.T) {
	catalog := Catalog()
	var ids []string
	for _, descriptor := range catalog {
		if descriptor.AdapterVersion == "" || descriptor.AgentVersion == "" || descriptor.ACPProtocolVersion != 1 || len(descriptor.ModelProtocols) == 0 || len(descriptor.WorkModes) == 0 || descriptor.WorkModes[0].ID != "default" {
			t.Fatalf("incomplete descriptor %#v", descriptor)
		}
		ids = append(ids, descriptor.RuntimeID)
	}
	if !reflect.DeepEqual(ids, []string{"codex", "deepseek", "pi"}) {
		t.Fatalf("bundled catalog = %v", ids)
	}
	if IsEnabled("claude") || IsEnabled("qwen") {
		t.Fatal("optional overlays must be disabled by default")
	}
	if !Supports("codex", ProtocolOpenAIResponses) || Supports("codex", ProtocolAnthropicMessages) {
		t.Fatal("Codex protocol compatibility is incorrect")
	}
	if !Supports("claude", ProtocolAnthropicMessages) || Supports("claude", ProtocolOpenAIResponses) {
		t.Fatal("Claude protocol compatibility is incorrect")
	}
}

func TestOptionalRuntimesEnvEnablesClaudeAndQwenOverlays(t *testing.T) {
	t.Setenv(OptionalRuntimesEnv, "claude, qwen")
	catalog := Catalog()
	if len(catalog) != 5 || !IsEnabled("claude") || !IsEnabled("qwen") {
		t.Fatalf("optional catalog = %#v", catalog)
	}
	got, ok := Default(ProtocolAnthropicMessages)
	if !ok || got.RuntimeID != "claude" {
		t.Fatalf("default anthropic with claude overlay = %#v, %v", got, ok)
	}
}

func TestPiRuntimeProtocolsAndStableDefaults(t *testing.T) {
	for _, protocol := range []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions} {
		if !Supports("pi", protocol) {
			t.Fatalf("Pi missing protocol %s", protocol)
		}
	}
	for protocol, want := range map[string]string{ProtocolAnthropicMessages: "pi", ProtocolOpenAIResponses: "codex", ProtocolOpenAIChatCompletions: "pi"} {
		got, ok := Default(protocol)
		if !ok || got.RuntimeID != want {
			t.Fatalf("default %s = %s, want %s", protocol, got.RuntimeID, want)
		}
	}
	pi, _ := Lookup("pi")
	if len(pi.WorkModes) != 2 || pi.WorkModes[0].ID != "default" || pi.WorkModes[1].ID != "plan" {
		t.Fatal("Pi must advertise the implemented execution and read-only planning modes")
	}
}

func TestDeepSeekRuntimeAdvertisesOnlyImplementedWorkModes(t *testing.T) {
	runtime, ok := Lookup("deepseek")
	if !ok || runtime.DisplayName != "DeepSeek Harness" || runtime.AdapterPackage != "@deepseek-ai/dsh-acp" || runtime.AgentVersion != "0.2.2-rc.5" || len(runtime.WorkModes) != 1 || runtime.WorkModes[0].ID != "default" {
		t.Fatalf("DeepSeek runtime=%#v", runtime)
	}
	for _, protocol := range []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions} {
		if !Supports("deepseek", protocol) {
			t.Fatalf("missing protocol %s", protocol)
		}
	}
}

func TestRuntimeCatalogResolvedLatestVersions(t *testing.T) {
	t.Parallel()
	expected := map[string]struct {
		adapter string
		agent   string
	}{
		"codex":    {adapter: "2.12.1", agent: "0.172.0"},
		"claude":   {adapter: "0.113.0", agent: "0.3.332"},
		"pi":       {adapter: "0.1.0", agent: "1.6.1"},
		"deepseek": {adapter: "0.2.2-rc.5", agent: "0.2.2-rc.5"},
		"qwen":     {adapter: "0.28.6", agent: "0.28.6"},
	}
	for id, want := range expected {
		got, ok := Lookup(id)
		if !ok || got.AdapterVersion != want.adapter || got.AgentVersion != want.agent {
			t.Fatalf("runtime %s = %#v, want adapter=%s agent=%s", id, got, want.adapter, want.agent)
		}
	}
}

func TestQwenRuntimeCatalogAndConfigure(t *testing.T) {
	runtime, ok := Lookup("qwen")
	if !ok || runtime.DisplayName != "Qwen Code" || runtime.AdapterPackage != "@qwen-code/qwen-code" || len(runtime.WorkModes) != 2 || runtime.WorkModes[1].ID != "plan" {
		t.Fatalf("Qwen runtime=%#v", runtime)
	}
	for _, protocol := range []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions} {
		if !Supports("qwen", protocol) {
			t.Fatalf("Qwen missing protocol %s", protocol)
		}
		cfg, err := Configure("qwen", ModelConfiguration{ModelID: "qwen3-coder-plus", BaseURL: "https://gateway.example/v1", Protocol: protocol, APIKeyEnv: "KEY"})
		if err != nil || cfg.Environment["QWEN_HOME"] != "${CONFIG_DIR}" || len(cfg.Files) != 1 {
			t.Fatalf("Configure(qwen, %s) = %#v, %v", protocol, cfg, err)
		}
	}
}
