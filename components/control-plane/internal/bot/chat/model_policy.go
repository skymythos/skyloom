package workspaceagent

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type PlatformAgentModelResolver interface {
	ResolvePlatformAgentModel(context.Context) (llmgateway.ResolvedModel, error)
	ResolvePlatformCredential(context.Context, string, uint64) (string, error)
}

type platformSelectableModels interface {
	ListAvailable(context.Context) ([]llmgateway.AvailableGateway, error)
}

func (r *PlatformModelResolver) ListAvailableModels(ctx context.Context, conversationType ConversationType, runtimeID string) (AvailableModels, error) {
	if hostedInControlPlane(conversationType) {
		defaultModel, err := r.Lock(ctx)
		if err != nil {
			return AvailableModels{}, err
		}
		defaultRef := ModelRef{GatewayID: defaultModel.GatewayID, Model: defaultModel.LogicalModel}
		return AvailableModels{Models: []AvailableModel{{ModelRef: defaultRef, DisplayName: defaultModel.LogicalModel, ModelID: defaultModel.ModelID, IconBrand: r.catalogIconBrand(ctx, defaultRef)}}, DefaultModelRef: &defaultRef}, nil
	}
	if conversationType != ConversationTypeAgentSession {
		return AvailableModels{}, ErrInvalid
	}
	if _, ok := agentruntime.Lookup(runtimeID); !ok {
		return AvailableModels{}, ErrInvalid
	}
	selectable, ok := r.models.(platformSelectableModels)
	if !ok {
		return AvailableModels{}, ErrCapabilityUnavailable
	}
	gateways, err := selectable.ListAvailable(ctx)
	if err != nil {
		return AvailableModels{}, err
	}
	models := runtimeCatalogModels(gateways, runtimeID)
	result := AvailableModels{Models: models}
	if defaultModel, defaultErr := r.LockDefaultForRuntime(ctx, runtimeID); defaultErr == nil {
		defaultRef := ModelRef{GatewayID: defaultModel.GatewayID, Model: defaultModel.LogicalModel}
		for _, model := range models {
			if model.ModelRef == defaultRef {
				result.DefaultModelRef = &defaultRef
				break
			}
		}
	}
	return result, nil
}

func runtimeCatalogModels(gateways []llmgateway.AvailableGateway, runtimeID string) []AvailableModel {
	models := make([]AvailableModel, 0)
	for _, gateway := range gateways {
		for _, name := range slices.Sorted(maps.Keys(gateway.Models)) {
			resolved := catalogModel(gateway, name)
			if runtimeID == "" {
				if _, supported := llmgateway.SelectAgentRuntime(resolved.SupportedProtocols, resolved.ContextWindowTokens, resolved.MaxOutputTokens); !supported {
					continue
				}
			} else if _, lockErr := modelLockForRuntime(resolved, nil, runtimeID); lockErr != nil {
				continue
			}
			displayName := name
			if llmgateway.IsPersonalProviderGateway(gateway.ID) {
				displayName += " · " + gateway.Name
			}
			models = append(models, AvailableModel{ModelRef: ModelRef{GatewayID: gateway.ID, Model: name}, DisplayName: displayName, ModelID: resolved.ModelID, IconBrand: gateway.Models[name].IconBrand})
		}
	}
	return models
}

// ListManagedRoleModels 只列出能按模型协议自动选择 Harness 的目录模型。
func (r *PlatformModelResolver) ListManagedRoleModels(ctx context.Context) (AvailableModels, error) {
	selectable, ok := r.models.(platformSelectableModels)
	if !ok {
		return AvailableModels{}, ErrCapabilityUnavailable
	}
	gateways, err := selectable.ListAvailable(ctx)
	if err != nil {
		return AvailableModels{}, err
	}
	models := runtimeCatalogModels(gateways, "")
	result := AvailableModels{Models: models}
	if defaultModel, defaultErr := r.LockPersonal(ctx, ""); defaultErr == nil {
		defaultRef := ModelRef{GatewayID: defaultModel.GatewayID, Model: defaultModel.LogicalModel}
		for _, model := range models {
			if model.ModelRef == defaultRef {
				result.DefaultModelRef = &defaultRef
				break
			}
		}
	}
	return result, nil
}

// catalogIconBrand 仅补充固定助手的展示信息，目录读取失败不影响已锁定模型。
func (r *PlatformModelResolver) catalogIconBrand(ctx context.Context, reference ModelRef) string {
	selectable, ok := r.models.(platformSelectableModels)
	if !ok {
		return ""
	}
	gateways, err := selectable.ListAvailable(ctx)
	if err != nil {
		return ""
	}
	for _, gateway := range gateways {
		if gateway.ID == reference.GatewayID {
			return gateway.Models[reference.Model].IconBrand
		}
	}
	return ""
}

// PlatformModelResolver resolves the deployment-wide Chat Agent model and its
// platform-managed credential. Workspace identity is intentionally absent.
type PlatformModelResolver struct {
	models PlatformAgentModelResolver
}

func NewPlatformModelResolver(models PlatformAgentModelResolver) (*PlatformModelResolver, error) {
	if models == nil {
		return nil, ErrInvalid
	}
	return &PlatformModelResolver{models: models}, nil
}

func (r *PlatformModelResolver) Lock(ctx context.Context) (ModelLock, error) {
	resolved, err := r.models.ResolvePlatformAgentModel(ctx)
	return modelLock(resolved, err)
}

func (r *PlatformModelResolver) LockModel(ctx context.Context, reference ModelRef, runtimeID string) (ModelLock, error) {
	return r.lockPersonalModel(ctx, reference, runtimeID)
}

func (r *PlatformModelResolver) LockDefaultForRuntime(ctx context.Context, runtimeID string) (ModelLock, error) {
	return r.LockPersonal(ctx, runtimeID)
}

func modelLock(resolved llmgateway.ResolvedModel, err error) (ModelLock, error) {
	if err != nil {
		return ModelLock{}, fmt.Errorf("resolve platform Chat Agent model: %w", err)
	}
	protocol, supported := llmgateway.SelectAgentProtocol(resolved.SupportedProtocols)
	if !supported {
		return ModelLock{}, ErrInvalid
	}
	return ModelLock{GatewayID: resolved.GatewayID, GatewayRevision: resolved.GatewayRevision, CredentialRevision: resolved.CredentialRevision, LogicalModel: resolved.Model, ProviderID: resolved.ProviderID, ModelID: resolved.ModelID, ContextWindowTokens: resolved.ContextWindowTokens, MaxOutputTokens: resolved.MaxOutputTokens, InputModalities: slices.Clone(resolved.InputModalities), Protocol: modelconfig.ModelProtocol(protocol), BaseURL: modelRuntimeBaseURL(resolved, protocol), Pricing: resolved.Pricing}, nil
}

func modelLockForRuntime(resolved llmgateway.ResolvedModel, err error, runtimeID string) (ModelLock, error) {
	if err != nil {
		return ModelLock{}, fmt.Errorf("resolve platform Chat Agent model: %w", err)
	}
	runtime, exists := agentruntime.Lookup(runtimeID)
	if !exists {
		return ModelLock{}, ErrInvalid
	}
	if agentruntime.RequiresTokenCapacities(runtimeID) && (resolved.ContextWindowTokens <= 0 || resolved.MaxOutputTokens <= 0) {
		return ModelLock{}, ErrModelRuntimeUnavailable
	}
	adapterProtocols := make([]string, 0, len(runtime.ModelProtocols))
	for _, protocol := range runtime.ModelProtocols {
		adapterProtocols = append(adapterProtocols, string(protocol))
	}
	protocol, supported := llmgateway.SelectCLIProtocol(resolved.SupportedProtocols, adapterProtocols)
	if supported {
		return ModelLock{GatewayID: resolved.GatewayID, GatewayRevision: resolved.GatewayRevision, CredentialRevision: resolved.CredentialRevision, LogicalModel: resolved.Model, ProviderID: resolved.ProviderID, ModelID: resolved.ModelID, ContextWindowTokens: resolved.ContextWindowTokens, MaxOutputTokens: resolved.MaxOutputTokens, InputModalities: slices.Clone(resolved.InputModalities), Protocol: modelconfig.ModelProtocol(protocol), BaseURL: modelRuntimeBaseURL(resolved, protocol), Pricing: resolved.Pricing}, nil
	}
	return ModelLock{}, ErrInvalid
}

// modelRuntimeBaseURL 在接受执行时按最终协议构造地址，已冻结快照不再经过此处。
func modelRuntimeBaseURL(resolved llmgateway.ResolvedModel, protocol runnerv1.ModelProtocol) string {
	if resolved.RawBaseURL != "" {
		return llmgateway.RuntimeBaseURL(resolved.RawBaseURL, protocol)
	}
	return llmgateway.RuntimeBaseURL(resolved.BaseURL, protocol)
}

func (r *PlatformModelResolver) Resolve(ctx context.Context, lock ModelLock) (modelconfig.FrozenModel, error) {
	if lock.CredentialUserID != "" || llmgateway.IsPersonalProviderGateway(lock.GatewayID) {
		return r.ResolvePersonal(ctx, lock)
	}
	if !validModelLock(lock) {
		return modelconfig.FrozenModel{}, ErrInvalid
	}
	secret, err := r.models.ResolvePlatformCredential(ctx, lock.GatewayID, lock.CredentialRevision)
	if err != nil {
		return modelconfig.FrozenModel{}, fmt.Errorf("resolve frozen platform Chat Agent credential: %w", err)
	}
	return modelconfig.FrozenModel{Protocol: lock.Protocol, BaseURL: lock.BaseURL, APIKey: secret, Model: lock.ModelID, Capabilities: modelv1.Capabilities{ContextWindowTokens: lock.ContextWindowTokens, MaxOutputTokens: lock.MaxOutputTokens, InputModalities: slices.Clone(lock.InputModalities)}, Pricing: lock.Pricing}, nil
}

func validModelLock(lock ModelLock) bool {
	if !validInputModalities(lock.InputModalities) {
		return false
	}
	if lock.SubscriptionRevision != "" || agentbotv1.IsSandboxSubscriptionGateway(lock.GatewayID) {
		return validSandboxSubscriptionLock(lock)
	}
	if lock.Source == PersonalChatModelSource {
		return lock.ModelID != "" && lock.Equal(personalChatModel(lock.ModelID))
	}
	if lock.Source != "" {
		return false
	}
	if lock.LocalMachineID != "" {
		return lock.ProviderID == "local-cli" && lock.ModelID == "local-default" && lock.LogicalModel == "local-default" && lock.GatewayID == "" && lock.BaseURL == "" && lock.CredentialRevision == 0
	}
	if lock.CredentialWorkspaceID != "" && (lock.CredentialUserID == "" || llmgateway.IsPersonalProviderGateway(lock.GatewayID)) {
		return false
	}
	if lock.IsZero() {
		// Historical Turns created before model locking remain readable. New
		// production Turns always enter through Application, which supplies a lock.
		return true
	}
	return lock.GatewayID != "" && lock.GatewayRevision > 0 && lock.CredentialRevision > 0 && lock.LogicalModel != "" && lock.ProviderID != "" && lock.ModelID != "" && lock.ContextWindowTokens >= 0 && lock.MaxOutputTokens >= 0 && lock.Protocol.Valid() && lock.BaseURL != ""
}

func validInputModalities(inputs []string) bool {
	for _, input := range inputs {
		if input != "text" && input != "image" {
			return false
		}
	}
	return true
}
