package assistant

import (
	"context"
	"encoding/json"
	"strconv"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type assistantThreadReader interface {
	ProjectOperation(context.Context, identity.Principal, api.Request) (json.RawMessage, error)
}

func (query *PageResourceQuery) thread(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Threads == nil {
		return unavailableAssistantPageResource(request), nil
	}
	raw, err := query.Threads.ProjectOperation(ctx, principal, api.Request{Operation: api.ThreadDiagnosticOperation, WorkspaceID: request.WorkspaceID, ConversationID: request.ID})
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	var diagnosis api.ThreadDiagnostic
	if err = json.Unmarshal(raw, &diagnosis); err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	if diagnosis.ID != request.ID || diagnosis.ProjectID == "" {
		return unavailableAssistantPageResource(request), nil
	}
	category, reason := assistantThreadFailure(diagnosis)
	result := foundAssistantPageResource(request, diagnosis.Title, diagnosis.ExecutionState, strconv.FormatUint(diagnosis.ExecutionGeneration, 10), category, reason,
		"先核对 blockerCode 和本代 failedTurns；后续成功不会清除同代失败，必要时通过正式返工派发进入新代次。",
		"分别核对交付缺口与发布登记；登记与回执不是实时 Git 状态，不据此推断 JWT 过期或要求回退 main。")
	result.ThreadDiagnosis = &diagnosis
	return result, nil
}

func assistantThreadFailure(d api.ThreadDiagnostic) (string, string) {
	switch d.BlockerCode {
	case "workspace_failed":
		return "workspace_failed", "工作空间准备失败；需核对运行环境证据。"
	case "missing_delivery":
		return "missing_delivery", "缺少当前执行代次的交付证据；不等于已确认缺少 PR/MR。"
	case "changes_requested":
		return "changes_requested", "当前交付被要求返工；诊断不返回原始审阅正文。"
	case "input_required":
		return "input_required", "当前执行等待用户输入。"
	}
	switch d.ExecutionState {
	case "failed":
		return "execution_failed", "当前代次存在失败执行；检查 failedTurns 的固定错误码，最新成功不能消除同代失败。"
	case "unknown":
		return "execution_unknown", "执行状态未知；需核对权威执行证据，不推断完成或鉴权故障。"
	default:
		return "", ""
	}
}
