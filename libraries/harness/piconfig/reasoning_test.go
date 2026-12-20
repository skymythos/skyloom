package piconfig

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type reasoningModelJSON struct {
	Reasoning            *bool              `json:"reasoning"`
	ThinkingLevelMap     map[string]*string `json:"thinkingLevelMap"`
	NativeThinkingLevels []string           `json:"fusionNativeThinkingLevels"`
	Compat               map[string]any     `json:"compat"`
}

type reasoningSettingsJSON struct {
	DefaultThinkingLevel string `json:"defaultThinkingLevel"`
}

func TestBuildReasoningDependsOnProtocolInsteadOfModelRegistration(t *testing.T) {
	for _, protocol := range []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions} {
		t.Run(protocol, func(t *testing.T) {
			var before reasoningModelJSON
			for _, id := range []string{"new-model", "claude-sonnet-5-5", "claude-haiku-5-5", "gpt-6.1-sol", "glm-5.3", "deepseek-v4.1-flash-1017", "kimi-k3"} {
				files := buildReasoningFiles(t, id, protocol, nil)
				model := parseReasoningModel(t, files[0].Content)
				if before.Reasoning != nil && (!reflect.DeepEqual(model.ThinkingLevelMap, before.ThinkingLevelMap) || !reflect.DeepEqual(model.NativeThinkingLevels, before.NativeThinkingLevels)) {
					t.Fatalf("model name changed protocol effort options: %s", id)
				}
				if model.Reasoning == nil || !*model.Reasoning {
					t.Fatalf("protocol effort disabled for %s", id)
				}
				if got := parseReasoningSettings(t, files[1].Content).DefaultThinkingLevel; got != "default" {
					t.Fatalf("model default was imposed: %q", got)
				}
				if protocol == ProtocolOpenAIResponses && model.Compat["supportsStrictMode"] != true {
					t.Fatalf("%s missing supportsStrictMode=true: %+v", id, model.Compat)
				}
				before = model
			}
		})
	}
}

func TestBuildPreservesEveryProtocolEffortWithoutAliases(t *testing.T) {
	for _, test := range []struct{ protocol, levels string }{
		{ProtocolAnthropicMessages, "default off low medium high xhigh max"},
		{ProtocolOpenAIResponses, "default off minimal low medium high xhigh max"},
		{ProtocolOpenAIChatCompletions, "default off minimal low medium high xhigh max"},
	} {
		t.Run(test.protocol, func(t *testing.T) {
			model := parseReasoningModel(t, buildReasoningFiles(t, "unregistered", test.protocol, nil)[0].Content)
			if !reflect.DeepEqual(model.NativeThinkingLevels, strings.Fields(test.levels)) {
				t.Fatal("protocol options changed", model.NativeThinkingLevels)
			}
			for _, level := range model.NativeThinkingLevels {
				want := level
				if level == "off" {
					want = "none"
				}
				if value := model.ThinkingLevelMap[level]; value == nil || *value != want {
					t.Fatalf("effort %s remapped: %v", level, value)
				}
			}
		})
	}
}

func TestBuildExplicitReasoningFalseDisablesEveryProtocol(t *testing.T) {
	for _, protocol := range []string{ProtocolAnthropicMessages, ProtocolOpenAIResponses, ProtocolOpenAIChatCompletions} {
		files := buildReasoningFiles(t, "claude-sonnet-5-5", protocol, new(false))
		model := parseReasoningModel(t, files[0].Content)
		if model.Reasoning == nil || *model.Reasoning || model.ThinkingLevelMap != nil || model.NativeThinkingLevels != nil || model.Compat != nil {
			t.Fatal("explicit false retained effort configuration", model)
		}
		if parseReasoningSettings(t, files[1].Content).DefaultThinkingLevel != "" {
			t.Fatal("disabled reasoning retained a default")
		}
	}
}

func buildReasoningFiles(t *testing.T, id, protocol string, reasoning *bool) []File {
	t.Helper()
	route := Route{ProviderID: ProviderID, ModelID: id}
	files, err := Build(Request{Models: []Model{{Route: route, BaseURL: "https://gateway.example/v1", Protocol: protocol, APIKeyEnvironment: "FUSION_PI_KEY", Reasoning: reasoning}}, Primary: route})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func parseReasoningModel(t *testing.T, content []byte) reasoningModelJSON {
	t.Helper()
	var document struct {
		Providers map[string]struct {
			Models []reasoningModelJSON `json:"models"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(content, &document); err != nil {
		t.Fatal(err)
	}
	return document.Providers[ProviderID].Models[0]
}

func parseReasoningSettings(t *testing.T, content []byte) reasoningSettingsJSON {
	t.Helper()
	var settings reasoningSettingsJSON
	if err := json.Unmarshal(content, &settings); err != nil {
		t.Fatal(err)
	}
	return settings
}
