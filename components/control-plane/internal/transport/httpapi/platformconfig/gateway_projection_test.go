package platformconfighttp

import (
	"reflect"
	"testing"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestProjectGatewayPreservesModelSupportedProtocols(t *testing.T) {
	value := projectGateway(llmgateway.Gateway{
		ID: "gateway-a", Name: "Gateway A", BaseURL: "https://gateway.example.com", Revision: 3,
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions},
		Models: map[string]llmgateway.Model{
			"chat": {DefaultRuntimeID: "pi", PreferredRuntimeID: "codex", ProviderID: "compatible", ModelID: "chat-a", IconBrand: "claude", Protocol: runnerv1.ModelProtocolOpenAIChatCompletions, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions, runnerv1.ModelProtocolOpenAIResponses}},
		},
	})

	if len(value.Models) != 1 {
		t.Fatalf("models = %#v, want one projection", value.Models)
	}
	if value.Models[0].IconBrand != "claude" {
		t.Fatalf("icon brand = %q", value.Models[0].IconBrand)
	}
	if value.Models[0].PreferredRuntimeID != "codex" {
		t.Fatalf("preferred runtime = %q", value.Models[0].PreferredRuntimeID)
	}
	want := []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions, runnerv1.ModelProtocolOpenAIResponses}
	if !reflect.DeepEqual(value.Models[0].SupportedProtocols, want) {
		t.Fatalf("supported protocols = %#v, want %#v", value.Models[0].SupportedProtocols, want)
	}
}

func TestProjectGatewayModelInputRoundTripsPricing(t *testing.T) {
	input := gatewayModel{
		DefaultRuntimeID: "pi", PreferredRuntimeID: "codex", ProviderID: "compatible", ModelID: "chat-a", Protocol: runnerv1.ModelProtocolOpenAIChatCompletions,
		IconBrand:           "qwen",
		SupportedProtocols:  []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions, runnerv1.ModelProtocolOpenAIResponses},
		ContextWindowTokens: 128000,
		MaxOutputTokens:     8192,
		InputModalities:     []string{"text", "image"},
		Pricing:             llmcost.Prices{Input: 0.25, Output: 2.5, Reasoning: 3.75, CacheRead: 0.025, CacheWrite: 0.5},
	}
	value := projectGatewayModelInput(input)

	if value.ContextWindowTokens != 128000 {
		t.Fatalf("context window = %d, want 128000", value.ContextWindowTokens)
	}
	if value.MaxOutputTokens != 8192 {
		t.Fatalf("max output = %d, want 8192", value.MaxOutputTokens)
	}
	want := []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions, runnerv1.ModelProtocolOpenAIResponses}
	if !reflect.DeepEqual(value.SupportedProtocols, want) {
		t.Fatalf("supported protocols = %#v, want %#v", value.SupportedProtocols, want)
	}
	projected := projectGateway(llmgateway.Gateway{Models: map[string]llmgateway.Model{"chat": value}})
	if len(projected.Models) != 1 || projected.Models[0].DefaultRuntimeID != "" || projected.Models[0].PreferredRuntimeID != "codex" || projected.Models[0].IconBrand != "qwen" || !reflect.DeepEqual(projected.Models[0].InputModalities, []string{"text", "image"}) || !reflect.DeepEqual(projected.Models[0].Pricing, input.Pricing) {
		t.Fatalf("round-tripped pricing = %#v, want %#v", projected.Models, input.Pricing)
	}
}

func TestProjectGatewayModelInputKeepsEmptyCapabilitiesAndIgnoresLegacyCLI(t *testing.T) {
	value := projectGatewayModelInput(gatewayModel{DefaultRuntimeID: "codex", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{}})
	if value.SupportedProtocols == nil || value.DefaultRuntimeID != "" {
		t.Fatalf("empty capabilities or legacy CLI changed: %#v", value)
	}
	legacy := projectGatewayModelInput(gatewayModel{Protocol: runnerv1.ModelProtocolOpenAIResponses})
	if legacy.SupportedProtocols != nil {
		t.Fatalf("legacy absence became explicit capabilities: %#v", legacy)
	}
}
