package assistant

import (
	"context"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

type BuiltinAgentToolPolicy struct{}

// newBuiltinAgentToolPolicy 放行平台内置直连 Tool，业务权限与工作区隔离由各 Tool 在调用期实时校验。
func NewBuiltinAgentToolPolicy(_ *assetlibrary.Service) BuiltinAgentToolPolicy {
	return BuiltinAgentToolPolicy{}
}

// authorizeAssistantResourcePolicy 校验页面诊断对应平台业务工具授权；平台业务工具已内置，不受市场策略开关限制。
func AuthorizeResourcePolicy(ctx context.Context, policy workspaceagent.AgentToolPolicy, kind string) error {
	if policy == nil {
		return nil
	}
	tool := map[string]string{"task": "workspace_tasks__v1", "knowledge_base": "knowledge_bases_list__v1"}[kind]
	if tool == "" {
		return nil
	}
	allowed, err := policy.AllowTool(ctx, tool)
	if err != nil {
		return err
	}
	if !allowed {
		return workspaceagent.ErrQueryToolAuthorization
	}
	return nil
}

func (BuiltinAgentToolPolicy) AllowTool(context.Context, string) (bool, error) {
	return true, nil
}
