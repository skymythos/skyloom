package llmgateway

import (
	"context"
	"errors"
	"sort"
	"strings"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// WorkspaceModel 是 Fusion Agents 可以使用的一个模型：网关中配置了平台密钥。
// Key 是节点 Model 字段的值，格式是 <网关 ID>::<模型逻辑名>。它不含端点和密钥。
type WorkspaceModel struct {
	Key          string `json:"key"`
	ModelID      string `json:"modelId"`
	PricingKnown bool   `json:"pricingKnown"`
}

// ResolveWorkspaceModelAt 按准入时冻结的来源和版本解析模型凭据。它只供内部的派发和恢复使用。
//
// 新运行使用 platform；历史 workspace 绑定仍按原来源恢复，不切换计费凭据。
// 版本不存在、来源当前已删除或解密失败时返回 ErrSecretUnavailable。
// 它不改用其他版本或其他来源，所以计费来源不会静默变化。
// 网关或模型不存在时返回 ErrNotFound。
func (r *Registry) ResolveWorkspaceModelAt(ctx context.Context, workspaceID string, reference ModelRef, source CredentialSource, credentialRevision uint64) (ResolvedModel, error) {
	if err := r.authorizeWorkspaceCredentials(ctx, workspaceID); err != nil {
		return ResolvedModel{}, err
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if !validWorkspaceID(workspaceID) || !idPattern.MatchString(reference.GatewayID) || !modelNamePattern.MatchString(reference.Model) || credentialRevision == 0 {
		return ResolvedModel{}, ErrInvalid
	}
	gateway, err := r.getEnabledGateway(ctx, reference.GatewayID, GatewayKindLLM)
	if err != nil {
		return ResolvedModel{}, err
	}
	model, ok := gateway.Models[reference.Model]
	if !ok {
		return ResolvedModel{}, ErrNotFound
	}
	if source == CredentialSourceUnknown {
		return ResolvedModel{}, ErrInvalid
	}
	if source == CredentialSourcePlatform {
		head, err := r.repository.GetPlatformCredential(ctx, gateway.ID, 0)
		if err = unavailableUnlessConfigured(err, head.Configured); err != nil {
			return ResolvedModel{}, err
		}
		return r.ResolvePlatformModel(ctx, reference, credentialRevision)
	}
	if source != CredentialSourceWorkspace {
		return ResolvedModel{}, ErrSecretUnavailable
	}
	secret, err := r.workspaceSecretAt(ctx, workspaceID, gateway.ID, credentialRevision)
	if err != nil {
		return ResolvedModel{}, err
	}
	return resolvedModel(gateway, model, reference.Model, credentialRevision, source, secret), nil
}

// workspaceSecretAt 解密工作区密钥的一个版本。工作区当前已经删除密钥时，旧版本也不可用。
func (r *Registry) workspaceSecretAt(ctx context.Context, workspaceID, gatewayID string, revision uint64) (string, error) {
	head, err := r.repository.GetWorkspaceCredential(ctx, workspaceID, gatewayID, 0)
	if err = unavailableUnlessConfigured(err, head.Configured); err != nil {
		return "", err
	}
	credential, err := r.repository.GetWorkspaceCredential(ctx, workspaceID, gatewayID, revision)
	if err = unavailableUnlessConfigured(err, credential.Configured); err != nil {
		return "", err
	}
	return r.decryptWorkspaceCredential(ctx, credential)
}

// unavailableUnlessConfigured 把“没有记录”和“记录未配置”都变为 ErrSecretUnavailable，其他错误原样返回。
func unavailableUnlessConfigured(err error, configured bool) error {
	if errors.Is(err, ErrNotFound) || err == nil && !configured {
		return ErrSecretUnavailable
	}
	return err
}

// ListWorkspaceModels 返回配置了平台密钥的模型，按 Key 排序。
// 工作区和个人密钥不增加可用模型；调用方负责工作区读权限检查。
func (r *Registry) ListWorkspaceModels(ctx context.Context, workspaceID string) ([]WorkspaceModel, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if !validWorkspaceID(workspaceID) {
		return nil, ErrInvalid
	}
	configured, err := r.configuredGateways(ctx)
	if err != nil {
		return nil, err
	}
	gateways, err := r.repository.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	models := []WorkspaceModel{}
	for _, gateway := range gateways {
		if gateway.Kind != GatewayKindLLM || !gatewayEnabled(gateway) || !configured[gateway.ID] {
			continue
		}
		for name, model := range gateway.Models {
			models = append(models, WorkspaceModel{Key: automation.ModelKey(gateway.ID, name), ModelID: model.ModelID, PricingKnown: model.Pricing.Available()})
		}
	}
	sort.Slice(models, func(i, j int) bool { return models[i].Key < models[j].Key })
	return models, nil
}

// configuredGateways 返回当前配置了平台密钥的网关 ID。
func (r *Registry) configuredGateways(ctx context.Context) (map[string]bool, error) {
	platform, err := r.repository.ListPlatformCredentials(ctx)
	if err != nil {
		return nil, err
	}
	configured := map[string]bool{}
	for _, credential := range platform {
		configured[credential.GatewayID] = configured[credential.GatewayID] || credential.Configured
	}
	return configured, nil
}
