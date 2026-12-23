package workspaceagent

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// WorkflowToolResolver 将冻结的 Turn 映射为会话专属的规划/启动/查询工具。
// 例如 plan Turn 可保存计划但不能自动启动；执行时仍由工具重查有效权限。
type WorkflowToolResolver interface {
	ResolveTurnTools(context.Context, iam.Principal, Turn) ([]agentruntime.RuntimeTool, string, error)
}
