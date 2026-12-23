package workspaceagent

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// preparationError 保留历史准备失败的边界，持久化时不暴露原始错误。
type preparationError struct{ cause error }

func (e *preparationError) Error() string { return "runtime history preparation failed" }
func (e *preparationError) Unwrap() error { return e.cause }
func preparationFailureReason(err error) string {
	if _, ok := errors.AsType[*preparationError](err); ok {
		return "history_failed"
	}
	return "tool_assembly_failed"
}
func (w *Worker) failPreparation(ctx context.Context, lease Lease, reason string) error {
	message := "运行工具准备失败，请检查会话工具配置后重试。"
	switch reason {
	case "history_failed":
		message = "会话历史准备失败，请根据本轮标识排查。"
	case "tool_assembly_failed":
		message = "运行工具装配失败，请检查工具定义与名称冲突后重试。"
	}
	return w.failWithMessage(ctx, lease, "runtime_tools_unavailable", message, agentruntime.RuntimePresentation{FailureStage: "runtime_setup", FailureReason: reason, FailureMessage: message})
}
