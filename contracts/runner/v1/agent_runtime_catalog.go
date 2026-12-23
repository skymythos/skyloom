package runnerv1

// ModelProtocol identifies the wire API exposed by an LLM endpoint. It is
// intentionally independent from a vendor name: compatible gateways may
// implement the same protocol.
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
