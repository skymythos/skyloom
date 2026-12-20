package workspaceagent

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadModelSelector interface {
	SelectThreadModel(context.Context, *ModelRef, string) (ModelRef, string, error)
}

// freezeDispatchModel 为新 Thread 固定模型引用和兼容运行器；恢复已有 Thread 不调用。
func (a *Application) freezeDispatchModel(ctx context.Context, principal iam.Principal, operation *ProjectThreadDispatchOperation) error {
	ctx = llmgateway.WithWorkspaceModelScope(iam.WithPrincipal(ctx, principal), operation.WorkspaceID)
	var ref *ModelRef
	if operation.ModelRef != nil {
		if !validThreadModelReference(operation.ModelRef) {
			return ErrInvalid
		}
		ref = &ModelRef{GatewayID: operation.ModelRef.GatewayID, Model: operation.ModelRef.Model}
	}
	selector, ok := a.executionModels(ConversationTypeAgentSession).(threadModelSelector)
	if !ok {
		return ErrCapabilityUnavailable
	}
	selected, runtime, err := selector.SelectThreadModel(ctx, ref, operation.RuntimeID)
	if err != nil {
		return err
	}
	if !validAgentRuntime(runtime) || selected.GatewayID == "" || selected.Model == "" {
		return ErrModelRuntimeUnavailable
	}
	operation.RuntimeID = runtime
	operation.ModelRef = &api.ThreadModelRef{GatewayID: selected.GatewayID, Model: selected.Model}
	return nil
}

// SelectThreadModel 只读取模型目录，不在登记派发时加载用户密钥。
// 实际 Turn 入队时仍重新校验模型、运行器及个人凭据。
func (r *PlatformModelResolver) SelectThreadModel(ctx context.Context, ref *ModelRef, runtime string) (ModelRef, string, error) {
	if _, ok := iam.PrincipalFromContext(ctx); !ok {
		return ModelRef{}, "", ErrForbidden
	}
	source, ok := r.models.(personalModelSource)
	if !ok {
		return ModelRef{}, "", ErrCapabilityUnavailable
	}
	if ref == nil {
		selected, err := source.DefaultModelReference(ctx)
		if err != nil {
			return ModelRef{}, "", err
		}
		ref = &ModelRef{GatewayID: selected.GatewayID, Model: selected.Model}
	}
	model, err := r.threadCatalogModel(ctx, *ref)
	if err != nil {
		return ModelRef{}, "", err
	}
	if runtime == "" {
		runtime = model.PreferredRuntimeID
	}
	if runtime == "" {
		var supported bool
		runtime, supported = llmgateway.SelectAgentRuntime(model.SupportedProtocols, model.ContextWindowTokens, model.MaxOutputTokens)
		if !supported {
			return ModelRef{}, "", ErrModelRuntimeUnavailable
		}
	}
	if _, err = modelLockForRuntime(model, nil, runtime); err != nil {
		return ModelRef{}, "", ErrModelRuntimeUnavailable
	}
	return *ref, runtime, nil
}

func (r *PlatformModelResolver) threadCatalogModel(ctx context.Context, ref ModelRef) (llmgateway.ResolvedModel, error) {
	catalog, ok := r.models.(platformSelectableModels)
	if !ok {
		return llmgateway.ResolvedModel{}, ErrCapabilityUnavailable
	}
	gateways, err := catalog.ListAvailable(ctx)
	if err != nil {
		return llmgateway.ResolvedModel{}, err
	}
	for _, gateway := range gateways {
		if gateway.ID == ref.GatewayID {
			if _, ok := gateway.Models[ref.Model]; ok {
				return catalogModel(gateway, ref.Model), nil
			}
			break
		}
	}
	return llmgateway.ResolvedModel{}, ErrNotFound
}
