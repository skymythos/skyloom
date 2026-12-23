package llmgateway

import (
	"errors"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"reflect"
	"strings"
	"testing"
)

func TestSelectedCatalogs(t *testing.T) {
	payload := `{"catalog_version":"ai-gateway.v1","data":[{"id":"org/model","context_length":128000,"max_output":8192,"top_provider":{"max_completion_tokens":4096},"endpoints":["/api/v1/chat/completions","/api/v1/messages","/api/v1/responses"],"pricing":{"prompt":"0.000003","completion":"0.000006"}}]}`
	for _, tc := range []struct {
		kind, endpoint string
		want           DiscoveredModel
	}{
		{"openrouter", "https://proxy.example/v1/models", DiscoveredModel{ModelID: "org/model", ContextWindowTokens: 128000, MaxOutputTokens: 4096, Pricing: &llmcost.Prices{Input: 3, Output: 6}, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions}}},
		{"llmgateway", "https://proxy.example/v1/models", DiscoveredModel{ModelID: "org/model", ContextWindowTokens: 128000, MaxOutputTokens: 8192, Pricing: &llmcost.Prices{Input: 3, Output: 6}}},
		{"new-api", "https://openrouter.ai/api/v1/models", DiscoveredModel{ModelID: "org/model"}},
		{"one-api", "https://api.apigo.ai/v1/models", DiscoveredModel{ModelID: "org/model"}},
		{"custom", "https://api.apigo.ai/v1/models", DiscoveredModel{ModelID: "org/model"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			got, err := decodeSelectedModelCatalog(strings.NewReader(payload), tc.endpoint, tc.kind)
			if err != nil || !reflect.DeepEqual(got, []DiscoveredModel{tc.want}) {
				t.Fatalf("got %#v, %v", got, err)
			}
		})
	}
}

func TestCatalogAutoAndInvalidMetadata(t *testing.T) {
	payload := `{"data":[{"id":"m","context_length":-1,"max_output":-3,"top_provider":{"max_completion_tokens":-2},"endpoints":["/api/v1/chat/completions"],"pricing":{"prompt":"-1","completion":"NaN"}}]}`
	for _, endpoint := range []string{"https://openrouter.ai/api/v1/models", "https://api.llmgateway.io/v1/models"} {
		got, err := decodeSelectedModelCatalog(strings.NewReader(payload), endpoint, "")
		if err != nil || len(got) != 1 || got[0].ContextWindowTokens != 0 || got[0].MaxOutputTokens != 0 || got[0].Pricing != nil {
			t.Fatalf("got %#v, %v", got, err)
		}
	}
	got, err := decodeSelectedModelCatalog(strings.NewReader(payload), "https://openrouter.ai.example/api/v1/models", "auto")
	if err != nil || !reflect.DeepEqual(got, []DiscoveredModel{{ModelID: "m"}}) {
		t.Fatalf("spoofed host: %#v, %v", got, err)
	}
	if _, err := decodeSelectedModelCatalog(strings.NewReader(payload), "https://example.com", "invalid"); !errors.Is(err, ErrDiscoveryFailed) {
		t.Fatalf("invalid type: %v", err)
	}
}

func TestLLMGatewayConflictingProviderPrices(t *testing.T) {
	payload := `{"data":[{"id":"m","pricing":{"prompt":"0.000001","completion":"0.000002"},"providers":[{"pricing":{"prompt":"0.000001","completion":"0.000003"}}]}]}`
	got, err := decodeSelectedModelCatalog(strings.NewReader(payload), "https://api.llmgateway.io/v1/models", "auto")
	if err != nil || len(got) != 1 || got[0].Pricing == nil || got[0].Pricing.Input != 1 || got[0].Pricing.Output != 0 {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestNewAPIAndOneAPICatalogMetadata(t *testing.T) {
	payload := `{"data":[
		{"id":"claude-sonnet-4-6","context_window":200000,"max_output_tokens":16384,"supported_endpoint_types":["openai","anthropic","openai-response","gemini"]},
		{"id":"gpt-5","context_size":400000,"max_completion_tokens":32768,"supported_endpoint_types":["openai-response"]},
		{"id":"invalid","context_window":-1,"supported_endpoint_types":"bad"}
	]}`
	want := []DiscoveredModel{
		{ModelID: "claude-sonnet-4-6", ContextWindowTokens: 200000, MaxOutputTokens: 16384, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions}},
		{ModelID: "gpt-5", ContextWindowTokens: 400000, MaxOutputTokens: 32768, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
		{ModelID: "invalid"},
	}
	for _, kind := range []string{"new-api", "one-api"} {
		t.Run(kind, func(t *testing.T) {
			got, err := decodeSelectedModelCatalog(strings.NewReader(payload), "https://maas.internal/v1/models", kind)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v, %v", got, err)
			}
		})
	}
}

func TestCustomCatalogCapacityMetadata(t *testing.T) {
	payload := `{"data":[
		{"id":"qwen3-coder","context_length":262144,"max_output":32768,"architecture":{"input_modalities":["text","image"]},"pricing":{"prompt":"0.000001","completion":"0.000002"}},
		{"id":"deepseek-v3","context_window":131072,"max_output_tokens":8192,"input_modalities":["text"]}
	]}`
	want := []DiscoveredModel{
		{ModelID: "deepseek-v3", ContextWindowTokens: 131072, MaxOutputTokens: 8192, InputModalities: []string{"text"}},
		{ModelID: "qwen3-coder", ContextWindowTokens: 262144, MaxOutputTokens: 32768, InputModalities: []string{"text", "image"}},
	}
	got, err := decodeSelectedModelCatalog(strings.NewReader(payload), "https://custom-maas.internal/v1/models", "custom")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, %v", got, err)
	}
}
