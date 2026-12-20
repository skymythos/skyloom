package workspaceagent

import (
	"context"
	"errors"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

var (
	// ErrModelProtocolChangeRequiresNewConversation 表示换模型需要改变既有原生会话协议。
	ErrModelProtocolChangeRequiresNewConversation = errors.New("model protocol change requires new conversation")
	// ErrModelRuntimeUnconfigured 保留历史错误映射；新执行不再要求模型默认 CLI。
	ErrModelRuntimeUnconfigured = errors.New("model default runtime is unconfigured")
	// ErrModelRuntimeUnavailable 表示执行 CLI 与模型能力不兼容或缺少所需容量。
	ErrModelRuntimeUnavailable = errors.New("model runtime is unavailable")
)

// ModelExecution 冻结新执行的 CLI 与个人模型，目录后续修改不改变此结果。
type ModelExecution struct {
	RuntimeID string
	Model     ModelLock
}

type modelExecutionLocker interface {
	LockModelExecution(context.Context, *ModelRef) (ModelExecution, error)
}

// DefaultMainAgentRuntime 不随模型目录的默认 CLI 变化。
const DefaultMainAgentRuntime = "pi"

func newConversationRuntime(request SubmitTurnRequest, rootEmployee bool) string {
	if request.RuntimeID != "" || request.ConversationID != "" || request.ConversationType != ConversationTypeAgentSession || request.EmployeeID != "" && !rootEmployee {
		return request.RuntimeID
	}
	if request.AgentBotID != "" && request.AgentBotID != FusionBotAgentID {
		return request.RuntimeID
	}
	return DefaultMainAgentRuntime
}

// LockMainModelExecution 固定主会话运行时，只解析目录默认模型与当前用户的个人凭据。
func (r *PlatformModelResolver) LockMainModelExecution(ctx context.Context) (ModelExecution, error) {
	lock, err := r.LockDefaultForRuntime(ctx, DefaultMainAgentRuntime)
	if err != nil {
		return ModelExecution{}, err
	}
	return ModelExecution{RuntimeID: DefaultMainAgentRuntime, Model: lock}, nil
}

// LockModelExecution 按模型协议冻结 CLI 与个人凭据；主会话仍由 LockMainModelExecution 固定。
// ref=nil 使用目录默认模型；能力或容量不足时拒绝，不切换平台 Key。
func (r *PlatformModelResolver) LockModelExecution(ctx context.Context, ref *ModelRef) (ModelExecution, error) {
	p, ok := identity.PrincipalFromContext(ctx)
	if !ok || p.SubjectID == "" {
		return ModelExecution{}, ErrForbidden
	}
	source, ok := r.models.(personalModelSource)
	if !ok {
		return ModelExecution{}, ErrCapabilityUnavailable
	}
	if ref == nil {
		selection, err := source.DefaultModelReference(ctx)
		if err != nil {
			return ModelExecution{}, err
		}
		ref = &ModelRef{GatewayID: selection.GatewayID, Model: selection.Model}
	}
	resolved, err := source.ResolveForUser(ctx, p.SubjectID, llmgateway.ModelRef{GatewayID: ref.GatewayID, Model: ref.Model})
	if err != nil {
		return ModelExecution{}, personalModelError(err)
	}
	runtime, supported := llmgateway.SelectAgentRuntime(resolved.SupportedProtocols, resolved.ContextWindowTokens, resolved.MaxOutputTokens)
	if !supported {
		return ModelExecution{}, ErrModelRuntimeUnavailable
	}
	lock, err := modelLockForRuntime(resolved, nil, runtime)
	if err != nil {
		return ModelExecution{}, ErrModelRuntimeUnavailable
	}
	lock, err = applyPersonalCredentialScope(ctx, p.SubjectID, resolved, lock)
	if err != nil {
		return ModelExecution{}, err
	}
	return ModelExecution{RuntimeID: runtime, Model: lock}, nil
}
