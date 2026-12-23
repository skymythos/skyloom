package remotetask

import (
	"context"
	"errors"
	"fmt"
	"slices"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

// PersonalProviderModelStore 恢复任务冻结的官方端点与所属用户的指定密钥版本。
type PersonalProviderModelStore interface {
	PersonalProviderGateway(context.Context, string) (llmgateway.AvailableGateway, error)
	ResolveUserCredential(context.Context, string, string, uint64) (string, error)
}

func personalProviderTaskOwner(ctx context.Context, owner, workspace string) bool {
	p, ok := iam.PrincipalFromContext(ctx)
	return ok && p.SubjectID != "" && p.SubjectID == owner && !p.IsService() && p.CanWriteWorkspace(workspace)
}

func (m *Manager) resolveRecordModel(ctx context.Context, record persistedRecord) (llmgateway.ResolvedModel, error) {
	if !record.Request.PersonalProviderModel {
		if llmgateway.IsPersonalProviderGateway(record.Request.ModelRef.GatewayID) {
			return llmgateway.ResolvedModel{}, taskpolicy.ErrForbidden
		}
		ws := record.WorkspaceID
		if ws == "" {
			ws = record.Request.WorkspaceID
		}
		if ws != "" {
			ctx = llmgateway.WithWorkspaceModelScope(ctx, ws)
		}
		resolved, err := m.resolveModel(ctx, record.Request.CreatedByUserID, record.Request.ModelRef)
		if err == nil && record.FrozenLifecycleSpec != nil && record.Model.GatewayID != "" && record.Model.CredentialSource == "" && resolved.CredentialSource == llmgateway.CredentialSourceWorkspace {
			return llmgateway.ResolvedModel{}, frozenTaskCredentialError(record.Request, llmgateway.ErrSecretUnavailable)
		}
		return resolved, err
	}
	return m.resolveFrozenPersonalProviderModel(ctx, record)
}

func (m *Manager) resolveFrozenPersonalProviderModel(ctx context.Context, record persistedRecord) (llmgateway.ResolvedModel, error) {
	lock, intent := record.Model, record.Request
	if !personalProviderTaskOwner(ctx, intent.CreatedByUserID, intent.WorkspaceID) {
		return llmgateway.ResolvedModel{}, taskpolicy.ErrForbidden
	}
	if m.personalProviderModels == nil {
		return llmgateway.ResolvedModel{}, taskpolicy.ErrUnavailable
	}
	if !matchesPersonalProviderReference(lock, intent.ModelRef) {
		return llmgateway.ResolvedModel{}, llmgateway.ErrSecretUnavailable
	}
	gateway, err := m.personalProviderModels.PersonalProviderGateway(ctx, lock.GatewayID)
	if err != nil {
		return llmgateway.ResolvedModel{}, err
	}
	endpoint, err := frozenPersonalProviderTaskEndpoint(gateway, lock)
	if err != nil {
		return llmgateway.ResolvedModel{}, err
	}
	protocol := frozenModelProtocol(lock)
	baseURL := llmgateway.RuntimeBaseURL(endpoint, protocol)
	if baseURL == "" || record.ModelBaseURL != "" && record.ModelBaseURL != baseURL {
		return llmgateway.ResolvedModel{}, llmgateway.ErrRevisionConflict
	}
	secret, err := m.personalProviderModels.ResolveUserCredential(ctx, intent.CreatedByUserID, lock.GatewayID, lock.CredentialRevision)
	if err != nil {
		return llmgateway.ResolvedModel{}, frozenTaskCredentialError(intent, err)
	}
	return llmgateway.ResolvedModel{
		GatewayID: lock.GatewayID, GatewayRevision: lock.GatewayRevision, CredentialRevision: lock.CredentialRevision,
		Model: lock.Profile, ProviderID: lock.ProviderID, ModelID: lock.ModelID, Protocol: protocol,
		SupportedProtocols: frozenSupportedProtocols(lock), ContextWindowTokens: lock.ContextWindowTokens,
		MaxOutputTokens: lock.MaxOutputTokens, InputModalities: slices.Clone(lock.InputModalities), Pricing: lock.Pricing, CredentialSource: llmgateway.CredentialSourceUser,
		BaseURL: baseURL, RawBaseURL: endpoint, Secret: secret,
	}, nil
}

func matchesPersonalProviderReference(lock ModelSelection, ref llmgateway.ModelRef) bool {
	return llmgateway.IsPersonalProviderGateway(lock.GatewayID) && lock.GatewayID == ref.GatewayID &&
		lock.Profile == ref.Model && lock.CredentialRevision != 0
}

func frozenTaskCredentialError(intent CreateRequest, err error) error {
	if !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		return err
	}
	required := taskcontract.NewTaskCredentialsRequired(intent.WorkspaceID, []taskcontract.CredentialRequirement{{
		Kind: "llm", GatewayID: intent.ModelRef.GatewayID, Model: intent.ModelRef.Model,
		Message: "此任务冻结的个人模型 Key 已不可用。",
	}})
	return fmt.Errorf("%w: %w", required, err)
}

func frozenPersonalProviderTaskEndpoint(gateway llmgateway.AvailableGateway, lock ModelSelection) (string, error) {
	model, exists := gateway.Models[lock.Profile]
	if !exists || gateway.ID != lock.GatewayID || gateway.Revision != lock.GatewayRevision || !matchesFrozenPersonalProviderModel(model, lock) {
		return "", llmgateway.ErrRevisionConflict
	}
	if _, ok := llmgateway.SelectCLIProtocol(model.SupportedProtocols, []string{lock.Protocol}); !ok {
		return "", llmgateway.ErrRevisionConflict
	}
	if !slices.Equal(normalizedModelProtocols(model.SupportedProtocols), normalizedModelProtocols(frozenSupportedProtocols(lock))) {
		return "", llmgateway.ErrRevisionConflict
	}
	if model.BaseURL != "" {
		return model.BaseURL, nil
	}
	return gateway.BaseURL, nil
}

func matchesFrozenPersonalProviderModel(model llmgateway.Model, lock ModelSelection) bool {
	return model.ProviderID == lock.ProviderID && model.ModelID == lock.ModelID &&
		model.ContextWindowTokens == lock.ContextWindowTokens && model.MaxOutputTokens == lock.MaxOutputTokens &&
		slices.Equal(model.InputModalities, lock.InputModalities)
}

func (m *Manager) checkFrozenPersonalProviderTask(ctx context.Context, record persistedRecord) error {
	if !record.Request.PersonalProviderModel {
		return nil
	}
	_, err := m.resolveFrozenPersonalProviderModel(ctx, record)
	return err
}

func (m *Manager) authorizePersonalTaskContinuation(ctx context.Context, workspaceID, taskID string) error {
	m.mu.RLock()
	record := m.records[taskID]
	m.mu.RUnlock()
	if !record.Request.PersonalProviderModel {
		return nil
	}
	if !personalProviderTaskOwner(ctx, record.Request.CreatedByUserID, workspaceID) || record.WorkspaceID != workspaceID {
		return taskpolicy.ErrForbidden
	}
	authorized, err := m.authorizeCreationIntent(ctx, record.Request)
	if err != nil {
		return err
	}
	return m.checkFrozenPersonalProviderTask(authorized, record)
}

type planningModelContextKey struct{}

func taskPlanningContext(ctx context.Context, request CreateRequest, resolved llmgateway.ResolvedModel) context.Context {
	if !request.PersonalProviderModel {
		return ctx
	}
	model := modelconfig.FrozenModel{
		Protocol: modelconfig.ModelProtocol(resolved.Protocol), BaseURL: resolved.BaseURL,
		APIKey: resolved.Secret, Model: resolved.ModelID,
		Capabilities: modelv1.Capabilities{ContextWindowTokens: resolved.ContextWindowTokens, MaxOutputTokens: resolved.MaxOutputTokens, InputModalities: slices.Clone(resolved.InputModalities)},
		Pricing:      resolved.Pricing,
	}
	return context.WithValue(ctx, planningModelContextKey{}, model)
}

// FrozenPersonalProviderPlanningModel 返回当前 Task 已冻结、仅供本次规划使用的模型。
func FrozenPersonalProviderPlanningModel(ctx context.Context) (modelconfig.FrozenModel, bool) {
	model, ok := ctx.Value(planningModelContextKey{}).(modelconfig.FrozenModel)
	return model, ok
}
