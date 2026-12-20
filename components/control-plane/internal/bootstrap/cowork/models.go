package cowork

import (
	"context"
	"errors"
	"slices"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// Models 把平台 LLM 网关接到编排服务：准入时冻结模型绑定，派发和恢复时按冻结版本
// 解析凭据，并为编辑页列出配置了平台 Key 的模型。新运行统一使用平台凭据，
// 历史运行保持原冻结来源。
type Models struct {
	Registry *llmgateway.Registry
}

var (
	_ agentsservice.ModelCredentials = Models{}
	_ agentsservice.ModelCatalog     = Models{}
)

// Bind 按当前生效的平台密钥版本冻结一个模型。返回值不含密钥。
func (m Models) Bind(ctx context.Context, workspaceID, ref, runtimeID string) (automation.ModelBinding, error) {
	gatewayID, model, err := automation.ParseModelKey(ref)
	if err != nil {
		return automation.ModelBinding{}, agentsservice.ErrModelBindingChanged
	}
	resolved, err := m.Registry.ResolveWorkspaceModel(ctx, workspaceID, llmgateway.ModelRef{GatewayID: gatewayID, Model: model})
	if err != nil {
		return automation.ModelBinding{}, modelLookupError(err)
	}
	resolved, err = modelForRuntime(resolved, runtimeID)
	if err != nil {
		return automation.ModelBinding{}, err
	}
	return modelBinding(ref, runtimeID, resolved), nil
}

// Resolve 按绑定冻结的来源和版本解析凭据。身份字段取自当前网关，端点按当前协议生成。
func (m Models) Resolve(ctx context.Context, workspaceID string, binding automation.ModelBinding) (automation.ModelCredential, error) {
	reference := llmgateway.ModelRef{GatewayID: binding.GatewayID, Model: binding.Model}
	resolved, err := m.Registry.ResolveWorkspaceModelAt(ctx, workspaceID, reference, llmgateway.CredentialSource(binding.CredentialSource), binding.CredentialRevision)
	if err != nil {
		return automation.ModelCredential{}, modelLookupError(err)
	}
	if binding.RuntimeID != "" && !agentruntime.Supports(binding.RuntimeID, binding.Protocol) {
		return automation.ModelCredential{}, agentsservice.ErrModelBindingChanged
	}
	resolved, err = modelForProtocols(resolved, []string{binding.Protocol})
	if err != nil {
		return automation.ModelCredential{}, err
	}
	return automation.ModelCredential{ModelBinding: modelBinding(binding.Ref, binding.RuntimeID, resolved), BaseURL: resolved.BaseURL, Secret: automation.Secret(resolved.Secret)}, nil
}

func modelForRuntime(resolved llmgateway.ResolvedModel, runtimeID string) (llmgateway.ResolvedModel, error) {
	if runtimeID == "" {
		return resolved, nil
	}
	descriptor, ok := agentruntime.Lookup(runtimeID)
	if !ok {
		return llmgateway.ResolvedModel{}, agentsservice.ErrModelBindingChanged
	}
	return modelForProtocols(resolved, descriptor.ModelProtocols)
}

func modelForProtocols(resolved llmgateway.ResolvedModel, protocols []string) (llmgateway.ResolvedModel, error) {
	protocol, ok := llmgateway.SelectCLIProtocol(resolved.SupportedProtocols, protocols)
	if !ok {
		return llmgateway.ResolvedModel{}, agentsservice.ErrModelBindingChanged
	}
	resolved.Protocol = protocol
	resolved.BaseURL = llmgateway.RuntimeBaseURL(resolved.RawBaseURL, protocol)
	return resolved, nil
}

// ListWorkspaceModels 列出平台网关中这个工作区可以使用的模型。
func (m Models) ListWorkspaceModels(ctx context.Context, workspaceID string) ([]agentsservice.WorkerModel, error) {
	models, err := m.Registry.ListWorkspaceModels(ctx, workspaceID)
	if errors.Is(err, llmgateway.ErrInvalid) {
		return nil, agentsservice.ErrInvalid
	}
	if err != nil {
		return nil, agentsservice.ErrUnavailable
	}
	values := make([]agentsservice.WorkerModel, 0, len(models))
	for _, model := range models {
		values = append(values, agentsservice.WorkerModel{Key: model.Key, ModelID: model.ModelID, PricingKnown: model.PricingKnown})
	}
	return values, nil
}

// modelLookupError 把网关错误变为编排服务的错误：模型不存在表示绑定变化，凭据不可用
// 或输入无效表示凭据不可用，其他错误表示依赖暂时不可用。
func modelLookupError(err error) error {
	switch {
	case errors.Is(err, llmgateway.ErrNotFound):
		return agentsservice.ErrModelBindingChanged
	case errors.Is(err, llmgateway.ErrSecretUnavailable), errors.Is(err, llmgateway.ErrInvalid), errors.Is(err, llmgateway.ErrForbidden):
		return agentsservice.ErrModelCredential
	}
	return err
}

// modelBinding 把网关的解析结果变为不含端点和密钥的绑定。
func modelBinding(ref, runtimeID string, resolved llmgateway.ResolvedModel) automation.ModelBinding {
	pricing := resolved.Pricing
	return automation.ModelBinding{
		Ref: ref, RuntimeID: runtimeID, GatewayID: resolved.GatewayID, Model: resolved.Model, ModelID: resolved.ModelID, ProviderID: resolved.ProviderID,
		Protocol:        string(resolved.Protocol),
		Capabilities:    modelv1.Capabilities{ContextWindowTokens: resolved.ContextWindowTokens, MaxOutputTokens: resolved.MaxOutputTokens, InputModalities: slices.Clone(resolved.InputModalities)},
		Pricing:         automation.PricingSnapshot{ReleaseID: pricing.ReleaseID, Currency: pricing.Currency, Unit: pricing.Unit, Prices: pricingRates(pricing.Prices)},
		GatewayRevision: resolved.GatewayRevision, CredentialRevision: resolved.CredentialRevision, CredentialSource: string(resolved.CredentialSource),
	}
}

// pricingRates 把网关的单价转换为合约的单价，包括可选的长上下文档。
func pricingRates(p llmcost.Prices) automation.PricingRates {
	rates := automation.PricingRates{Input: p.Input, Output: p.Output, Reasoning: p.Reasoning, CacheRead: p.CacheRead, CacheWrite: p.CacheWrite}
	if l := p.LongContext; l != nil {
		rates.LongContext = &automation.LongContextRates{ThresholdTokens: l.ThresholdTokens, Input: l.Input, Output: l.Output, Reasoning: l.Reasoning, CacheRead: l.CacheRead, CacheWrite: l.CacheWrite}
	}
	return rates
}
