package llmgateway

import (
	"encoding/json"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func selectedCatalogType(selected, endpoint, version string) string {
	switch selected {
	case "apigo", "openrouter", "llmgateway", "new-api", "one-api":
		return selected
	case "custom":
		if version == "ai-gateway.v1" {
			return "apigo"
		}
		return selected
	case "", "auto":
		if isApiGoCatalog(endpoint) || version == "ai-gateway.v1" {
			return "apigo"
		}
		if isOfficialCatalog(endpoint, "openrouter.ai", "/api/v1/models") {
			return "openrouter"
		}
		if isOfficialCatalog(endpoint, "api.llmgateway.io", "/v1/models") {
			return "llmgateway"
		}
		return "generic"
	default:
		return ""
	}
}

func isOfficialCatalog(endpoint, host, path string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), host) && (u.Port() == "" || u.Port() == "443") && u.Path == path
}

func (item catalogModel) discoveredSelected(id, kind string) DiscoveredModel {
	switch kind {
	case "apigo":
		return item.discovered(id, true)
	case "openrouter", "llmgateway":
		model := DiscoveredModel{
			ModelID:             id,
			ContextWindowTokens: positiveContextSize(item.ContextLength),
			InputModalities:     discoveredInputModalities(item),
		}
		if kind == "openrouter" {
			var top struct {
				Max json.RawMessage `json:"max_completion_tokens"`
			}
			_ = json.Unmarshal(item.TopProvider, &top)
			model.MaxOutputTokens = positiveContextSize(top.Max)
			model.SupportedProtocols = openRouterProtocols(item.Endpoints)
			model.SupportsEmbeddings = openRouterSupportsEmbeddings(item.Endpoints)
			model.Pricing = externalPricing(item.Pricing, nil)
		} else {
			model.MaxOutputTokens = positiveContextSize(item.GatewayMaxOutput)
			model.Pricing = externalPricing(item.Pricing, item.Providers)
		}
		return model
	case "new-api", "one-api":
		return DiscoveredModel{
			ModelID:             id,
			ContextWindowTokens: firstPositiveContextSize(item.ContextSize, item.ContextWindow),
			MaxOutputTokens:     firstPositiveContextSize(item.MaxOutput, item.MaxCompletion),
			InputModalities:     discoveredInputModalities(item),
			SupportedProtocols:  newAPIProtocols(item.SupportedEndpointTypes),
		}
	case "custom":
		return DiscoveredModel{
			ModelID:             id,
			ContextWindowTokens: firstPositiveContextSize(item.ContextSize, item.ContextWindow, item.ContextLength),
			MaxOutputTokens:     firstPositiveContextSize(item.MaxOutput, item.MaxCompletion, item.GatewayMaxOutput),
			InputModalities:     discoveredInputModalities(item),
		}
	default:
		return DiscoveredModel{ModelID: id}
	}
}

func firstPositiveContextSize(candidates ...json.RawMessage) int {
	for _, raw := range candidates {
		if value := positiveContextSize(raw); value > 0 {
			return value
		}
	}
	return 0
}

func newAPIProtocols(raw json.RawMessage) []runnerv1.ModelProtocol {
	var endpoints []string
	if json.Unmarshal(raw, &endpoints) != nil {
		return nil
	}
	var result []runnerv1.ModelProtocol
	for _, mapping := range []struct {
		name     string
		protocol runnerv1.ModelProtocol
	}{
		{"anthropic", runnerv1.ModelProtocolAnthropicMessages},
		{"openai-response", runnerv1.ModelProtocolOpenAIResponses},
		{"openai", runnerv1.ModelProtocolOpenAIChatCompletions},
	} {
		if slices.Contains(endpoints, mapping.name) {
			result = append(result, mapping.protocol)
		}
	}
	return result
}

func openRouterProtocols(raw json.RawMessage) []runnerv1.ModelProtocol {
	var endpoints []string
	if json.Unmarshal(raw, &endpoints) != nil {
		return nil
	}
	var result []runnerv1.ModelProtocol
	for _, mapping := range []struct {
		path     string
		protocol runnerv1.ModelProtocol
	}{
		{"/api/v1/messages", runnerv1.ModelProtocolAnthropicMessages},
		{"/api/v1/responses", runnerv1.ModelProtocolOpenAIResponses},
		{"/api/v1/chat/completions", runnerv1.ModelProtocolOpenAIChatCompletions},
	} {
		if slices.Contains(endpoints, mapping.path) {
			result = append(result, mapping.protocol)
		}
	}
	return result
}

func openRouterSupportsEmbeddings(raw json.RawMessage) bool {
	var endpoints []string
	if json.Unmarshal(raw, &endpoints) != nil {
		return false
	}
	return slices.Contains(endpoints, "/api/v1/embeddings")
}

type externalProvider struct {
	Pricing map[string]json.RawMessage `json:"pricing"`
}

func externalPricing(raw, providersRaw json.RawMessage) *llmcost.Prices {
	var prices map[string]json.RawMessage
	if json.Unmarshal(raw, &prices) != nil {
		return nil
	}
	var providers []externalProvider
	if hasCatalogValue(providersRaw) && json.Unmarshal(providersRaw, &providers) != nil {
		return nil
	}
	var rates apiGoRates
	for i, key := range []string{"prompt", "completion", "internal_reasoning", "input_cache_read", "input_cache_write"} {
		rates[i] = agreedExternalRate(prices[key], providers, key)
	}
	// Multiple cache-write TTLs cannot be represented as one rate.
	if hasCatalogValue(prices["input_cache_write_1h"]) {
		rates[4] = 0
	}
	result := rates.prices()
	if !result.Available() || result.Validate() != nil {
		return nil
	}
	return &result
}

func agreedExternalRate(raw json.RawMessage, providers []externalProvider, key string) float64 {
	rate, ok := tokenPrice(raw)
	if !ok {
		return 0
	}
	for _, provider := range providers {
		other, valid := tokenPrice(provider.Pricing[key])
		if !valid || other != rate {
			return 0
		}
	}
	return rate
}

func tokenPrice(raw json.RawMessage) (float64, bool) {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return 0, false
	}
	value, err := strconv.ParseFloat(text, 64)
	value *= 1_000_000
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1_000_000 {
		return 0, false
	}
	return value, true
}
