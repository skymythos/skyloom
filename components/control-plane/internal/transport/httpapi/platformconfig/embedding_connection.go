package platformconfighttp

import (
	"net/http"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type saveEmbeddingConnectionRequest struct {
	Gateway          gatewayProjection                    `json:"gateway"`
	SourceGatewayID  string                               `json:"sourceGatewayId,omitempty"`
	ExpectedRevision uint64                               `json:"expectedRevision"`
	Credential       *llmgateway.EmbeddingCredentialInput `json:"credential,omitempty"`
}

func (h *Handler) embeddingOptions(w http.ResponseWriter, r *http.Request) {
	if _, err := decode.Query(r, decode.Spec{}); err != nil {
		h.invalid(w, r)
		return
	}
	value, err := h.config.LLMGateways.EmbeddingOptions(r.Context())
	h.writeGateway(w, r, value, err)
}

// embeddingSaveConnection 将数组形式的 HTTP 模型转换成领域映射，凭据与网关由领域事务一起保存。
func (h *Handler) embeddingSaveConnection(w http.ResponseWriter, r *http.Request) {
	var input saveEmbeddingConnectionRequest
	if !h.json(w, r, &input) {
		return
	}
	models := make(map[string]llmgateway.Model, len(input.Gateway.Models))
	for _, model := range input.Gateway.Models {
		if model.ModelID == "" {
			h.invalid(w, r)
			return
		}
		if _, exists := models[model.ModelID]; exists {
			h.invalid(w, r)
			return
		}
		models[model.ModelID] = projectGatewayModelInput(model)
	}
	value, err := h.config.LLMGateways.SaveEmbeddingConnection(r.Context(), llmgateway.SaveEmbeddingConnectionRequest{
		Gateway:          llmgateway.Gateway{ID: input.Gateway.ID, Source: input.Gateway.Source, SourceGatewayID: input.Gateway.SourceGatewayID, Name: input.Gateway.Name, BaseURL: input.Gateway.BaseURL, Protocols: input.Gateway.Protocols, Models: models},
		SourceGatewayID:  input.SourceGatewayID,
		ExpectedRevision: input.ExpectedRevision, Credential: input.Credential,
	})
	if err != nil {
		h.gatewayFailure(w, r, err)
		return
	}
	response.OK(w, r, struct {
		Gateway    gatewayProjection                   `json:"gateway"`
		Credential llmgateway.PlatformCredentialStatus `json:"credential"`
	}{projectGateway(value.Gateway), value.Credential})
}

func (h *Handler) gatewayDiscover(w http.ResponseWriter, r *http.Request, embedding bool) {
	var input llmgateway.DiscoverModelsRequest
	if embedding {
		if !h.json(w, r, &input) {
			return
		}
	} else {
		// LLM 保持原合同；Embedding 的自定义 Header 不扩散到 LLM 接口。
		var legacy struct {
			CatalogType     string `json:"catalogType,omitempty"`
			GatewayID       string `json:"gatewayId,omitempty"`
			BaseURL         string `json:"baseUrl"`
			APIKey          string `json:"apiKey,omitempty"`
			IncludeMetadata bool   `json:"includeMetadata,omitempty"`
		}
		if !h.json(w, r, &legacy) {
			return
		}
		input = llmgateway.DiscoverModelsRequest{GatewayID: legacy.GatewayID, CatalogType: legacy.CatalogType, BaseURL: legacy.BaseURL, APIKey: legacy.APIKey, IncludeMetadata: legacy.IncludeMetadata}
	}
	var value []llmgateway.DiscoveredModel
	var err error
	if embedding {
		value, err = h.config.LLMGateways.DiscoverEmbeddingModels(r.Context(), input)
	} else {
		value, err = h.config.LLMGateways.DiscoverModels(r.Context(), input)
	}
	if err != nil {
		h.gatewayFailure(w, r, err)
		return
	}
	if input.IncludeMetadata && !embedding {
		response.List(w, r, http.StatusOK, value, len(value))
		return
	}
	ids := make([]string, 0, len(value))
	for _, model := range value {
		ids = append(ids, model.ModelID)
	}
	response.List(w, r, http.StatusOK, ids, len(ids))
}

func (h *Handler) platformCredentialInput(w http.ResponseWriter, r *http.Request, embedding bool) (llmgateway.SetPlatformCredentialRequest, bool) {
	var input llmgateway.SetPlatformCredentialRequest
	if embedding {
		ok := h.json(w, r, &input)
		return input, ok
	}
	var legacy struct {
		GatewayID        string `json:"gatewayId"`
		APIKey           string `json:"apiKey"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}
	if !h.json(w, r, &legacy) {
		return input, false
	}
	return llmgateway.SetPlatformCredentialRequest{GatewayID: legacy.GatewayID, APIKey: legacy.APIKey, ExpectedRevision: legacy.ExpectedRevision}, true
}
