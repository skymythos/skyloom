package model

import (
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// ModelProtocol identifies the provider wire contract selected by the platform.
// The runtime never resolves a gateway or credential itself; callers must pass
// an already-authorized, frozen selection for the current Agent Turn.
type ModelProtocol string

const (
	ModelProtocolOpenAIResponses       ModelProtocol = "openai-responses"
	ModelProtocolAnthropicMessages     ModelProtocol = "anthropic-messages"
	ModelProtocolOpenAIChatCompletions ModelProtocol = "openai-chat-completions"
)

func (protocol ModelProtocol) Valid() bool {
	switch protocol {
	case ModelProtocolOpenAIResponses, ModelProtocolAnthropicMessages, ModelProtocolOpenAIChatCompletions:
		return true
	default:
		return false
	}
}

type FrozenModel struct {
	Protocol ModelProtocol
	BaseURL  string
	APIKey   string
	Model    string
	modelv1.Capabilities
	Pricing llmcost.Snapshot
}

// Equal 比较两个冻结模型是否等价，显式比较 InputModalities 切片。
func (m FrozenModel) Equal(other FrozenModel) bool {
	return m.Protocol == other.Protocol &&
		m.BaseURL == other.BaseURL &&
		m.APIKey == other.APIKey &&
		m.Model == other.Model &&
		m.Capabilities.Equal(other.Capabilities) &&
		m.Pricing == other.Pricing
}
