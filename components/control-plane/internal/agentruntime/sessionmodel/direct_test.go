package sessionmodel

import (
	"context"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestDirectPreservesFrozenModelAndPreparesNativeEndpoint(t *testing.T) {
	for _, tc := range []struct{ protocol, base, want string }{
		{"openai-responses", "https://gateway.example/custom", "https://gateway.example/custom/v1"},
		{"openai-responses", "https://gateway.example/custom/v1/", "https://gateway.example/custom/v1"},
		{"openai-chat-completions", "https://gateway.example/compatible-mode", "https://gateway.example/compatible-mode/v1"},
		{"openai-chat-completions", "https://gateway.example/compatible-mode/v1/", "https://gateway.example/compatible-mode/v1"},
		{"anthropic-messages", "https://gateway.example/custom/v1", "https://gateway.example/custom"},
		{"anthropic-messages", "https://gateway.example/custom", "https://gateway.example/custom"},
		{"openai-chat-completions", "https://api.deepseek.com/v1", "https://api.deepseek.com/v1"},
		{"openai-chat-completions", "https://dashscope-intl.aliyuncs.com/compatible-mode/v1/", "https://dashscope-intl.aliyuncs.com/compatible-mode/v1"},
	} {
		t.Run(tc.protocol+tc.base, func(t *testing.T) {
			input := native.Model{Protocol: tc.protocol, ProviderID: "provider", ModelID: "frozen-model", BaseURL: tc.base, APIKey: "user-credential", Identity: "frozen-revision"}
			got, closeModel, err := (Direct{}).Open(t.Context(), "workspace", "conversation", "turn", input)
			if err != nil || closeModel == nil {
				t.Fatalf("prepare: %v", err)
			}
			defer closeModel()
			input.BaseURL = tc.want
			if !got.Equal(input) {
				t.Fatal("model, credential, identity or direct endpoint changed unexpectedly")
			}
		})
	}
}

func TestDirectRejectsInvalidConfigurationAndCancelledExecution(t *testing.T) {
	base := native.Model{Protocol: "openai-responses", BaseURL: "https://gateway.example", ModelID: "model", APIKey: "secret"}
	for _, mutate := range []func(*native.Model){
		func(m *native.Model) { m.Protocol = "unknown" },
		func(m *native.Model) { m.BaseURL = "https://user:secret@gateway.example" },
		func(m *native.Model) { m.BaseURL = "https://gateway.example?key=secret" },
		func(m *native.Model) { m.BaseURL = "file:///tmp/gateway" },
		func(m *native.Model) { m.APIKey = "" },
		func(m *native.Model) { m.APIKey = "secret\r\nheader" },
	} {
		input := base
		mutate(&input)
		if _, _, err := (Direct{}).Open(t.Context(), "w", "c", "t", input); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := (Direct{}).Open(ctx, "w", "c", "t", base); err != context.Canceled {
		t.Fatalf("cancelled execution: %v", err)
	}
}

func TestDirectAcceptsOpenAIAndQwenSandboxSubscriptions(t *testing.T) {
	for _, tc := range []native.Model{
		{ProviderID: "qwen", Protocol: "openai-chat-completions", ModelID: "qwen-plus", SubscriptionRevision: "rev-qwen"},
		{ProviderID: "openai", Protocol: "openai-responses", ModelID: "gpt-6.1-sol", SubscriptionRevision: "rev-openai"},
	} {
		got, closeFn, err := (Direct{}).Open(t.Context(), "w", "c", "t", tc)
		if err != nil || closeFn == nil || !got.Equal(tc) {
			t.Fatalf("Direct.Open(%+v) = (%+v, %v)", tc, got, err)
		}
		closeFn()
	}
}
