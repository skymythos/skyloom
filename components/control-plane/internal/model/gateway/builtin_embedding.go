package llmgateway

import (
	"context"
	"fmt"
	"strings"
)

const (
	builtinEmbeddingGatewayID = "builtin-embedding"
	builtinEmbeddingModelID   = "BAAI/bge-m3"
	builtinEmbeddingDimension = 1024
)

// BuiltinEmbeddingConfig 是可选内置 Embedding 运行时的部署输入。它不属于
// 管理员配置写入，因此可在首个 Organization 和平台管理员尚不存在时运行。
type BuiltinEmbeddingConfig struct {
	BaseURL string
	APIKey  string
}

// builtinEmbeddingBootstrapper 故意比 Repository 更窄。生产环境只由
// PostgresRepository 实现；测试替身可实现它而不把部署初始化扩大为通用写接口。
type builtinEmbeddingBootstrapper interface {
	BootstrapBuiltinEmbedding(context.Context, Gateway, encryptedPlatformCredential) (bool, error)
}

// BootstrapBuiltinEmbedding 确保部署管理的独立来源；仅精确匹配部署合同的历史种子可认领。
func (r *Registry) BootstrapBuiltinEmbedding(ctx context.Context, config BuiltinEmbeddingConfig) (bool, error) {
	baseURL := strings.TrimSpace(config.BaseURL)
	if baseURL == "" && config.APIKey == "" {
		return false, nil
	}
	if baseURL == "" || baseURL != config.BaseURL || strings.TrimSpace(config.APIKey) != config.APIKey || config.APIKey == "" || len(config.APIKey) > 16<<10 {
		return false, ErrInvalid
	}

	gateway, err := normalizeGateway(Gateway{
		ID:      builtinEmbeddingGatewayID,
		Kind:    GatewayKindEmbedding,
		Name:    "内置 Embedding",
		Source:  GatewaySourceBuiltin,
		BaseURL: baseURL,
		Models: map[string]Model{
			builtinEmbeddingModelID: {
				ProviderID:         "builtin",
				ModelID:            builtinEmbeddingModelID,
				EmbeddingDimension: builtinEmbeddingDimension,
			},
		},
	})
	if err != nil {
		return false, err
	}
	if err = validateGateway(gateway); err != nil {
		return false, err
	}

	existing, err := r.builtinEmbeddingInventory(ctx)
	if err != nil {
		return false, err
	}
	gateway.ID = selectBuiltinEmbeddingID(existing, gateway)
	r.builtinMu.Lock()
	r.builtinBaseURL = baseURL
	r.builtinMu.Unlock()

	ciphertext, wrapped, err := r.encryptBoundGateway(ctx, gateway, config.APIKey, platformCredentialAAD(gateway.ID, 1))
	if err != nil {
		return false, err
	}

	bootstrapper, ok := r.repository.(builtinEmbeddingBootstrapper)
	if !ok {
		return false, ErrInvalid
	}
	return bootstrapper.BootstrapBuiltinEmbedding(ctx, gateway, encryptedPlatformCredential{
		GatewayID: gateway.ID, Ciphertext: ciphertext, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), Configured: true, Revision: 1, UpdatedAt: r.now().UTC(),
	})
}

func legacyBuiltinEmbedding(existing, desired Gateway) bool {
	if existing.Kind != GatewayKindEmbedding || existing.BaseURL != desired.BaseURL || len(existing.Models) != 1 {
		return false
	}
	model, ok := existing.Models[builtinEmbeddingModelID]
	return ok && model.ProviderID == "builtin" && model.ModelID == builtinEmbeddingModelID && model.EmbeddingDimension == builtinEmbeddingDimension && model.BaseURL == ""
}
func selectBuiltinEmbeddingID(existing []Gateway, desired Gateway) string {
	used := map[string]bool{}
	for _, value := range existing {
		if value.Source == GatewaySourceBuiltin || legacyBuiltinEmbedding(value, desired) {
			return value.ID
		}
		used[value.ID] = true
	}
	id := builtinEmbeddingGatewayID
	for suffix := 1; used[id]; suffix++ {
		id = fmt.Sprintf("builtin-embedding-%d", suffix)
	}
	return id
}

// ResolveBuiltinEmbedding 供可信内部记忆桥在未登记默认平台 Embedding 模型时回退使用部署内置服务。
// 例如 BootstrapBuiltinEmbedding 已启用 BAAI/bge-m3 → ResolvedEmbedding{Dimension: 1024}；未配置内置服务 → ErrNotFound。
func (r *Registry) ResolveBuiltinEmbedding(ctx context.Context) (ResolvedEmbedding, error) {
	r.builtinMu.RLock()
	baseURL := r.builtinBaseURL
	r.builtinMu.RUnlock()
	if baseURL == "" {
		return ResolvedEmbedding{}, ErrNotFound
	}
	gateways, err := r.repository.ListGateways(ctx)
	if err != nil {
		return ResolvedEmbedding{}, err
	}
	for _, gateway := range gateways {
		if gateway.Kind != GatewayKindEmbedding || gateway.Source != GatewaySourceBuiltin || gateway.BaseURL != baseURL {
			continue
		}
		for name, model := range gateway.Models {
			if model.EmbeddingDimension <= 0 {
				return ResolvedEmbedding{}, ErrNotFound
			}
			return r.resolvePlatformEmbeddingSnapshot(ctx, gateway, name, model, 0)
		}
	}
	return ResolvedEmbedding{}, ErrNotFound
}

// builtinEmbeddingInventory 连退役记录也保留 ID 占用，避免部署初始化覆盖历史来源。
func (r *Registry) builtinEmbeddingInventory(ctx context.Context) ([]Gateway, error) {
	if repository, ok := r.repository.(interface {
		ListBuiltinEmbeddingCandidates(context.Context) ([]Gateway, error)
	}); ok {
		return repository.ListBuiltinEmbeddingCandidates(ctx)
	}
	return r.repository.ListGateways(ctx)
}
