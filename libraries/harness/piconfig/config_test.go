package piconfig

import (
	"encoding/json"
	"testing"
)

func TestBuildMapsEverySupportedFusionProtocolWithoutInventingCapabilities(t *testing.T) {
	reasoning := true
	files, err := Build(Request{
		Models: []Model{
			{Route: Route{ProviderID: "messages", ModelID: "claude"}, BaseURL: "https://gateway.example/anthropic", Protocol: ProtocolAnthropicMessages, APIKeyEnvironment: "FUSION_PI_KEY"},
			{Route: Route{ProviderID: "responses", ModelID: "gpt"}, BaseURL: "https://gateway.example/v1", Protocol: ProtocolOpenAIResponses, APIKeyEnvironment: "FUSION_PI_KEY", ContextWindowTokens: 200000, MaxOutputTokens: 12000, Inputs: []string{"text", "image"}, Reasoning: &reasoning},
			{Route: Route{ProviderID: "chat", ModelID: "compatible"}, BaseURL: "https://gateway.example/chat", Protocol: ProtocolOpenAIChatCompletions, APIKeyEnvironment: "FUSION_PI_KEY"},
		},
		Primary: Route{ProviderID: "responses", ModelID: "gpt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Providers map[string]struct {
			API        string           `json:"api"`
			APIKey     string           `json:"apiKey"`
			AuthHeader bool             `json:"authHeader"`
			Models     []map[string]any `json:"models"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(files[0].Content, &document); err != nil {
		t.Fatal(err)
	}
	if document.Providers["messages"].API != ProtocolAnthropicMessages || document.Providers["responses"].API != ProtocolOpenAIResponses || document.Providers["chat"].API != "openai-completions" {
		t.Fatalf("protocol mapping = %#v", document.Providers)
	}
	if document.Providers["responses"].APIKey != "$FUSION_PI_KEY" || !document.Providers["responses"].AuthHeader {
		t.Fatalf("provider auth = %#v", document.Providers["responses"])
	}
	for _, model := range []map[string]any{document.Providers["messages"].Models[0], document.Providers["chat"].Models[0]} {
		if _, exists := model["contextWindow"]; exists {
			t.Fatalf("capability was fabricated: %#v", model)
		}
		if _, exists := model["maxTokens"]; exists {
			t.Fatalf("capability was fabricated: %#v", model)
		}
		if _, exists := model["input"]; exists {
			t.Fatalf("capability was fabricated: %#v", model)
		}
		if model["reasoning"] != true {
			t.Fatalf("protocol effort options are missing: %#v", model)
		}
	}
}

func TestBuildRejectsUnknownProtocol(t *testing.T) {
	model := Model{Route: Route{ProviderID: ProviderID, ModelID: "primary"}, BaseURL: "https://gateway.example/v1", Protocol: "private-unknown", APIKeyEnvironment: "FUSION_PI_KEY"}
	if _, err := Build(Request{Models: []Model{model}, Primary: model.Route}); err == nil {
		t.Fatal("Build accepted an unknown Pi API protocol")
	}
}

func TestDefaultSettingsSelectModelWithoutExtensions(t *testing.T) {
	route := Route{ProviderID: "gateway", ModelID: "chosen"}
	files, err := Build(Request{Primary: route, Models: []Model{{Route: route, Protocol: ProtocolOpenAIResponses, BaseURL: "https://gateway.example/v1", APIKeyEnvironment: "FUSION_PI_KEY"}}})
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		DefaultProvider string
		DefaultModel    string
		Extensions      []string
	}
	for _, file := range files {
		if file.Path == "settings.json" {
			if err := json.Unmarshal(file.Content, &settings); err != nil {
				t.Fatal(err)
			}
		}
	}
	if settings.DefaultProvider != "gateway" || settings.DefaultModel != "chosen" || len(settings.Extensions) != 0 {
		t.Fatalf("Pi terminal defaults not configured: %#v", settings)
	}
}
