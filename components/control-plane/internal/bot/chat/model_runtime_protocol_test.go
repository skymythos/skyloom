package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestRuntimeModelProtocolUsesCLIOrderAndMaterializesURL(t *testing.T) {
	messages, responses, chat := runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions
	for _, tc := range []struct {
		name, runtime string
		supported     []runnerv1.ModelProtocol
		want          runnerv1.ModelProtocol
	}{
		{"pi overrides responses default", "pi", []runnerv1.ModelProtocol{chat, responses, messages}, messages},
		{"pi responses fallback", "pi", []runnerv1.ModelProtocol{chat, responses}, responses},
		{"pi chat fallback", "pi", []runnerv1.ModelProtocol{chat}, chat},
		{"codex responses", "codex", []runnerv1.ModelProtocol{messages, responses}, responses},
		{"claude messages", "claude", []runnerv1.ModelProtocol{responses, messages}, messages},
		{"codex incompatible", "codex", []runnerv1.ModelProtocol{messages}, ""},
		{"claude incompatible", "claude", []runnerv1.ModelProtocol{responses}, ""},
		{"missing capabilities", "pi", nil, ""},
		{"explicit empty", "pi", []runnerv1.ModelProtocol{}, ""},
		{"unknown runtime", "missing", []runnerv1.ModelProtocol{responses}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolved := llmgateway.ResolvedModel{Protocol: responses, SupportedProtocols: tc.supported, RawBaseURL: "https://model.invalid", BaseURL: "https://model.invalid/v1", ContextWindowTokens: 100000, MaxOutputTokens: 10000}
			lock, err := workspaceagent.ModelLockForRuntime(resolved, nil, tc.runtime)
			if tc.want == "" {
				if !errors.Is(err, workspaceagent.ErrInvalid) {
					t.Fatalf("incompatible lock=%+v err=%v", lock, err)
				}
				return
			}
			wantURL := "https://model.invalid/v1"
			if tc.want == messages {
				wantURL = "https://model.invalid"
			}
			if err != nil || string(lock.Protocol) != string(tc.want) || lock.BaseURL != wantURL {
				t.Fatalf("lock=%+v err=%v; want %s at %s", lock, err, tc.want, wantURL)
			}
		})
	}
}

func TestRuntimeModelCapacityAndEmptyCapabilities(t *testing.T) {
	resolved := llmgateway.ResolvedModel{Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://model.invalid"}
	if _, err := workspaceagent.ModelLockForRuntime(resolved, nil, "codex"); err != nil {
		t.Fatalf("codex does not require Pi capacity: %v", err)
	}
	if _, err := workspaceagent.ModelLockForRuntime(resolved, nil, "pi"); !errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable) {
		t.Fatalf("Pi missing capacity: %v", err)
	}
	resolved.ContextWindowTokens, resolved.MaxOutputTokens, resolved.SupportedProtocols = 100000, 10000, nil
	if _, err := workspaceagent.ModelLockForRuntime(resolved, nil, "pi"); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("empty capability: %v", err)
	}
	cause := errors.New("catalog unavailable")
	if _, err := workspaceagent.ModelLockForRuntime(resolved, cause, "pi"); !errors.Is(err, cause) {
		t.Fatalf("resolution error lost: %v", err)
	}
}

func TestAgentSessionFiltersByRuntimeCapabilitiesWithoutDefaultRuntime(t *testing.T) {
	messages, responses, chat := runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions
	catalog := &fakePlatformAgentModels{available: []llmgateway.AvailableGateway{{ID: "models", Models: map[string]llmgateway.Model{
		"multi":            {Protocol: responses, SupportedProtocols: []runnerv1.ModelProtocol{responses, messages}, ContextWindowTokens: 100000, MaxOutputTokens: 10000},
		"chat":             {Protocol: responses, SupportedProtocols: []runnerv1.ModelProtocol{chat}, ContextWindowTokens: 100000, MaxOutputTokens: 10000},
		"unknown-capacity": {Protocol: messages, SupportedProtocols: []runnerv1.ModelProtocol{messages}},
	}}}}
	models, _ := workspaceagent.NewPlatformModelResolver(catalog)
	for _, tc := range []struct {
		runtime string
		want    string
	}{
		{"pi", "chat,multi"}, {"codex", "multi"}, {"claude", "multi,unknown-capacity"},
	} {
		available, err := models.ListAvailableModels(personalModelContext(t), workspaceagent.ConversationTypeAgentSession, tc.runtime)
		got := ""
		for _, model := range available.Models {
			if got != "" {
				got += ","
			}
			got += model.ModelRef.Model
		}
		if err != nil || got != tc.want {
			t.Fatalf("%s candidates=%s err=%v; want %s", tc.runtime, got, err, tc.want)
		}
	}
}

func TestDirectChatRebuildsEndpointFromChosenProtocolAndPreservesFrozenLock(t *testing.T) {
	catalog := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{
		GatewayID: "models", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ModelID: "coding-id", ProviderID: "compatible",
		Protocol:           runnerv1.ModelProtocolOpenAIResponses,
		SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages},
		BaseURL:            "https://model.invalid/v1", RawBaseURL: "https://model.invalid", Secret: "platform-key",
	}}
	models, _ := workspaceagent.NewPlatformModelResolver(catalog)
	lock, err := models.Lock(t.Context())
	if err != nil || string(lock.Protocol) != string(runnerv1.ModelProtocolAnthropicMessages) || lock.BaseURL != "https://model.invalid" {
		t.Fatalf("direct Chat lock=%+v err=%v", lock, err)
	}
	catalog.resolved.Protocol = runnerv1.ModelProtocolOpenAIChatCompletions
	catalog.resolved.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}
	catalog.resolved.RawBaseURL = "https://changed.invalid"
	frozen, err := models.Resolve(t.Context(), lock)
	if err != nil || frozen.Protocol != lock.Protocol || frozen.BaseURL != lock.BaseURL || frozen.APIKey != "platform-key" {
		t.Fatalf("frozen direct Chat=%+v err=%v", frozen, err)
	}
}
