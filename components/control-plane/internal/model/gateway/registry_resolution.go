package llmgateway

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func (r *Registry) GetPlatformAgentModel(ctx context.Context) (PlatformAgentModelSelection, error) {
	if err := requireAdmin(ctx); err != nil {
		return PlatformAgentModelSelection{}, err
	}
	return r.repository.GetPlatformAgentModel(ctx)
}

func (r *Registry) SelectPlatformAgentModel(ctx context.Context, request SelectPlatformAgentModelRequest) (PlatformAgentModelSelection, error) {
	if err := requireAdmin(ctx); err != nil {
		return PlatformAgentModelSelection{}, err
	}
	principal, _ := identity.PrincipalFromContext(ctx)
	request.GatewayID, request.Model = strings.TrimSpace(request.GatewayID), strings.TrimSpace(request.Model)
	if !idPattern.MatchString(request.GatewayID) || !modelNamePattern.MatchString(request.Model) {
		return PlatformAgentModelSelection{}, ErrInvalid
	}
	gateway, err := r.getEnabledGateway(ctx, request.GatewayID, GatewayKindLLM)
	if err != nil {
		return PlatformAgentModelSelection{}, err
	}
	model, exists := gateway.Models[request.Model]
	if _, supported := SelectAgentProtocol(model.SupportedProtocols); !exists || !supported {
		return PlatformAgentModelSelection{}, ErrInvalid
	}
	if credential, credentialErr := r.repository.GetPlatformCredential(ctx, request.GatewayID, 0); credentialErr != nil || !credential.Configured {
		return PlatformAgentModelSelection{}, ErrSecretUnavailable
	}
	value := PlatformAgentModelSelection{GatewayID: request.GatewayID, Model: request.Model, Revision: request.ExpectedRevision + 1, UpdatedBy: principal.SubjectID, UpdatedAt: r.now().UTC()}
	return r.repository.SavePlatformAgentModel(ctx, value, request.ExpectedRevision)
}

func (r *Registry) ListDeveloperAgentCLIProfiles(ctx context.Context) ([]DeveloperAgentCLIProfile, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	return r.effectiveDeveloperAgentCLIProfiles(ctx)
}

// ConfiguredDeveloperAgentCLIProfiles 返回有效的管理员覆盖和自动 CLI 默认模型。
// 它仅供内部执行使用，不读取密钥；随后 ResolveForUser 校验调用用户与个人凭据。
func (r *Registry) ConfiguredDeveloperAgentCLIProfiles(ctx context.Context) ([]DeveloperAgentCLIProfile, error) {
	return r.effectiveDeveloperAgentCLIProfiles(ctx)
}

func (r *Registry) decorateDeveloperAgentCLIProfile(ctx context.Context, profile *DeveloperAgentCLIProfile) {
	if !profile.Enabled {
		profile.Status = "disabled"
		profile.StatusCode = ""
		return
	}
	profile.Status = "unavailable"
	if !idPattern.MatchString(profile.GatewayID) || !modelNamePattern.MatchString(profile.Model) {
		profile.StatusCode = "model_unavailable"
		return
	}
	gateway, err := r.getEnabledGateway(ctx, profile.GatewayID, GatewayKindLLM)
	if err != nil {
		profile.StatusCode = "model_unavailable"
		return
	}
	model, exists := gateway.Models[profile.Model]
	if !exists || !developerAgentCLIModelSupported(profile.CLIID, model) {
		profile.StatusCode = "protocol_unsupported"
		return
	}
	if agentruntime.RequiresTokenCapacities(profile.CLIID) && (model.ContextWindowTokens <= 0 || model.MaxOutputTokens <= 0) {
		profile.StatusCode = "model_capabilities_missing"
		return
	}
	profile.Status = "available"
	profile.StatusCode = ""
}

func developerAgentCLIModelSupported(cliID string, model Model) bool {
	adapter, registered := agentcli.DefaultRegistry().Adapter(cliID)
	if !registered {
		return false
	}
	_, supported := SelectCLIProtocol(model.SupportedProtocols, adapter.Protocols())
	return supported
}

// ResolvePlatformAgentModel is an internal execution seam. Authorization is
// enforced on Chat access; model selection itself is platform-owned.
func (r *Registry) ResolvePlatformAgentModel(ctx context.Context) (ResolvedModel, error) {
	selection, err := r.repository.GetPlatformAgentModel(ctx)
	if err != nil {
		return ResolvedModel{}, err
	}
	return r.ResolvePlatformModel(ctx, ModelRef{GatewayID: selection.GatewayID, Model: selection.Model}, 0)
}

// ResolvePlatformModel is internal-only. revision zero resolves the current
// platform credential; a positive revision resolves an immutable historical
// credential for frozen execution recovery.
func (r *Registry) ResolvePlatformModel(ctx context.Context, reference ModelRef, revision uint64) (ResolvedModel, error) {
	if !idPattern.MatchString(reference.GatewayID) || !modelNamePattern.MatchString(reference.Model) {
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
	credential, err := r.repository.GetPlatformCredential(ctx, gateway.ID, revision)
	if err != nil || !credential.Configured {
		if errors.Is(err, ErrNotFound) || err == nil {
			return ResolvedModel{}, ErrSecretUnavailable
		}
		return ResolvedModel{}, err
	}
	secret, err := r.decryptBound(ctx, credential.GatewayID, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, platformCredentialAAD(gateway.ID, credential.Revision))
	if err != nil {
		return ResolvedModel{}, err
	}
	return resolvedModel(gateway, model, reference.Model, credential.Revision, CredentialSourcePlatform, string(secret)), nil
}

// ResolvePlatformCredential decrypts one exact platform credential revision
// without consulting the mutable Gateway catalog.
func (r *Registry) ResolvePlatformCredential(ctx context.Context, gatewayID string, revision uint64) (string, error) {
	if !idPattern.MatchString(gatewayID) || revision == 0 {
		return "", ErrInvalid
	}
	if IsPersonalProviderGateway(gatewayID) {
		return "", ErrSecretUnavailable
	}
	credential, err := r.repository.GetPlatformCredential(ctx, gatewayID, revision)
	if errors.Is(err, ErrNotFound) || err == nil && !credential.Configured {
		return "", ErrSecretUnavailable
	}
	if err != nil {
		return "", err
	}
	secret, err := r.decryptBound(ctx, credential.GatewayID, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, platformCredentialAAD(gatewayID, credential.Revision))
	if err != nil {
		return "", err
	}
	return string(secret), nil
}

func (r *Registry) resolveUserWorkspaceFallback(ctx context.Context, principal identity.Principal, workspaceID string, gateway Gateway, model Model, logicalName string) (ResolvedModel, error) {
	if !validWorkspaceID(workspaceID) || principal.IsService() || !principal.CanAccessWorkspace(workspaceID) {
		return ResolvedModel{}, ErrSecretUnavailable
	}
	if err := r.authorizeWorkspaceCredentials(ctx, workspaceID); err != nil {
		return ResolvedModel{}, err
	}
	credential, err := r.repository.GetWorkspaceCredential(ctx, workspaceID, gateway.ID, 0)
	if err = unavailableUnlessConfigured(err, credential.Configured); err != nil {
		return ResolvedModel{}, err
	}
	secret, err := r.decryptBoundGateway(ctx, gateway, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, workspaceCredentialAAD(workspaceID, gateway.ID, credential.Revision))
	if err != nil {
		return ResolvedModel{}, err
	}
	return resolvedModel(gateway, model, logicalName, credential.Revision, CredentialSourceWorkspace, secret), nil
}

func (r *Registry) userExecutionGateway(ctx context.Context, userID, gatewayID string) (Gateway, error) {
	if IsPersonalProviderGateway(gatewayID) {
		allowed, _ := ctx.Value(personalProviderScope{}).(bool)
		workspaceID, _ := ctx.Value(workspaceModelScope{}).(string)
		if !allowed || !validWorkspaceID(workspaceID) {
			return Gateway{}, ErrForbidden
		}
		if _, err := r.personalProviderUser(ctx); err != nil {
			return Gateway{}, err
		}
		gateway, err := r.getPersonalProviderGateway(ctx, gatewayID)
		if errors.Is(err, ErrNotFound) {
			return Gateway{}, ErrSecretUnavailable
		}
		return gateway, err
	}
	if err := r.authorizePersonalCredentials(ctx, userID); err != nil {
		return Gateway{}, err
	}
	return r.getEnabledGateway(ctx, gatewayID, GatewayKindLLM)
}

func resolvedModel(gateway Gateway, model Model, logicalName string, credentialRevision uint64, source CredentialSource, secret string) ResolvedModel {
	releaseID := fmt.Sprintf("%s@%d/%s", gateway.ID, gateway.Revision, logicalName)
	baseURL := gateway.BaseURL
	if model.BaseURL != "" {
		baseURL = model.BaseURL
	}
	return ResolvedModel{GatewayID: gateway.ID, GatewayRevision: gateway.Revision, CredentialRevision: credentialRevision, CredentialSource: source, Model: logicalName, ProviderID: model.ProviderID, ModelID: model.ModelID, PreferredRuntimeID: model.PreferredRuntimeID, DefaultRuntimeID: model.DefaultRuntimeID, ContextWindowTokens: model.ContextWindowTokens, MaxOutputTokens: model.MaxOutputTokens, InputModalities: slices.Clone(model.InputModalities), Protocol: model.Protocol, SupportedProtocols: append([]runnerv1.ModelProtocol(nil), model.SupportedProtocols...), Pricing: llmcost.Freeze(releaseID, model.Pricing), BaseURL: RuntimeBaseURL(baseURL, model.Protocol), RawBaseURL: baseURL, Secret: secret}
}

// RuntimeBaseURL 根据原始端点和选中的协议生成运行时地址。例如根地址绑定
// Anthropic 默认、但 Codex 选择 Responses 时补齐 /v1；非法 URL 原样返回。
func RuntimeBaseURL(baseURL string, protocol runnerv1.ModelProtocol) string {
	if protocol != runnerv1.ModelProtocolOpenAIResponses && protocol != runnerv1.ModelProtocolOpenAIChatCompletions && protocol != runnerv1.ModelProtocolAnthropicMessages {
		return baseURL
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return baseURL
	}
	path := strings.TrimRight(parsed.Path, "/")
	if protocol == runnerv1.ModelProtocolAnthropicMessages {
		path = strings.TrimSuffix(path, "/v1")
	} else if !strings.HasSuffix(path, "/v1") {
		path += "/v1"
	}
	parsed.Path = path
	parsed.RawPath = ""
	return parsed.String()
}

type workspaceModelPolicy interface {
	AllowModel(context.Context, string, string) error
}

// authorizeNewWorkspaceModel 检查新执行的模型范围；已有执行保留冻结的模型选择。
func (r *Registry) authorizeNewWorkspaceModel(ctx context.Context, workspaceID string, reference ModelRef) error {
	if workspaceID == "" {
		return nil
	}
	policy, ok := r.workspaceDefaults.(workspaceModelPolicy)
	if !ok {
		return nil
	}
	if err := policy.AllowModel(ctx, workspaceID, reference.GatewayID+":"+reference.Model); err != nil {
		return ErrForbidden
	}
	return nil
}

// CheckManagedGateway 拒绝在管理员编辑端点后自动给新地址重新授权。
// 例如模型 BaseURL 改为其他主机后返回版本冲突，已有密文保留原地址绑定。
func (r *Registry) CheckManagedGateway(ctx context.Context, id, baseURL string) error {
	_, err := r.managedGatewaySnapshot(ctx, id, baseURL)
	return err
}

func (r *Registry) managedGatewaySnapshot(ctx context.Context, id, baseURL string) (Gateway, error) {
	value, err := r.repository.GetGateway(ctx, id)
	if err != nil {
		return Gateway{}, err
	}
	if value.Kind != GatewayKindLLM || value.Source != GatewaySourceCustom || value.BaseURL != baseURL || !gatewayEnabled(value) {
		return Gateway{}, ErrRevisionConflict
	}
	for _, model := range value.Models {
		if model.BaseURL != "" && model.BaseURL != baseURL {
			return Gateway{}, ErrRevisionConflict
		}
	}
	return value, nil
}

func modelCatalogURL(baseURL string) (string, error) {
	return openAIEndpointURL(baseURL, "models")
}

func openAIEndpointURL(baseURL, resource string) (string, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrInvalid
	}
	path := strings.TrimRight(parsed.Path, "/")
	if strings.HasSuffix(path, "/v1") {
		parsed.Path = path + "/" + resource
	} else {
		parsed.Path = path + "/v1/" + resource
	}
	return parsed.String(), nil
}

func availableGateway(g Gateway) AvailableGateway {
	return AvailableGateway{ID: g.ID, Name: g.Name, BaseURL: g.BaseURL, Protocols: append([]runnerv1.ModelProtocol(nil), g.Protocols...), Models: cloneModels(g.Models), Revision: g.Revision}
}

func buildDeveloperCLIProfileValue(cliID, displayName string, descriptorProtocols []string, request ConfigureDeveloperAgentCLIProfileRequest, updatedBy string, updatedAt time.Time) DeveloperAgentCLIProfile {
	return DeveloperAgentCLIProfile{
		CLIID: cliID, DisplayName: displayName,
		RequiresTokenCapacities: agentruntime.RequiresTokenCapacities(cliID),
		SupportedProtocols:      nativeModelProtocols(descriptorProtocols),
		Enabled:                 request.Enabled, GatewayID: request.GatewayID, Model: request.Model,
		Revision: request.ExpectedRevision + 1, UpdatedBy: updatedBy, UpdatedAt: updatedAt,
	}
}

func applyDeveloperCLIProfileMeta(profile *DeveloperAgentCLIProfile, displayName string, descriptorProtocols []string) {
	profile.DisplayName = displayName
	profile.SupportedProtocols = nativeModelProtocols(descriptorProtocols)
	profile.RequiresTokenCapacities = agentruntime.RequiresTokenCapacities(profile.CLIID)
}

func validCLIProfileRequest(request *ConfigureDeveloperAgentCLIProfileRequest) bool {
	request.CLIID = strings.TrimSpace(request.CLIID)
	request.GatewayID = strings.TrimSpace(request.GatewayID)
	request.Model = strings.TrimSpace(request.Model)
	return idPattern.MatchString(request.CLIID)
}

func filterAvailableGateways(values []Gateway) []AvailableGateway {
	out := make([]AvailableGateway, 0, len(values))
	for _, g := range values {
		if g.Kind == GatewayKindLLM && gatewayEnabled(g) {
			out = append(out, availableGateway(g))
		}
	}
	return out
}

func resolveGatewayModelEntry(userID string, reference ModelRef) error {
	if userID == "" || !idPattern.MatchString(reference.GatewayID) || !modelNamePattern.MatchString(reference.Model) {
		return ErrInvalid
	}
	return nil
}

func validateDiscoverModelsRequest(request *DiscoverModelsRequest) error {
	request.GatewayID, request.BaseURL = strings.TrimSpace(request.GatewayID), strings.TrimSpace(request.BaseURL)
	if !validCatalogType(request.CatalogType) || request.GatewayID != "" && !idPattern.MatchString(request.GatewayID) {
		return ErrInvalid
	}
	if strings.TrimSpace(request.APIKey) != request.APIKey || len(request.APIKey) > 16<<10 {
		return ErrInvalid
	}
	return nil
}

func fillDisabledCLIProfileDefaults(request *ConfigureDeveloperAgentCLIProfileRequest, profiles []DeveloperAgentCLIProfile) {
	for _, current := range profiles {
		if current.CLIID != request.CLIID {
			continue
		}
		if request.GatewayID == "" {
			request.GatewayID = current.GatewayID
		}
		if request.Model == "" {
			request.Model = current.Model
		}
		return
	}
}
