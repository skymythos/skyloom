package llmgateway

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func TestAgentProtocolSelectionUsesAdvertisedCapabilities(t *testing.T) {
	responses := runnerv1.ModelProtocolOpenAIResponses
	messages := runnerv1.ModelProtocolAnthropicMessages
	chat := runnerv1.ModelProtocolOpenAIChatCompletions
	for _, tc := range []struct {
		name      string
		supported []runnerv1.ModelProtocol
		want      runnerv1.ModelProtocol
	}{
		{"missing capabilities", nil, ""},
		{"explicit empty", []runnerv1.ModelProtocol{}, ""},
		{"unknown", []runnerv1.ModelProtocol{"unknown"}, ""},
		{"messages before responses", []runnerv1.ModelProtocol{responses, messages}, messages},
		{"order independent", []runnerv1.ModelProtocol{messages, responses}, messages},
		{"all capabilities", []runnerv1.ModelProtocol{chat, responses, messages}, messages},
		{"responses before chat", []runnerv1.ModelProtocol{chat, responses}, responses},
		{"chat only", []runnerv1.ModelProtocol{chat}, chat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SelectAgentProtocol(tc.supported)
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("selection = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}
}

func TestCLIProtocolSelectionUsesAdapterOrder(t *testing.T) {
	responses := runnerv1.ModelProtocolOpenAIResponses
	messages := runnerv1.ModelProtocolAnthropicMessages
	chat := runnerv1.ModelProtocolOpenAIChatCompletions
	for _, test := range []struct {
		name      string
		supported []runnerv1.ModelProtocol
		adapter   []string
		want      runnerv1.ModelProtocol
	}{
		{name: "messages first", supported: []runnerv1.ModelProtocol{responses, messages}, adapter: []string{string(messages), string(responses)}, want: messages},
		{name: "responses first", supported: []runnerv1.ModelProtocol{chat, responses, messages}, adapter: []string{string(responses), string(chat)}, want: responses},
		{name: "missing capabilities", adapter: []string{string(messages), string(responses)}},
		{name: "explicit empty", supported: []runnerv1.ModelProtocol{}, adapter: []string{string(responses)}},
		{name: "no intersection", supported: []runnerv1.ModelProtocol{messages}, adapter: []string{string(responses)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, ok := SelectCLIProtocol(test.supported, test.adapter)
			if got != test.want || ok != (test.want != "") {
				t.Fatalf("SelectCLIProtocol() = %q, %v; want %q", got, ok, test.want)
			}
		})
	}
}

func TestGatewayModelCapabilitiesRoundTripDerivesProtocol(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.json")
	registry, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.Protocol = runnerv1.ModelProtocolOpenAIResponses
	model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIChatCompletions}
	gateway.Models["coding"] = model
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Protocols) != 3 {
		t.Fatalf("gateway protocols = %v", saved.Protocols)
	}
	// Returned and caller-owned slices cannot mutate the persisted capability set.
	saved.Models["coding"].SupportedProtocols[0] = "mutated"
	gateway.Models["coding"].SupportedProtocols[1] = "mutated"
	registry, err = New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := registry.GetAdmin(admin, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIChatCompletions}
	if got := loaded.Models["coding"]; got.Protocol != runnerv1.ModelProtocolAnthropicMessages || !reflect.DeepEqual(got.SupportedProtocols, want) {
		t.Fatalf("persisted model = %+v", got)
	}
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: saved.ID, APIKey: "test-platform-key"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SelectPlatformAgentModel(admin, SelectPlatformAgentModelRequest{GatewayID: saved.ID, Model: "coding"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolvePlatformAgentModel(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	selected, ok := SelectAgentProtocol(resolved.SupportedProtocols)
	if !ok || selected != runnerv1.ModelProtocolAnthropicMessages || resolved.Protocol != runnerv1.ModelProtocolAnthropicMessages || !reflect.DeepEqual(resolved.SupportedProtocols, want) {
		t.Fatal("resolved model lost capabilities or did not derive protocol")
	}
}

func TestGatewayRejectsInvalidCapabilitySets(t *testing.T) {
	for _, supported := range [][]runnerv1.ModelProtocol{
		{"unknown"},
		{runnerv1.ModelProtocolOpenAIResponses, "unknown"},
	} {
		registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
		admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
		gateway := testGateway()
		model := gateway.Models["coding"]
		model.Protocol = runnerv1.ModelProtocolOpenAIResponses
		model.SupportedProtocols = supported
		gateway.Models["coding"] = model
		if _, err := registry.Save(admin, SaveRequest{Gateway: gateway}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("capabilities %v accepted: %v", supported, err)
		}
	}
}

func TestPlatformAgentAcceptsMessagesAndChatOnlyModels(t *testing.T) {
	for _, protocol := range []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIChatCompletions} {
		t.Run(string(protocol), func(t *testing.T) {
			registry, _ := New(Config{Path: filepath.Join(t.TempDir(), "g.json"), EncryptionKey: testKey()})
			admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
			gateway := testGateway()
			model := gateway.Models["coding"]
			model.Protocol = protocol
			gateway.Models["coding"] = model
			if _, err := registry.Save(admin, SaveRequest{Gateway: gateway}); err != nil {
				t.Fatal(err)
			}
			if _, err := registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "test-key"}); err != nil {
				t.Fatal(err)
			}
			if _, err := registry.SelectPlatformAgentModel(admin, SelectPlatformAgentModelRequest{GatewayID: gateway.ID, Model: "coding"}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGatewayNormalizesDeclaredCapabilitiesWithoutInference(t *testing.T) {
	messages, responses, chat := runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions
	for _, tc := range []struct {
		name      string
		legacy    runnerv1.ModelProtocol
		supported []runnerv1.ModelProtocol
		want      runnerv1.ModelProtocol
		wantSet   []runnerv1.ModelProtocol
	}{
		{"supported only", "", []runnerv1.ModelProtocol{responses, messages}, messages, []runnerv1.ModelProtocol{responses, messages}},
		{"stale default excluded", responses, []runnerv1.ModelProtocol{messages}, messages, []runnerv1.ModelProtocol{messages}},
		{"invalid legacy ignored", "unknown", []runnerv1.ModelProtocol{chat}, chat, []runnerv1.ModelProtocol{chat}},
		{"duplicate capabilities", responses, []runnerv1.ModelProtocol{chat, responses, chat}, responses, []runnerv1.ModelProtocol{chat, responses}},
		{"legacy single", responses, nil, responses, []runnerv1.ModelProtocol{responses}},
		{"no provider inference", "", nil, "", nil},
		{"explicit empty set rejects legacy", responses, []runnerv1.ModelProtocol{}, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := testGateway()
			model := gateway.Models["coding"]
			model.Protocol, model.SupportedProtocols = tc.legacy, tc.supported
			gateway.Models["coding"] = model
			normalized, err := normalizeGateway(gateway)
			if tc.want == "" {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("empty capabilities accepted: %v", err)
				}
				return
			}
			got := normalized.Models["coding"]
			if err != nil || got.Protocol != tc.want || !reflect.DeepEqual(got.SupportedProtocols, tc.wantSet) {
				t.Fatalf("normalized=%+v err=%v", got, err)
			}
			if err = validateGateway(normalized); err != nil {
				t.Fatal(err)
			}
			if len(normalized.Protocols) != len(tc.wantSet) {
				t.Fatalf("stale default leaked into gateway protocols: %v", normalized.Protocols)
			}
		})
	}
}

func TestSelectAgentRuntimeUsesProtocolCapabilities(t *testing.T) {
	for _, tc := range []struct {
		name            string
		supported       []runnerv1.ModelProtocol
		context, output int
		want            string
	}{
		{"missing capabilities", nil, 100000, 10000, ""},
		{"Responses", []runnerv1.ModelProtocol{"openai-responses"}, 0, 0, "codex"},
		{"Messages before Responses with capacities", []runnerv1.ModelProtocol{"openai-responses", "anthropic-messages"}, 100000, 10000, "pi"},
		{"Messages without capacities falls back to Responses", []runnerv1.ModelProtocol{"openai-responses", "anthropic-messages"}, 0, 0, "codex"},
		{"Messages only missing capacities", []runnerv1.ModelProtocol{"anthropic-messages"}, 0, 0, ""},
		{"Chat with capacities", []runnerv1.ModelProtocol{"openai-chat-completions"}, 100000, 10000, "pi"},
		{"Chat missing context", []runnerv1.ModelProtocol{"openai-chat-completions"}, 0, 10000, ""},
		{"Chat missing output", []runnerv1.ModelProtocol{"openai-chat-completions"}, 100000, 0, ""},
		{"explicit empty", []runnerv1.ModelProtocol{}, 100000, 10000, ""},
		{"unknown", []runnerv1.ModelProtocol{"unknown"}, 100000, 10000, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SelectAgentRuntime(tc.supported, tc.context, tc.output)
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("runtime=%q ok=%v want=%q", got, ok, tc.want)
			}
		})
	}
	t.Run("claude overlay enabled", func(t *testing.T) {
		t.Setenv(agentruntime.OptionalRuntimesEnv, "claude")
		got, ok := SelectAgentRuntime([]runnerv1.ModelProtocol{"openai-responses", "anthropic-messages"}, 0, 0)
		if !ok || got != "claude" {
			t.Fatalf("runtime=%q ok=%v want=claude", got, ok)
		}
	})
}
