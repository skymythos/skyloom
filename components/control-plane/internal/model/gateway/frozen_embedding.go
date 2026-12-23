package llmgateway

import "context"

// ResolveFrozenPlatformEmbeddingAt 仅供可信服务解析已持久化的模型快照，不重新读取可变目录项。
// ModelID、维度和凭据版本必须完整；模型地址仍须属于当前 Gateway 的受信任端点，撤销继续生效。
func (r *Registry) ResolveFrozenPlatformEmbeddingAt(ctx context.Context, reference ModelRef, frozen Model, revision uint64) (ResolvedEmbedding, error) {
	if !validFrozenEmbedding(reference, frozen, revision) {
		return ResolvedEmbedding{}, ErrInvalid
	}
	gateway, err := r.getGatewayKind(ctx, reference.GatewayID, GatewayKindEmbedding)
	if err != nil {
		return ResolvedEmbedding{}, err
	}
	if err = r.requireBuiltinEmbeddingConfigured(gateway); err != nil {
		return ResolvedEmbedding{}, err
	}
	if !trustedFrozenEmbeddingEndpoint(gateway, frozen.BaseURL) {
		return ResolvedEmbedding{}, ErrSecretUnavailable
	}
	return r.resolvePlatformEmbeddingSnapshot(ctx, gateway, reference.Model, frozen, revision)
}

func validFrozenEmbedding(reference ModelRef, frozen Model, revision uint64) bool {
	if !idPattern.MatchString(reference.GatewayID) || !modelIDPattern.MatchString(reference.Model) {
		return false
	}
	return revision > 0 && frozen.ModelID == reference.Model && frozen.EmbeddingDimension > 0
}

func trustedFrozenEmbeddingEndpoint(gateway Gateway, baseURL string) bool {
	// 旧绑定没有地址字段，沿用该 Gateway 主地址；新绑定显式冻结实际模型地址。
	if baseURL == "" {
		return true
	}
	if validateBaseURL(baseURL) != nil {
		return false
	}
	if sameEmbeddingURL(baseURL, gateway.BaseURL) {
		return true
	}
	for _, model := range gateway.Models {
		if model.BaseURL != "" && sameEmbeddingURL(baseURL, model.BaseURL) {
			return true
		}
	}
	return false
}
