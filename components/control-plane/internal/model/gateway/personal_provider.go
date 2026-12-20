package llmgateway

import (
	"context"
	"errors"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type personalProvider struct {
	id, name, baseURL, provider, model string
	contextWindow, maxOutput           int
	protocols                          []runnerv1.ModelProtocol
}

// 官方地址、模型和协议只来自此目录。持久化网关只是凭据的外键和端点绑定。
var personalProviders = [...]personalProvider{
	{
		id: "personal-openai", name: "OpenAI", baseURL: "https://api.openai.com",
		provider: "openai", model: "gpt-5.4", contextWindow: 1050000, maxOutput: 128000,
		protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions},
	},
	{
		id: "personal-claude", name: "Claude", baseURL: "https://api.anthropic.com",
		provider: "anthropic", model: "claude-sonnet-5-5", contextWindow: 1000000, maxOutput: 128000,
		protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages},
	},
	{
		id: "personal-qwen", name: "Qwen (Singapore)", baseURL: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1",
		provider: "qwen", model: "qwen-plus", contextWindow: 1000000, maxOutput: 32768,
		protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions},
	},
	{
		id: "personal-qwen-beijing", name: "Qwen (Beijing)", baseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
		provider: "qwen", model: "qwen-plus", contextWindow: 1000000, maxOutput: 32768,
		protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions},
	},
	{
		id: "personal-deepseek", name: "DeepSeek", baseURL: "https://api.deepseek.com",
		provider: "deepseek", model: "deepseek-v4-flash", contextWindow: 1000000, maxOutput: 384000,
		protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions},
	},
}

func lookupPersonalProvider(id string) (personalProvider, bool) {
	for _, provider := range personalProviders {
		if provider.id == id {
			return provider, true
		}
	}
	return personalProvider{}, false
}

// IsPersonalProviderGateway 判断该 ID 是否保留给固定的官方厂商网关。
func IsPersonalProviderGateway(id string) bool {
	_, ok := lookupPersonalProvider(id)
	return ok
}

type personalProviderScope struct{}

// WithPersonalProviderModels 仅由已完成准入的个人 SkyBot 新执行入口设置，
// 同时用 WithWorkspaceModelScope 传递已获准的工作区。恢复冻结凭据时沿用原绑定。
func WithPersonalProviderModels(ctx context.Context) context.Context {
	return context.WithValue(ctx, personalProviderScope{}, true)
}

func (p personalProvider) gateway() Gateway {
	return Gateway{
		ID: p.id, Kind: GatewayKindPersonalProvider, Source: GatewaySourceBuiltin,
		Name: p.name, BaseURL: p.baseURL, Revision: 1,
		Protocols: append([]runnerv1.ModelProtocol(nil), p.protocols...),
		Models: map[string]Model{p.model: {
			ProviderID: p.provider, ModelID: p.model,
			Protocol: p.protocols[0], SupportedProtocols: append([]runnerv1.ModelProtocol(nil), p.protocols...),
			ContextWindowTokens: p.contextWindow, MaxOutputTokens: p.maxOutput,
		}},
	}
}

func (p personalProvider) trustedGateway(stored Gateway) (Gateway, error) {
	canonical := p.gateway()
	if stored.ID != canonical.ID || stored.Kind != canonical.Kind || stored.Source != canonical.Source ||
		stored.Revision != canonical.Revision || !gatewayEnabled(stored) || stored.BaseURL != canonical.BaseURL ||
		gatewayBinding(stored) != gatewayBinding(canonical) {
		return Gateway{}, ErrNotFound
	}
	return canonical, nil
}

func validatePersonalProviderGatewayWrite(value Gateway, expected uint64) error {
	if value.Kind != GatewayKindPersonalProvider {
		return nil
	}
	if expected != 0 {
		return ErrInvalid
	}
	return validateGateway(value)
}

func (p personalProvider) storedGateway(ctx context.Context, repository Repository) (Gateway, error) {
	stored, err := repository.GetGateway(ctx, p.id)
	if err != nil {
		return Gateway{}, err
	}
	return p.trustedGateway(stored)
}

// getOrCreatePersonalProviderGateway 只在首次保存时补足外键。冲突后重新校验，
// 允许并发用户共用同一官方行，并保护旧环境中同 ID 的其他类型行。
func (r *Registry) getOrCreatePersonalProviderGateway(ctx context.Context, p personalProvider) (Gateway, error) {
	stored, err := r.repository.GetGateway(ctx, p.id)
	if err == nil {
		return p.trustedGateway(stored)
	}
	if !errors.Is(err, ErrNotFound) {
		return Gateway{}, err
	}
	stored, err = r.repository.SaveGateway(ctx, p.gateway(), 0)
	if errors.Is(err, ErrRevisionConflict) {
		return p.storedGateway(ctx, r.repository)
	}
	if err != nil {
		return Gateway{}, err
	}
	return p.trustedGateway(stored)
}

func (r *Registry) getPersonalProviderGateway(ctx context.Context, id string) (Gateway, error) {
	provider, ok := lookupPersonalProvider(id)
	if !ok {
		return Gateway{}, ErrNotFound
	}
	return provider.storedGateway(ctx, r.repository)
}

// PersonalProviderGateway 返回冻结端点恢复所用的固定元数据。密钥归属和撤销
// 仍由 ResolveUserCredential 校验。
func (r *Registry) PersonalProviderGateway(ctx context.Context, gatewayID string) (AvailableGateway, error) {
	value, err := r.getPersonalProviderGateway(ctx, gatewayID)
	if err != nil {
		return AvailableGateway{}, err
	}
	return availableGateway(value), nil
}

// ListPersonalProviderGateways 返回当前用户已配置且当前工作区允许的新执行目录。
func (r *Registry) ListPersonalProviderGateways(ctx context.Context, workspaceID string) ([]AvailableGateway, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if !validWorkspaceID(workspaceID) {
		return nil, ErrInvalid
	}
	ctx = WithWorkspaceModelScope(ctx, workspaceID)
	userID, err := r.personalProviderUser(ctx)
	if err != nil {
		return nil, err
	}
	credentials, err := r.repository.ListCredentials(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := []AvailableGateway{}
	for _, credential := range credentials {
		value, err := r.personalProviderCatalogEntry(ctx, workspaceID, credential)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, availableGateway(value))
	}
	return out, nil
}

func (r *Registry) personalProviderCatalogEntry(ctx context.Context, workspaceID string, credential encryptedCredential) (Gateway, error) {
	provider, ok := lookupPersonalProvider(credential.GatewayID)
	if !ok || !credential.Configured {
		return Gateway{}, ErrNotFound
	}
	reference := ModelRef{GatewayID: provider.id, Model: provider.model}
	if r.authorizeNewWorkspaceModel(ctx, workspaceID, reference) != nil {
		return Gateway{}, ErrNotFound
	}
	value, err := provider.storedGateway(ctx, r.repository)
	if err != nil {
		return Gateway{}, err
	}
	if !bindingMatches(value, credential.Ciphertext) {
		return Gateway{}, ErrNotFound
	}
	return value, nil
}

func (r *Registry) personalProviderUser(ctx context.Context) (string, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" || principal.IsService() ||
		(principal.Status != "" && principal.Status != identity.UserActive) {
		return "", ErrForbidden
	}
	workspaceID, _ := ctx.Value(workspaceModelScope{}).(string)
	if workspaceID != "" && !principal.CanAccessWorkspace(workspaceID) {
		return "", ErrForbidden
	}
	if err := r.authorizePersonalCredentials(ctx, principal.SubjectID); err != nil {
		return "", err
	}
	return principal.SubjectID, nil
}
