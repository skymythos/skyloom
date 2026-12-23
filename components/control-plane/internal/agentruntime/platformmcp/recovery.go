package platformmcp

import (
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolRecovery struct {
	Code       string `json:"code"`
	NextAction string `json:"nextAction"`
}

// 恢复提示是 MCP 失败结果，不能把“要求重查”误报成业务写入成功。
// 只序列化固定错误身份和指引，包装里的依赖错误、参数和凭据不会出站。
func runtimeToolErrorResult(err error) *mcp.CallToolResult {
	if errors.Is(err, agentruntime.ErrPlatformOperationRejected) {
		return toolErrorResult(toolErrorOperationRejected)
	}
	if errors.Is(err, agentruntime.ErrInvalidRuntimeTool) {
		next, _ := agentruntime.RuntimeToolRecovery(agentruntime.ErrRuntimeToolInvalidArguments)
		text, _ := json.Marshal(toolRecovery{Code: agentruntime.ErrRuntimeToolInvalidArguments.Error(), NextAction: next})
		return toolErrorResult(string(text))
	}
	next, recovery := agentruntime.RuntimeToolRecovery(err)
	if recovery == nil {
		return toolErrorResult(toolErrorCall)
	}
	text, _ := json.Marshal(toolRecovery{Code: recovery.Error(), NextAction: next})
	return toolErrorResult(string(text))
}

// 仅供本会话自有 MCP 失败通道还原固定 Go 身份；成功 JSON 不经过此入口。
func classifiedRecoveryToolError(text string) error {
	var value toolRecovery
	if json.Unmarshal([]byte(text), &value) != nil {
		return ErrToolCall
	}
	var failure error
	for _, known := range []error{
		agentruntime.ErrRuntimeToolStateChanged,
		agentruntime.ErrRuntimeToolResourceNotFound,
		agentruntime.ErrRuntimeToolManagedWorkRequiresDispatch,
		agentruntime.ErrRuntimeToolInvalidArguments,
		agentruntime.ErrRuntimeToolContractRequired,
		agentruntime.ErrRuntimeToolCollaborationTargetNotMember,
		agentruntime.ErrRuntimeToolCollaborationMembershipInactive,
		agentruntime.ErrRuntimeToolCollaborationRootInactive,
		agentruntime.ErrRuntimeToolCollaborationUnauthorized,
		agentruntime.ErrRuntimeToolCollaborationLimitReached,
		agentruntime.ErrRuntimeToolMemberNotReady,
		agentruntime.ErrRuntimeToolDependencyUnavailable,
		agentruntime.ErrRuntimeToolLocalConnectorUnavailable,
		agentruntime.ErrRuntimeToolLocalConnectorRejected,
	} {
		if value.Code == known.Error() {
			failure = known
			break
		}
	}
	if failure == nil {
		return ErrToolCall
	}
	next, _ := agentruntime.RuntimeToolRecovery(failure)
	if value.NextAction != next {
		return ErrToolCall
	}
	return failure
}
