package collaboration

import (
	"context"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// memberExecutionBinding 为新成员按 Agent 模型冻结 CLI，临时成员由调用方显式绑定。
func (s *Service) memberExecutionBinding(ctx context.Context, principal identity.Principal, workspace string, agent AgentLock, explicit *ExecutionBinding) (*ExecutionBinding, error) {
	if agent.IdentitySource == "temporary" {
		return explicit, nil
	}
	if agent.ExecutionKind == assetlibrary.AgentExecutionA2A {
		return explicit, nil
	}
	if agent.ManagedRole == nil {
		return nil, ErrExecutionBindingRequired
	}
	if agent.ManagedRole.DefaultModel == nil {
		return memberConversationBinding(explicit)
	}
	if s.resolveModelExecutionBinding == nil {
		return nil, ErrExecutionBindingRequired
	}
	binding, err := s.resolveModelExecutionBinding(ctx, principal, workspace, *agent.ManagedRole.DefaultModel)
	if err != nil {
		return nil, err
	}
	if explicit != nil && !binding.Equal(*explicit) {
		return nil, ErrInvalid
	}
	return &binding, nil
}

// 未指定默认模型时采用有效的会话绑定，模型授权仍由 Decide 校验。
func memberConversationBinding(explicit *ExecutionBinding) (*ExecutionBinding, error) {
	if explicit == nil || !explicit.Valid() {
		return nil, ErrExecutionBindingRequired
	}
	return explicit, nil
}
