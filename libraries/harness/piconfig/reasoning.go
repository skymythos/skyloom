package piconfig

type reasoningProfile struct {
	levels        []string
	compatibility *piCompatibility
}

type piCompatibility struct {
	ThinkingFormat                              string `json:"thinkingFormat,omitempty"`
	SupportsReasoningEffort                     *bool  `json:"supportsReasoningEffort,omitempty"`
	SupportsStore                               *bool  `json:"supportsStore,omitempty"`
	SupportsDeveloperRole                       *bool  `json:"supportsDeveloperRole,omitempty"`
	MaxTokensField                              string `json:"maxTokensField,omitempty"`
	RequiresReasoningContentOnAssistantMessages *bool  `json:"requiresReasoningContentOnAssistantMessages,omitempty"`
	ForceAdaptiveThinking                       *bool  `json:"forceAdaptiveThinking,omitempty"`
	SupportsStrictMode                          *bool  `json:"supportsStrictMode,omitempty"`
}

// DefaultThinkingLevel 使用协议的 default 选项，让服务端决定强度；显式禁用时不配置。
func DefaultThinkingLevel(model Model) string {
	if reasoningFor(model) != nil {
		return "default"
	}
	return ""
}

// 协议定义可传输的值域，不保证每个服务端模型都接受所有值；拒绝必须由调用链报告。
// 不按型号推断默认值，也不把 medium/xhigh 等显式选择映射成其他强度。
func reasoningFor(model Model) *reasoningProfile {
	if model.Reasoning != nil && !*model.Reasoning {
		return nil
	}
	switch model.Protocol {
	case ProtocolAnthropicMessages:
		return &reasoningProfile{levels: []string{"default", "off", "low", "medium", "high", "xhigh", "max"}, compatibility: &piCompatibility{ForceAdaptiveThinking: new(true)}}
	case ProtocolOpenAIResponses:
		return &reasoningProfile{levels: []string{"default", "off", "minimal", "low", "medium", "high", "xhigh", "max"}, compatibility: &piCompatibility{SupportsStrictMode: new(true)}}
	case ProtocolOpenAIChatCompletions:
		return &reasoningProfile{levels: []string{"default", "off", "minimal", "low", "medium", "high", "xhigh", "max"}, compatibility: chatCompatibility(model)}
	default:
		return nil
	}
}

// 输出限制与严格工具沿用现有端点合同，不参与 effort 选项或档位映射。
func chatCompatibility(model Model) *piCompatibility {
	compat := &piCompatibility{
		ThinkingFormat: "openai", SupportsReasoningEffort: new(true), SupportsStore: new(false),
		SupportsDeveloperRole: new(false), MaxTokensField: "max_tokens",
		RequiresReasoningContentOnAssistantMessages: new(true),
	}
	if model.ModelID == "kimi-k3" {
		compat.MaxTokensField = "max_completion_tokens"
		compat.SupportsStrictMode = new(true)
	}
	return compat
}

func thinkingLevelMap(profile reasoningProfile) map[string]*string {
	levels := make(map[string]*string, 8)
	for _, level := range []string{"default", "off", "minimal", "low", "medium", "high", "xhigh", "max"} {
		levels[level] = nil
	}
	for _, level := range profile.levels {
		mapped := level
		if level == "off" {
			mapped = "none"
		}
		levels[level] = &mapped
	}
	return levels
}
