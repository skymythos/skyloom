package flowplanner

import (
	"context"
	"errors"
	"fmt"
)

// safePlanningToolFailure 仅接受平台资产适配层提供的固定原因，不引用底层错误文本、工具参数或正文。
// 例如 WorkNode 摘要不匹配 → worknode_get__v1 / asset_digest_changed；未知异常仍关闭规划。
func safePlanningToolFailure(toolName string, err error) error {
	switch toolName {
	case "flow_search__v1", "flow_get__v1", "worknode_search__v1", "worknode_get__v1", "skill_search__v1", "skill_get__v1", "mcp_search__v1", "mcp_get__v1":
	default:
		toolName = "planning_tool"
	}
	reason, message := "tool_invocation_failed", "规划工具执行失败"
	var classified interface{ PlanningFailureReason() string }
	if errors.As(err, &classified) {
		messages := map[string]string{
			"invalid_tool_output":     "资产读取结果无法编码为有效 JSON",
			"tool_output_too_large":   "资产读取结果超过工具输出限制",
			"invalid_tool_arguments":  "规划工具参数或 Workspace 绑定无效",
			"invalid_asset_reference": "资产引用无效，检查精确版本和 64 位十六进制摘要",
			"asset_not_found":         "引用的资产版本不存在或不可见",
			"asset_digest_changed":    "资产摘要与发布版本不一致",
			"asset_access_denied":     "无权读取该资产",
			"asset_read_failed":       "资产读取服务失败",
		}
		if value, ok := messages[classified.PlanningFailureReason()]; ok {
			reason, message = classified.PlanningFailureReason(), value
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		reason, message = "tool_timeout", "规划工具执行超时"
	}
	if errors.Is(err, context.Canceled) {
		reason, message = "request_cancelled", "规划工具执行已取消"
	}
	return fmt.Errorf("%w: %s: %s [tool_execution/%s]", ErrPlanningFailed, toolName, message, reason)
}
