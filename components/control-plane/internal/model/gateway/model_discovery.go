package llmgateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// DiscoveredModel contains only catalog metadata, never a saved configuration.
type DiscoveredModel struct {
	Pricing             *llmcost.Prices          `json:"pricing,omitempty"`
	ModelID             string                   `json:"modelId"`
	ContextWindowTokens int                      `json:"contextWindowTokens,omitempty"`
	MaxOutputTokens     int                      `json:"maxOutputTokens,omitempty"`
	InputModalities     []string                 `json:"inputModalities,omitempty"`
	SupportedProtocols  []runnerv1.ModelProtocol `json:"supportedProtocols,omitempty"`
	SupportsEmbeddings  bool                     `json:"supportsEmbeddings,omitempty"`
}

type catalogModel struct {
	ID                     string          `json:"id"`
	ContextSize            json.RawMessage `json:"context_size"`
	ContextWindow          json.RawMessage `json:"context_window"`
	MaxOutput              json.RawMessage `json:"max_output_tokens"`
	MaxCompletion          json.RawMessage `json:"max_completion_tokens"`
	Capabilities           json.RawMessage `json:"capabilities"`
	Architecture           json.RawMessage `json:"architecture"`
	InputModalities        json.RawMessage `json:"input_modalities"`
	ModalityInput          json.RawMessage `json:"modality_input"`
	Modalities             json.RawMessage `json:"modalities"`
	BillingUnit            json.RawMessage `json:"billing_unit"`
	PricingHeadline        json.RawMessage `json:"pricing_headline"`
	PriceItems             json.RawMessage `json:"price_items"`
	ContextLength          json.RawMessage `json:"context_length"`
	GatewayMaxOutput       json.RawMessage `json:"max_output"`
	TopProvider            json.RawMessage `json:"top_provider"`
	Endpoints              json.RawMessage `json:"endpoints"`
	SupportedEndpointTypes json.RawMessage `json:"supported_endpoint_types"`
	Pricing                json.RawMessage `json:"pricing"`
	Providers              json.RawMessage `json:"providers"`
}

func (item catalogModel) discovered(id string, extended bool) DiscoveredModel {
	model := DiscoveredModel{ModelID: id}
	if !extended {
		return model
	}
	model.ContextWindowTokens = positiveContextSize(item.ContextSize)
	if model.ContextWindowTokens == 0 {
		model.ContextWindowTokens = positiveContextSize(item.ContextWindow)
	}
	model.MaxOutputTokens = positiveContextSize(item.MaxOutput)
	if model.MaxOutputTokens == 0 {
		model.MaxOutputTokens = positiveContextSize(item.MaxCompletion)
	}
	model.SupportedProtocols = apiGoProtocols(item.Capabilities)
	model.SupportsEmbeddings = apiGoSupportsEmbeddings(item.Capabilities)
	model.InputModalities = discoveredInputModalities(item)
	model.Pricing = apiGoPricing(item.BillingUnit, item.PricingHeadline, item.PriceItems)
	return model
}

func decodeModelCatalog(body io.Reader, endpoint string) ([]DiscoveredModel, error) {
	return decodeSelectedModelCatalog(body, endpoint, "auto")
}

func decodeSelectedModelCatalog(body io.Reader, endpoint, catalogType string) ([]DiscoveredModel, error) {
	// ApiGo includes pricing and other metadata that an ID-only catalog lacks.
	const maxCatalogBytes = 8 << 20
	data, err := io.ReadAll(io.LimitReader(body, maxCatalogBytes+1))
	if err != nil || len(data) > maxCatalogBytes {
		return nil, ErrDiscoveryFailed
	}
	var payload struct {
		CatalogVersion string         `json:"catalog_version"`
		Data           []catalogModel `json:"data"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, ErrDiscoveryFailed
	}
	catalogType = selectedCatalogType(catalogType, endpoint, payload.CatalogVersion)
	if catalogType == "" {
		return nil, ErrDiscoveryFailed
	}
	seen := make(map[string]struct{}, len(payload.Data))
	models := make([]DiscoveredModel, 0, len(payload.Data))
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if !modelIDPattern.MatchString(id) {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		models = append(models, item.discoveredSelected(id, catalogType))
		if len(models) == 1000 {
			break
		}
	}
	sort.Slice(models, func(i, j int) bool { return strings.ToLower(models[i].ModelID) < strings.ToLower(models[j].ModelID) })
	return models, nil
}

func isApiGoCatalog(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), "api.apigo.ai") &&
		(u.Port() == "" || u.Port() == "443") && u.Path == "/v1/models"
}

func positiveContextSize(raw json.RawMessage) int {
	var value int64
	// Keep the value exact across the Go/JSON/JavaScript configuration boundary.
	if json.Unmarshal(raw, &value) != nil || value <= 0 || value > 1<<53-1 || int64(int(value)) != value {
		return 0
	}
	return int(value)
}

func apiGoProtocols(raw json.RawMessage) []runnerv1.ModelProtocol {
	var capabilities map[string]json.RawMessage
	if json.Unmarshal(raw, &capabilities) != nil {
		return nil
	}
	var protocols []runnerv1.ModelProtocol
	for _, mapping := range []struct {
		key      string
		protocol runnerv1.ModelProtocol
	}{
		{"anthropic_messages", runnerv1.ModelProtocolAnthropicMessages},
		{"responses", runnerv1.ModelProtocolOpenAIResponses},
		{"chat_completions", runnerv1.ModelProtocolOpenAIChatCompletions},
	} {
		var supported bool
		if json.Unmarshal(capabilities[mapping.key], &supported) == nil && supported {
			protocols = append(protocols, mapping.protocol)
		}
	}
	return protocols
}

func apiGoSupportsEmbeddings(raw json.RawMessage) bool {
	var capabilities map[string]json.RawMessage
	if json.Unmarshal(raw, &capabilities) != nil {
		return false
	}
	for _, key := range []string{"embeddings", "openai_embeddings"} {
		var supported bool
		if json.Unmarshal(capabilities[key], &supported) == nil && supported {
			return true
		}
	}
	return false
}

func discoveredInputModalities(item catalogModel) []string {
	for _, raw := range []json.RawMessage{
		nestedRawField(item.Architecture, "input_modalities"),
		item.InputModalities,
		item.ModalityInput,
		nestedRawField(item.Modalities, "input"),
		nestedRawField(item.Capabilities, "input_modalities"),
	} {
		if modalities := parseCatalogModalities(raw); len(modalities) > 0 {
			return modalities
		}
	}
	return capabilityImageModalities(item.Capabilities)
}

func nestedRawField(raw json.RawMessage, field string) json.RawMessage {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return nil
	}
	return object[field]
}

func parseCatalogModalities(raw json.RawMessage) []string {
	var values []string
	if json.Unmarshal(raw, &values) != nil || len(values) == 0 {
		return nil
	}
	hasText, hasImage := false, false
	for _, item := range values {
		switch strings.ToLower(strings.TrimSpace(item)) {
		case "text":
			hasText = true
		case "image":
			hasImage = true
		}
	}
	if hasImage {
		return []string{"text", "image"}
	}
	if hasText {
		return []string{"text"}
	}
	return nil
}

func capabilityImageModalities(raw json.RawMessage) []string {
	var capabilities map[string]json.RawMessage
	if json.Unmarshal(raw, &capabilities) != nil {
		return nil
	}
	for _, key := range []string{"vision", "image", "images"} {
		var supported bool
		if json.Unmarshal(capabilities[key], &supported) == nil && supported {
			return []string{"text", "image"}
		}
	}
	return nil
}

func discoveryFlightKey(gatewayID, endpoint, catalogType, secret string) string {
	digest := sha256.Sum256([]byte(secret))
	return gatewayID + "\x00" + endpoint + "\x00" + catalogType + "\x00" + hex.EncodeToString(digest[:])
}

func cloneDiscoveredModels(models []DiscoveredModel) []DiscoveredModel {
	if models == nil {
		return nil
	}
	cloned := make([]DiscoveredModel, len(models))
	for i, model := range models {
		cloned[i] = model
		if model.InputModalities != nil {
			cloned[i].InputModalities = append([]string(nil), model.InputModalities...)
		}
		if model.SupportedProtocols != nil {
			cloned[i].SupportedProtocols = append([]runnerv1.ModelProtocol(nil), model.SupportedProtocols...)
		}
	}
	return cloned
}

func fetchModelCatalog(ctx context.Context, r *Registry, gatewayID, endpoint, secret, catalogType string) ([]DiscoveredModel, error) {
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, ErrInvalid
	}
	httpRequest.Header.Set("Authorization", "Bearer "+secret)
	httpRequest.Header.Set("Accept", "application/json")
	response, err := r.httpClient.Do(httpRequest)
	diag := upstreamDiagnostic{Operation: "llm_discover_models", GatewayID: gatewayID, Endpoint: endpoint}
	if checkErr := r.checkUpstreamResponse(ctx, response, err, diag, ErrDiscoveryUnauthorized, ErrDiscoveryFailed); checkErr != nil {
		if response != nil {
			_ = response.Body.Close()
		}
		return nil, checkErr
	}
	defer func() { _ = response.Body.Close() }()
	models, err := decodeSelectedModelCatalog(response.Body, endpoint, catalogType)
	if err != nil {
		diag.Reason = "invalid_payload"
		diag.Status = response.StatusCode
		diag.RequestID = safeUpstreamRequestID(response.Header)
		r.logUpstreamFailure(ctx, diag)
		return nil, err
	}
	return models, nil
}
