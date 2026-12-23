package workspaceagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

const (
	CancelWorkflowToolName = "cancel_workflow__v1"
	DeleteWorkflowToolName = "delete_workflow__v1"
)

// WorkflowTaskController 接受取消意图；返回 nil 不保证执行已退出。
type WorkflowTaskController interface {
	CancelTask(context.Context, string, string, string, string) error
}

// WorkflowTaskDeleter 复用 Task 生命周期的资源清理和删除合同。
type WorkflowTaskDeleter interface {
	Delete(context.Context, string, string) error
}

func (resolver *WorkflowProposalTools) managementDefinitions() []agentruntime.RuntimeToolDefinition {
	if resolver.config.Principals == nil {
		return nil
	}
	var definitions []agentruntime.RuntimeToolDefinition
	if resolver.config.TaskControl != nil {
		definitions = append(definitions, workflowManagementDefinition("cancel_workflow", "按用户要求取消当前 Workspace 的指定 Task；返回 accepted 仅代表取消请求已受理，不能声称执行已退出。plan 模式不执行，非 automatic 模式返回现有 Task 管理入口待审批。", workflowCancelInputSchema))
	}
	if resolver.config.TaskDeleter != nil {
		definitions = append(definitions, workflowManagementDefinition("delete_workflow", "仅在用户已授权删除时，删除当前 Workspace 的指定 Task 及关联执行资源和文件；不可撤销，不可用于单纯停止任务。复用正式删除服务的生命周期限制。plan 模式不执行，非 automatic 模式返回现有 Task 管理入口待审批。", workflowDeleteInputSchema))
	}
	return definitions
}

func workflowManagementDefinition(name, description, input string) agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: name, Version: "v1", Description: description, InputSchema: json.RawMessage(input), OutputSchema: json.RawMessage(workflowManagementOutputSchema), Timeout: 30 * time.Second, MaxOutputBytes: 8 << 10}
}

// manageTask 只接受当前 Turn 绑定 Workspace 的 taskId，并在调用正式服务前
// 重读身份和 ActionMode。输入取消请求 → accepted；删除成功 → deleted；
// 规划/待审批 → 无副作用。服务错误原样返回，超时不能伪造成功或自动改为删除。
func (resolver *WorkflowProposalTools) manageTask(ctx context.Context, turn Turn, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var input struct {
		WorkspaceID string `json:"workspaceId"`
		TaskID      string `json:"taskId"`
		Reason      string `json:"reason,omitempty"`
	}
	if decodeStrict(call.Arguments, &input) != nil || strings.TrimSpace(input.WorkspaceID) != turn.WorkspaceID || strings.TrimSpace(input.TaskID) == "" || len(input.TaskID) > 200 || len(input.Reason) > 2000 {
		return nil, ErrInvalid
	}
	if resolver.config.Principals == nil {
		return nil, ErrCapabilityUnavailable
	}
	principal, err := resolver.config.Principals.ResolveActivePrincipal(ctx, turn.UserID)
	if err != nil {
		return nil, err
	}
	if principal.SubjectID != turn.UserID || !principal.CanAccessWorkspace(turn.WorkspaceID) {
		return nil, ErrForbidden
	}
	input.TaskID = strings.TrimSpace(input.TaskID)
	link := fmt.Sprintf("/w/%s/tasks/%s", url.PathEscape(turn.WorkspaceID), url.PathEscape(input.TaskID))
	if call.Name == DeleteWorkflowToolName {
		// 删除入口在任务列表，删除后的详情地址也不再可用。
		link = fmt.Sprintf("/w/%s/tasks", url.PathEscape(turn.WorkspaceID))
	}
	output := map[string]any{"taskId": input.TaskID, "operation": strings.TrimSuffix(call.Name, "__v1"), "link": link}
	if turn.WorkMode == WorkModePlan {
		output["status"] = "plan_only"
		return json.Marshal(output)
	}
	settings, err := resolver.config.ActionModes.SettingsForTurn(ctx, turn.UserID, turn.WorkspaceID, turn.ConversationID, turn.ID)
	if err != nil {
		return nil, err
	}
	if settings.EffectiveMode != ActionModeAutomatic {
		output["status"] = "requires_approval"
		return json.Marshal(output)
	}
	switch call.Name {
	case CancelWorkflowToolName:
		if resolver.config.TaskControl == nil {
			return nil, ErrCapabilityUnavailable
		}
		if err = resolver.config.TaskControl.CancelTask(ctx, turn.WorkspaceID, input.TaskID, principal.SubjectID, strings.TrimSpace(input.Reason)); err != nil {
			return nil, err
		}
		output["status"] = "accepted"
	case DeleteWorkflowToolName:
		if resolver.config.TaskDeleter == nil {
			return nil, ErrCapabilityUnavailable
		}
		if err = resolver.config.TaskDeleter.Delete(ctx, turn.WorkspaceID, input.TaskID); err != nil {
			return nil, err
		}
		output["status"] = "deleted"
	default:
		return nil, agentruntime.ErrInvalidRuntimeTool
	}
	return json.Marshal(output)
}

const workflowCancelInputSchema = `{"type":"object","additionalProperties":false,"required":["taskId"],"properties":{"taskId":{"type":"string","minLength":1,"maxLength":200},"reason":{"type":"string","maxLength":2000}}}`
const workflowDeleteInputSchema = `{"type":"object","additionalProperties":false,"required":["taskId"],"properties":{"taskId":{"type":"string","minLength":1,"maxLength":200}}}`
const workflowManagementOutputSchema = `{"type":"object","additionalProperties":false,"required":["taskId","operation","status","link"],"properties":{"taskId":{"type":"string"},"operation":{"type":"string","enum":["cancel_workflow","delete_workflow"]},"status":{"type":"string","enum":["accepted","deleted","plan_only","requires_approval"]},"link":{"type":"string"}}}`
