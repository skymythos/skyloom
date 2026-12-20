package workspaceagent

import (
	"context"
	"errors"
	"fmt"
	"slices"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// ErrPersonalCredentialUnavailable 要求用户配置个人 Key；不能用平台凭据继续执行。
var ErrPersonalCredentialUnavailable = errors.New("personal model credential unavailable")

type personalModelSource interface {
	DefaultModelReference(context.Context) (llmgateway.ModelRef, error)
	ResolveForUser(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error)
	ResolveUserCredential(context.Context, string, string, uint64) (string, error)
}

type personalWorkspaceModelSource interface {
	ResolveUserWorkspaceCredential(context.Context, string, string, string, uint64) (string, error)
}

// PersonalModelResolver 将员工执行入口固定到个人凭据，拒绝历史平台快照。
type PersonalModelResolver struct{ *PlatformModelResolver }

func (r *PlatformModelResolver) Personal() PersonalModelResolver {
	return PersonalModelResolver{r}
}

// ForConversation 按会话用途选择凭据边界，运行位置不改变凭据归属。
func (r *PlatformModelResolver) ForConversation(kind ConversationType) ModelResolver {
	if kind == ConversationTypeAssistantChat {
		return r
	}
	return r.Personal()
}

func (a *Application) executionModels(kind ConversationType) ModelResolver {
	if scopes, ok := a.models.(interface {
		ForConversation(ConversationType) ModelResolver
	}); ok {
		return scopes.ForConversation(kind)
	}
	return a.models
}

func (r PersonalModelResolver) Lock(ctx context.Context) (ModelLock, error) {
	return r.LockPersonal(ctx, "")
}

func (r PersonalModelResolver) Resolve(ctx context.Context, lock ModelLock) (modelconfig.FrozenModel, error) {
	return r.ResolvePersonal(ctx, lock)
}

// LockPersonal 沿用平台目录的默认模型选择，但仅冻结当前用户自己的密钥。
// 平台 Key 是否存在不影响这个操作；缺少个人 Key 返回可配置的拒绝原因。
func (r *PlatformModelResolver) LockPersonal(ctx context.Context, runtimeID string) (ModelLock, error) {
	source, ok := r.models.(personalModelSource)
	if !ok {
		return ModelLock{}, ErrCapabilityUnavailable
	}
	selection, err := source.DefaultModelReference(ctx)
	if err != nil {
		return ModelLock{}, err
	}
	return r.lockPersonalModel(ctx, ModelRef{GatewayID: selection.GatewayID, Model: selection.Model}, runtimeID)
}

// LockModelForProtocol 续聊同一模型时只保留原生会话协议，仍读取当前模型和个人凭据。
// 当前目录不再声明该协议、CLI 不兼容或容量不足时拒绝，不能复用旧凭据绕过校验。
func (r *PlatformModelResolver) LockModelForProtocol(ctx context.Context, reference ModelRef, runtimeID string, protocol runnerv1.ModelProtocol) (ModelLock, error) {
	if !protocol.Valid() {
		return ModelLock{}, ErrInvalid
	}
	return r.lockPersonalModelForProtocol(ctx, reference, runtimeID, protocol)
}

func (r *PlatformModelResolver) lockPersonalModel(ctx context.Context, reference ModelRef, runtimeID string) (ModelLock, error) {
	return r.lockPersonalModelForProtocol(ctx, reference, runtimeID, "")
}

func (r *PlatformModelResolver) lockPersonalModelForProtocol(ctx context.Context, reference ModelRef, runtimeID string, protocol runnerv1.ModelProtocol) (ModelLock, error) {
	p, ok := identity.PrincipalFromContext(ctx)
	if !ok || p.SubjectID == "" {
		return ModelLock{}, ErrForbidden
	}
	source, ok := r.models.(personalModelSource)
	if !ok {
		return ModelLock{}, ErrCapabilityUnavailable
	}
	resolved, err := source.ResolveForUser(ctx, p.SubjectID, llmgateway.ModelRef{GatewayID: reference.GatewayID, Model: reference.Model})
	if err != nil {
		return ModelLock{}, personalModelError(err)
	}
	if protocol != "" {
		if _, compatible := llmgateway.SelectCLIProtocol(resolved.SupportedProtocols, []string{string(protocol)}); compatible {
			resolved.SupportedProtocols = []runnerv1.ModelProtocol{protocol}
		} else if !agentruntime.SupportsCrossProtocolHandoff(runtimeID) {
			return ModelLock{}, ErrInvalid
		}
	}
	var lock ModelLock
	if runtimeID == "" {
		lock, err = modelLock(resolved, nil)
	} else {
		lock, err = modelLockForRuntime(resolved, nil, runtimeID)
	}
	if err != nil {
		return ModelLock{}, err
	}
	return applyPersonalCredentialScope(ctx, p.SubjectID, resolved, lock)
}

func applyPersonalCredentialScope(ctx context.Context, userID string, resolved llmgateway.ResolvedModel, lock ModelLock) (ModelLock, error) {
	lock.CredentialUserID = userID
	if resolved.CredentialSource == llmgateway.CredentialSourceWorkspace {
		workspaceID := llmgateway.WorkspaceModelScopeFromContext(ctx)
		if workspaceID == "" {
			return ModelLock{}, ErrPersonalCredentialUnavailable
		}
		lock.CredentialWorkspaceID = workspaceID
	}
	return lock, nil
}

// ResolvePersonal 仅解析标有所属用户的个人执行快照。
// 历史平台快照、其他用户快照、已撤销授权均拒绝；不改用当前版本或其他来源。
func (r *PlatformModelResolver) ResolvePersonal(ctx context.Context, lock ModelLock) (modelconfig.FrozenModel, error) {
	if lock.CredentialUserID == "" {
		return modelconfig.FrozenModel{}, ErrPersonalCredentialUnavailable
	}
	// 群内成员共用模型目录，但不能解析另一成员的冻结凭据；在读取密钥前绑定真人身份。
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" || principal.SubjectID != lock.CredentialUserID {
		return modelconfig.FrozenModel{}, llmgateway.ErrForbidden
	}
	var err error
	lock, err = r.restorePersonalModelEndpoint(ctx, lock)
	if err != nil {
		return modelconfig.FrozenModel{}, err
	}
	if !validModelLock(lock) {
		return modelconfig.FrozenModel{}, ErrInvalid
	}
	secret, err := r.resolvePersonalSecret(ctx, lock)
	if err != nil {
		return modelconfig.FrozenModel{}, err
	}
	return modelconfig.FrozenModel{Protocol: lock.Protocol, BaseURL: lock.BaseURL, APIKey: secret, Model: lock.ModelID, Capabilities: modelv1.Capabilities{ContextWindowTokens: lock.ContextWindowTokens, MaxOutputTokens: lock.MaxOutputTokens, InputModalities: slices.Clone(lock.InputModalities)}, Pricing: lock.Pricing}, nil
}

func (r *PlatformModelResolver) resolvePersonalSecret(ctx context.Context, lock ModelLock) (string, error) {
	if lock.CredentialWorkspaceID != "" {
		workspaceSource, ok := r.models.(personalWorkspaceModelSource)
		if !ok {
			return "", ErrCapabilityUnavailable
		}
		secret, err := workspaceSource.ResolveUserWorkspaceCredential(ctx, lock.CredentialUserID, lock.CredentialWorkspaceID, lock.GatewayID, lock.CredentialRevision)
		if err != nil {
			return "", personalModelError(err)
		}
		return secret, nil
	}
	source, ok := r.models.(personalModelSource)
	if !ok {
		return "", ErrCapabilityUnavailable
	}
	secret, err := source.ResolveUserCredential(ctx, lock.CredentialUserID, lock.GatewayID, lock.CredentialRevision)
	if err != nil {
		return "", personalModelError(err)
	}
	return secret, nil
}

func personalModelError(err error) error {
	if errors.Is(err, llmgateway.ErrSecretUnavailable) {
		return fmt.Errorf("%w: %w", ErrPersonalCredentialUnavailable, err)
	}
	return err
}

// ValidateCatalogModel 只检查资产推荐的模型和协议，不要求发布者的个人 Key 或平台 Key。
// 真正执行时由 LockModel 检查执行用户凭据。
func (r *PlatformModelResolver) ValidateCatalogModel(ctx context.Context, reference ModelRef, runtimeID string) error {
	catalog, ok := r.models.(platformSelectableModels)
	if !ok {
		return ErrCapabilityUnavailable
	}
	gateways, err := catalog.ListAvailable(ctx)
	if err != nil {
		return err
	}
	for _, gateway := range gateways {
		if gateway.ID != reference.GatewayID {
			continue
		}
		if _, ok := gateway.Models[reference.Model]; !ok {
			break
		}
		resolved := catalogModel(gateway, reference.Model)
		if runtimeID == "" {
			var supported bool
			runtimeID, supported = llmgateway.SelectAgentRuntime(resolved.SupportedProtocols, resolved.ContextWindowTokens, resolved.MaxOutputTokens)
			if !supported {
				return ErrModelRuntimeUnavailable
			}
			_, err = modelLockForRuntime(resolved, nil, runtimeID)
		} else {
			_, err = modelLockForRuntime(resolved, nil, runtimeID)
		}
		return err
	}
	return ErrNotFound
}

func catalogModel(gateway llmgateway.AvailableGateway, name string) llmgateway.ResolvedModel {
	model := gateway.Models[name]
	return llmgateway.ResolvedModel{GatewayID: gateway.ID, GatewayRevision: gateway.Revision, Model: name, ModelID: model.ModelID, ProviderID: model.ProviderID, PreferredRuntimeID: model.PreferredRuntimeID, DefaultRuntimeID: model.DefaultRuntimeID, ContextWindowTokens: model.ContextWindowTokens, MaxOutputTokens: model.MaxOutputTokens, InputModalities: slices.Clone(model.InputModalities), Protocol: model.Protocol, SupportedProtocols: model.SupportedProtocols}
}
