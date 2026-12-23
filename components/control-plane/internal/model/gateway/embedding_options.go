package llmgateway

import (
	"context"
	"fmt"
	"sort"
)

type EmbeddingOptionModel struct {
	ModelID            string `json:"modelId"`
	EmbeddingDimension int    `json:"embeddingDimension"`
}
type BuiltinEmbeddingOption struct {
	Available         bool                   `json:"available"`
	GatewayID         string                 `json:"gatewayId,omitempty"`
	Models            []EmbeddingOptionModel `json:"models"`
	UnavailableReason string                 `json:"unavailableReason,omitempty"`
}
type CustomEmbeddingOption struct {
	GatewayID string `json:"gatewayId,omitempty"`
}
type EmbeddingGatewayOptions struct {
	Builtin BuiltinEmbeddingOption `json:"builtin"`
	Custom  CustomEmbeddingOption  `json:"custom"`
}

// EmbeddingOptions 只暴露部署合同，不泄露服务地址或凭据，也不代表实时健康。
func (r *Registry) EmbeddingOptions(ctx context.Context) (EmbeddingGatewayOptions, error) {
	result := EmbeddingGatewayOptions{Builtin: BuiltinEmbeddingOption{Models: []EmbeddingOptionModel{}, UnavailableReason: "not_configured"}}
	if err := requireAdmin(ctx); err != nil {
		return result, err
	}
	gateways, err := r.repository.ListGateways(ctx)
	if err != nil {
		return result, err
	}
	result.Custom.GatewayID = customEmbeddingCandidate(gateways)
	r.builtinMu.RLock()
	baseURL := r.builtinBaseURL
	r.builtinMu.RUnlock()
	for _, gateway := range gateways {
		if gateway.Kind != GatewayKindEmbedding || gateway.Source != GatewaySourceBuiltin {
			continue
		}
		result.Builtin.GatewayID = gateway.ID
		if baseURL == "" || gateway.BaseURL != baseURL {
			continue
		}
		result.Builtin.UnavailableReason = "credential_unavailable"
		if _, _, _, err = r.platformEmbeddingAuth(ctx, gateway, 0); err != nil {
			continue
		}
		for _, model := range gateway.Models {
			result.Builtin.Models = append(result.Builtin.Models, EmbeddingOptionModel{ModelID: model.ModelID, EmbeddingDimension: model.EmbeddingDimension})
		}
		sort.Slice(result.Builtin.Models, func(i, j int) bool { return result.Builtin.Models[i].ModelID < result.Builtin.Models[j].ModelID })
		result.Builtin.Available = true
		result.Builtin.UnavailableReason = ""
	}
	return result, nil
}
func customEmbeddingCandidate(gateways []Gateway) string {
	used := map[string]bool{}
	for _, gateway := range gateways {
		if gateway.Kind == GatewayKindEmbedding && gateway.Source == GatewaySourceCustom {
			return gateway.ID
		}
		used[gateway.ID] = true
	}
	id := "custom-embedding"
	for suffix := 1; used[id]; suffix++ {
		id = fmt.Sprintf("custom-embedding-%d", suffix)
	}
	return id
}
