package application

import (
	"context"
	"errors"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type roleModelExecutionBinding struct {
	models interface {
		LockModelExecution(context.Context, *workspaceagent.ModelRef) (workspaceagent.ModelExecution, error)
	}
}

// resolve 以执行者个人身份和 Workspace 约束冻结 Agent 推荐模型，绝不继承主会话模型。
func (r roleModelExecutionBinding) resolve(ctx context.Context, p identity.Principal, workspace string, model assetlibrary.ManagedModelRecommendation) (collaboration.ExecutionBinding, error) {
	ctx = llmgateway.WithWorkspaceModelScope(identity.WithPrincipal(ctx, p), workspace)
	execution, err := r.models.LockModelExecution(ctx, &workspaceagent.ModelRef{GatewayID: model.GatewayID, Model: model.Model})
	if errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		return collaboration.ExecutionBinding{}, collaboration.ErrPersonalCredentialRequired
	}
	if err != nil {
		return collaboration.ExecutionBinding{}, err
	}
	return collaboration.ExecutionBinding{RuntimeID: execution.RuntimeID, GatewayID: execution.Model.GatewayID, Model: execution.Model.LogicalModel}, nil
}

// defaultModelExecution 为无成员绑定的调用解析一次默认值，让下游明确走 CLI 执行。
func (p managedRoleRuntimePreparer) defaultModelExecution(ctx context.Context, input managedruntime.StartRequest) (workspaceagent.ModelLock, *collaboration.ExecutionBinding, error) {
	models, ok := p.models.(interface {
		LockModelExecution(context.Context, *workspaceagent.ModelRef) (workspaceagent.ModelExecution, error)
	})
	if !ok {
		return workspaceagent.ModelLock{}, nil, managedruntime.ErrUnavailable
	}
	model := input.Definition.DefaultModel
	execution, err := models.LockModelExecution(ctx, &workspaceagent.ModelRef{GatewayID: model.GatewayID, Model: model.Model})
	if err != nil {
		return workspaceagent.ModelLock{}, nil, err
	}
	binding := &collaboration.ExecutionBinding{RuntimeID: execution.RuntimeID, GatewayID: execution.Model.GatewayID, Model: execution.Model.LogicalModel}
	return execution.Model, binding, nil
}

func managedModelExecutionError(err error) error {
	if errors.Is(err, workspaceagent.ErrModelRuntimeUnconfigured) || errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable) {
		return err
	}
	return managedruntime.ErrUnavailable
}
