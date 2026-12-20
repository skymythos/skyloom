package integrations

import (
	"context"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type taskPlanningModelKey struct{}

// withTaskPlanningModel 只传递任务已选模型引用；用户身份由创建任务的授权上下文提供。
// 不把凭据放入规划输入、快照或模型提示词。
func WithTaskPlanningModel(ctx context.Context, ref llmgateway.ModelRef) context.Context {
	return context.WithValue(ctx, taskPlanningModelKey{}, ref)
}

// personalPlanningModels 使用任务所选模型及当前创建者的个人 Key。
// 未提供任务引用的内部调用使用个人默认模型，仍不能读取平台 Key。
func PersonalPlanningModels(models *workspaceagent.PlatformModelResolver) flowplanner.PlanningModelResolverFunc {
	personal := models.Personal()
	return func(ctx context.Context) (modelconfig.FrozenModel, error) {
		if model, ok := remotetask.FrozenPersonalProviderPlanningModel(ctx); ok {
			return model, nil
		}
		ref, selected := ctx.Value(taskPlanningModelKey{}).(llmgateway.ModelRef)
		var lock workspaceagent.ModelLock
		var err error
		if selected && ref.GatewayID != "" && ref.Model != "" {
			lock, err = personal.LockModel(ctx, workspaceagent.ModelRef{GatewayID: ref.GatewayID, Model: ref.Model}, "")
		} else {
			lock, err = personal.Lock(ctx)
		}
		if err != nil {
			return modelconfig.FrozenModel{}, err
		}
		return personal.Resolve(ctx, lock)
	}
}
