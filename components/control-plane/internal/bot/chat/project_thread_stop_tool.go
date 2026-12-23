package workspaceagent

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func projectThreadDispatchStopDefinition() agentruntime.RuntimeToolDefinition {
	return projectThreadDefinition(agentruntime.RuntimeToolCommand, "project_thread_dispatch_stop", "请求停止原工作项的后台执行；先从dispatch_get读取当前revision与requestSha256。返回cancel_requested不表示进程已经退出，最终状态由后台回执确认。", `{"type":"object","additionalProperties":false,"required":["workItemId","operationRevision","expectedRevision","requestSha256"],"properties":{"workItemId":{"type":"string","minLength":1,"maxLength":200},"operationRevision":{"type":"integer","minimum":1},"expectedRevision":{"type":"integer","minimum":1},"requestSha256":{"type":"string","minLength":1,"maxLength":128}}}`)
}

// stopProjectThreadTool 只登记取消意图，复用后台停止与受理未知对账，不同步等待退出。
// 模型提供它已读取的版本与摘要，作用域及重试身份来自当前主会话和工具调用；
// 旧版本返回冲突，不能重新读取最新版本后替模型扩大本次取消范围。
func (a *Application) stopProjectThreadTool(ctx context.Context, principal iam.Principal, turn Turn, scope projectThreadScope, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var request ProjectThreadDispatchDecision
	if json.Unmarshal(call.Arguments, &request) != nil || request.WorkItemID == "" || request.OperationRevision == 0 || request.ExpectedRevision == 0 || request.RequestSHA256 == "" {
		return nil, ErrInvalid
	}
	key, err := threadToolKey(turn, call)
	if err != nil {
		return nil, err
	}
	request.WorkspaceID, request.ProjectID = turn.WorkspaceID, scope.project.ID
	request.ParentConversationID, request.RequestID = turn.ConversationID, key
	request.Decision = "cancel"
	operation, err := a.CancelProjectThreadDispatch(ctx, principal, request)
	if err != nil {
		return nil, err
	}
	return json.Marshal(operation)
}
