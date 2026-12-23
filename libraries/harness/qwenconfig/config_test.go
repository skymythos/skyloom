package qwenconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
)

func testModel() piconfig.Model {
	return piconfig.Model{
		Route:               piconfig.Route{ModelID: "qwen3-coder-plus"},
		BaseURL:             "http://127.0.0.1:1234/v1",
		Protocol:            piconfig.ProtocolOpenAIChatCompletions,
		APIKeyEnvironment:   "FUSION_LLM_GATEWAY_API_KEY",
		ContextWindowTokens: 131072,
		MaxOutputTokens:     8192,
	}
}

func TestBuildGeneratesManagedSettingsAcrossProtocols(t *testing.T) {
	cases := map[string]string{
		piconfig.ProtocolOpenAIChatCompletions: "openai",
		piconfig.ProtocolOpenAIResponses:       "openai-responses",
		piconfig.ProtocolAnthropicMessages:     "anthropic",
	}
	for protocol, wantAuth := range cases {
		t.Run(protocol, func(t *testing.T) {
			model := testModel()
			model.Protocol = protocol
			if protocol == piconfig.ProtocolAnthropicMessages {
				model.BaseURL = "http://127.0.0.1:1234"
			}
			data, err := Build(model)
			if err != nil {
				t.Fatal(err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(data, &decoded); err != nil {
				t.Fatal(err)
			}
			security := decoded["security"].(map[string]any)["auth"].(map[string]any)
			if security["selectedType"] != wantAuth {
				t.Fatalf("selectedType = %v, want %s", security["selectedType"], wantAuth)
			}
			memory := decoded["memory"].(map[string]any)
			if memory["enableManagedAutoMemory"] != false || memory["enableAutoSkill"] != false {
				t.Fatalf("managed background memory not disabled: %v", memory)
			}
			tools := decoded["tools"].(map[string]any)
			if tools["approvalMode"] != "default" {
				t.Fatalf("approvalMode = %v", tools["approvalMode"])
			}
			providers := decoded["modelProviders"].(map[string]any)[wantAuth].([]any)
			entry := providers[0].(map[string]any)
			if entry["id"] != model.ModelID || entry["baseUrl"] != model.BaseURL || entry["envKey"] != model.APIKeyEnvironment {
				t.Fatalf("unexpected provider entry: %v", entry)
			}
		})
	}
}

func TestBuildAllowsOptionalTokenCapacitiesAndRejectsInvalid(t *testing.T) {
	model := testModel()
	model.ContextWindowTokens, model.MaxOutputTokens = 0, 0
	data, err := Build(model)
	if err != nil || strings.Contains(string(data), "generationConfig") {
		t.Fatalf("zero capacities failed or emitted empty block: %s, %v", data, err)
	}
	for name, mutate := range map[string]func(*piconfig.Model){
		"protocol":  func(m *piconfig.Model) { m.Protocol = "unknown" },
		"user url":  func(m *piconfig.Model) { m.BaseURL = "https://user:pass@example.com/v1" },
		"query url": func(m *piconfig.Model) { m.BaseURL += "?key=secret" },
		"env key":   func(m *piconfig.Model) { m.APIKeyEnvironment = "BAD;ENV" },
		"empty id":  func(m *piconfig.Model) { m.ModelID = "" },
		"newline":   func(m *piconfig.Model) { m.ModelID = "bad\nmodel" },
		"overflow":  func(m *piconfig.Model) { m.MaxOutputTokens = ^uint64(0) },
		"input":     func(m *piconfig.Model) { m.Inputs = []string{"audio"} },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := testModel()
			mutate(&candidate)
			if _, err := Build(candidate); err == nil {
				t.Fatal("accepted invalid configuration")
			}
		})
	}
}

func TestWritePreservesMCPServersRestrictsCoordinatorAndRejectsSymlink(t *testing.T) {
	home := t.TempDir()
	existing := []byte(`{"mcpServers":{"jira":{"httpUrl":"https://jira.example/mcp"}},"model":{"name":"old"}}`)
	if err := os.WriteFile(filepath.Join(home, SettingsFile), existing, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(home, testModel()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, SettingsFile))
	if err != nil || !strings.Contains(string(data), `"mcpServers"`) || !strings.Contains(string(data), "https://jira.example/mcp") {
		t.Fatalf("did not preserve mcpServers: %s, %v", data, err)
	}
	if err := WriteCoordinatorTools(home); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(filepath.Join(home, SettingsFile))
	if err != nil || !strings.Contains(string(updated), `"read_file"`) || !strings.Contains(string(updated), `"jira"`) {
		t.Fatalf("coordinator tools missing or clobbered MCP: %s, %v", updated, err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	if err := Write(link, testModel()); err == nil {
		t.Fatal("accepted symlink home")
	}
	if err := Write("relative", testModel()); err == nil {
		t.Fatal("accepted relative home")
	}
}

func TestModelValueAndIDRoundTripAllProtocols(t *testing.T) {
	for protocol, suffix := range map[string]string{
		piconfig.ProtocolOpenAIChatCompletions: "(openai)",
		piconfig.ProtocolOpenAIResponses:       "(openai-responses)",
		piconfig.ProtocolAnthropicMessages:     "(anthropic)",
	} {
		encoded := ModelValue("qwen3-coder-plus", protocol)
		if encoded != "qwen3-coder-plus"+suffix {
			t.Fatalf("encoded = %q", encoded)
		}
		if decoded, ok := ModelID(encoded); !ok || decoded != "qwen3-coder-plus" {
			t.Fatalf("decoded = %q, %v", decoded, ok)
		}
	}
	if sub := SubscriptionModelValue("qwen-plus"); sub != "qwen-plus(qwen-subscription)" {
		t.Fatalf("sub = %q", sub)
	}
	if decoded, ok := ModelID(SubscriptionModelValue("qwen-plus")); !ok || decoded != "qwen-plus" {
		t.Fatalf("sub decoded = %q, %v", decoded, ok)
	}
	for _, invalid := range []string{"qwen-plus", "qwen-route:bad(openai)", "(openai)", "qwen(unknown)"} {
		if _, ok := ModelID(invalid); ok {
			t.Fatalf("accepted invalid value %q", invalid)
		}
	}
}
