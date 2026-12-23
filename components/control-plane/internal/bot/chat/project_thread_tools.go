package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const projectThreadPrompt = `工具与交接契约：
- 派发参数与幂等：status=rejected 或 tool_invalid_arguments 表示未登记，修正后复用原 workItemId 和 operationRevision 重试；dispatch 返回 pending 不代表已执行，confirm_each 只生成待用户批准提案。priority 为 0..100，数值越大越优先。存在真实前置条件时 dependencies 必须绑定上游 workItemId、operationRevision、requirementsRevision 与 execution_succeeded 或 delivery_accepted；未设 inheritBaseline=true 时 dependencies 只核验前置证据、不自动合并上游代码，须在 context 明确输入来源、交付版本、准备方式（不能声称新副本天然包含上游实现）。需要下游直接基于上游交付分支继续改动时在对应依赖设 inheritBaseline=true（每次派发最多一条），upstreamDeliveries 也会自动把上游只读清单和 artifacts 挂载到下游 inputs/。仓库参数传入项目 repositories 内实际 checkout 相对路径，不猜测；仅需空工作空间时保留遗留工具 project_thread_create__v1。
- 非轮询交接：dispatch 成功持久化后，本轮完成其余独立派发即结束回复并明确正在等待，不 sleep、不轮询 Turn 或子 Thread；WorkItem 已绑定的 Thread 由派发系统负责启动，不得调用 project_thread_send__v1 手动开始、催办或重跑（仅服务未绑定 WorkItem 的人工 Thread）。
- 召回与证据核验：先用 project_work_recall__v1 按身份、标题或目标查找工作，用返回游标展开；project_thread_get__v1 精确读取已知 Thread；attention_required 只表示长期未见可信里程碑，先查证据再决策。核验交付时先用 project_thread_delivery_get__v1 核对版本、真实命令测试验证（verification）与 hasRepositoryChanges，缺 repository_snapshot 时调用 project_thread_delivery_capture__v1 补采；project_thread_review__v1 必须提交最新 deliveryId、deliveryDigest、requirementsRevision、executionGeneration 及 expectedRevision，仅 status=rejected 强制必填具体 note。`

const projectExecutionThreadRolePrompt = `当前是项目独立执行 Thread，与项目主会话和其他 Thread 隔离。你拥有当前分支与工作区内的二级规划与分支协作权，不在此处再发起项目级 Thread 派发：
- 收敛任务：围绕本次冻结的目标、范围与验收标准，在当前工作目录及 Git worktree 内完成调查、实现、测试与交付证据；
- 复杂多阶段工程：先调查代码与依赖事实，再评估使用已装配的 prepare_workflow__v1 / start_workflow__v1 / get_workflow__v1 规划并推进 Task Flow 分阶段执行；
- 分支内专职协同：需要专项把关（安全、架构或专项审查等）时，可在当前分支 worktree 内协同已配置的工作区专职 Employee，吸收审查意见并完成修正后，再向项目主会话返回清晰结论与真实核验结果以供验收。`

const projectNonCoordinatorRolePrompt = `当前是项目内的普通讨论或仓库工作会话，不是项目协调主会话，不提供后台 Thread 派发（project_thread_dispatch__v1）与看板验收能力。可在本会话直接讨论、分析或按当前工作区权限处理；若用户明确需要创建受管后台执行 Thread 并跟踪验收，请提示在项目「主会话」中发起。`

type projectThreadScope struct {
	project      api.Project
	conversation Conversation
}

func (a *Application) projectThreadTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	if _, shared := sharedGroupContext(ctx); shared || turn.PersonalMemorySnapshotID == SharedContextSnapshotID || a.turns == nil {
		return nil, "", nil
	}
	if turn.ConversationID == "" {
		return nil, "", nil
	}
	scope, err := a.projectThreadScope(ctx, principal, turn, "")
	if errors.Is(err, ErrCapabilityUnavailable) {
		rolePrompt, roleErr := a.nonCoordinatorProjectPrompt(ctx, principal, turn)
		if roleErr != nil {
			return nil, "", roleErr
		}
		return nil, rolePrompt, nil
	}
	if errors.Is(err, ErrNotFound) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	tools, err := agentruntime.NewRuntimeTools(projectThreadDefinitions(), agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return a.runProjectThreadTool(ctx, principal, turn, scope.project.ID, call)
	}))
	return tools, projectThreadPrompt, err
}

func (a *Application) nonCoordinatorProjectPrompt(ctx context.Context, principal iam.Principal, turn Turn) (string, error) {
	binding, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, turn.ConversationID)
	if err != nil {
		return "", err
	}
	if binding.Type != ConversationTypeAgentSession || binding.ProjectID == "" {
		return "", nil
	}
	if binding.ThreadID != "" {
		return projectExecutionThreadRolePrompt, nil
	}
	return projectNonCoordinatorRolePrompt, nil
}

func (a *Application) runProjectThreadTool(ctx context.Context, principal iam.Principal, turn Turn, project string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if call.WorkspaceID != turn.WorkspaceID || call.TurnID != turn.ID {
		return nil, ErrForbidden
	}
	current, err := a.projectThreadScope(ctx, principal, turn, project)
	if err != nil {
		return nil, err
	}
	if !projectThreadReadOrDispatch(call.Name) {
		if err = a.authorizeThreadCommand(ctx, principal, turn, current); err != nil {
			return nil, err
		}
	}
	output, err := a.executeProjectThreadTool(ctx, principal, turn, current, call)
	return output, projectThreadRecovery(err)
}

func projectThreadReadOrDispatch(name string) bool {
	switch name {
	case "project_thread_list__v1", "project_thread_get__v1", "project_work_recall__v1", "project_runtime_catalog__v1", "project_thread_dispatch__v1", "project_thread_dispatch_get__v1", "project_thread_delivery_get__v1":
		return true
	default:
		return false
	}
}

func (a *Application) projectThreadScope(ctx context.Context, principal iam.Principal, turn Turn, expectedProject string) (projectThreadScope, error) {
	var scope projectThreadScope
	if !validThreadPrincipal(principal, turn) {
		return scope, ErrForbidden
	}
	binding, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, turn.ConversationID)
	if err != nil {
		return scope, err
	}
	if !validThreadParent(binding, principal, turn, expectedProject) {
		return scope, ErrForbidden
	}
	// 普通助手可发现项目，但不具备项目主会话的 Thread 管理能力。
	if binding.Type != ConversationTypeAgentSession || binding.ProjectID == "" || binding.ThreadID != "" {
		return scope, ErrCapabilityUnavailable
	}
	scope.project, err = a.threadToolProject(ctx, principal, turn.WorkspaceID, binding.ProjectID)
	if err != nil {
		return scope, err
	}
	if scope.project.Kind == "repository" || scope.project.MainConversationID != turn.ConversationID {
		return scope, ErrCapabilityUnavailable
	}
	scope.conversation = binding
	return scope, nil
}

func validThreadPrincipal(principal iam.Principal, turn Turn) bool {
	return !principal.IsService() && turn.UserID == principal.SubjectID && principal.CanAccessWorkspace(turn.WorkspaceID)
}

func validThreadParent(binding Conversation, principal iam.Principal, turn Turn, project string) bool {
	return binding.UserID == principal.SubjectID && binding.WorkspaceID == turn.WorkspaceID && (project == "" || binding.ProjectID == project)
}

func (a *Application) threadToolProject(ctx context.Context, principal iam.Principal, workspace, project string) (api.Project, error) {
	var value api.Project
	raw, err := a.ProjectOperation(ctx, principal, api.Request{Operation: "project.get", WorkspaceID: workspace, ProjectID: project})
	if err != nil {
		return value, err
	}
	if json.Unmarshal(raw, &value) != nil {
		return value, ErrAgentServerUnavailable
	}
	if value.ID != project || value.UserID != principal.SubjectID || value.WorkspaceID != workspace {
		return value, ErrForbidden
	}
	return value, nil
}

func (a *Application) authorizeThreadCommand(ctx context.Context, principal iam.Principal, turn Turn, scope projectThreadScope) error {
	if normalizedWorkMode(turn.WorkMode) == WorkModePlan || scope.project.Archived {
		return ErrForbidden
	}
	mode := scope.conversation.ActionMode
	if a.actionModes != nil {
		settings, err := a.actionModes.SettingsForTurn(ctx, principal.SubjectID, turn.WorkspaceID, turn.ConversationID, turn.ID)
		if err != nil {
			return err
		}
		mode = settings.EffectiveMode
	}
	if !ValidActionMode(mode) || mode == ActionModeConfirmEach {
		return ErrForbidden
	}
	return nil
}

func threadToolKey(turn Turn, call agentruntime.RuntimeToolCall) (string, error) {
	if strings.TrimSpace(call.SourceCallID) == "" || len(call.SourceCallID) > 512 {
		return "", ErrInvalid
	}
	digest := sha256.Sum256([]byte(turn.ID + "\x00" + call.Name + "\x00" + call.SourceCallID))
	return "thread-tool-" + hex.EncodeToString(digest[:]), nil
}

func projectThreadDefinition(kind agentruntime.RuntimeToolKind, name, description, schema string) agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{Kind: kind, Name: name, Version: "v1", Description: description, InputSchema: json.RawMessage(schema), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: 2 * time.Minute, MaxOutputBytes: 256 << 10}
}

func projectThreadDefinitions() []agentruntime.RuntimeToolDefinition {
	definitions := []agentruntime.RuntimeToolDefinition{
		projectWorkRecallDefinition(),
		projectRuntimeCatalogDefinition(),
		projectThreadDispatchStopDefinition(),
		projectThreadDefinition(agentruntime.RuntimeToolCommand, "project_thread_dispatch", "可靠派发独立工作。新Thread省略runtimeId时按所选模型自动选择；用户明确指定CLI时传入runtimeId，必须与模型兼容。稳定workItemId标识目标，同操作版本重试复用；返工递增版本并复用原Thread。逐项确认模式仅生成待用户批准提案。仓库参数无效时返回status=rejected，表示没有登记派发；按返回的完整路径修正后再调用。", `{"type":"object","additionalProperties":false,"required":["workItemId","operationRevision","objective","acceptanceCriteria"],"properties":{"workItemId":{"type":"string","minLength":1,"maxLength":200},"operationRevision":{"type":"integer","minimum":1},"expectedRevision":{"type":"integer","minimum":0},"title":{"type":"string"},"objective":{"type":"string"},"context":{"type":"string"},"acceptanceCriteria":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"string","minLength":1,"maxLength":8000}},"repositories":{"type":"array","description":"项目实际 checkout 的完整相对路径，例如 repo-id/skills；从 project_repositories__v1 获取，不传仓库 ID 或父目录。省略继承项目关联仓库，空数组不选仓库。","items":{"type":"string"}},"runtimeId":{"enum":["pi","claude","codex","deepseek","qwen"]},"modelRef":{"type":"object","properties":{"gatewayId":{"type":"string"},"model":{"type":"string"}},"required":["gatewayId","model"],"additionalProperties":false},"priority":{"type":"integer","minimum":0,"maximum":100},"dependencies":{"type":"array","maxItems":64,"items":{"type":"object","additionalProperties":false,"required":["workItemId","operationRevision","requirementsRevision","condition"],"properties":{"workItemId":{"type":"string"},"operationRevision":{"type":"integer","minimum":1},"requirementsRevision":{"type":"integer","minimum":1},"condition":{"enum":["execution_succeeded","delivery_accepted"]},"inheritBaseline":{"type":"boolean"}}}},"existingThreadId":{"type":"string"}}}`),
		projectThreadDefinition(agentruntime.RuntimeToolQuery, "project_thread_dispatch_get", "查询当前主会话中的稳定业务派发。", `{"type":"object","additionalProperties":false,"required":["workItemId","operationRevision"],"properties":{"workItemId":{"type":"string"},"operationRevision":{"type":"integer","minimum":1}}}`),
		projectThreadDefinition(agentruntime.RuntimeToolCommand, "project_thread_create", "遗留接口，仅用于人工创建空独立工作空间（不启动模型）；常规后台工作请使用 project_thread_dispatch__v1。runtimeId 可选 pi、claude、codex、deepseek、qwen，省略使用 pi；modelRef 可指定兼容的个人模型，不继承主会话执行器。", `{"type":"object","additionalProperties":false,"required":["title","objective"],"properties":{"title":{"type":"string","minLength":1,"maxLength":160},"objective":{"type":"string","minLength":1,"maxLength":8000},"repositories":{"type":"array","maxItems":20,"uniqueItems":true,"items":{"type":"string","minLength":1,"maxLength":512}},"runtimeId":{"enum":["pi","claude","codex","deepseek","qwen"]},"modelRef":{"type":"object","additionalProperties":false,"required":["gatewayId","model"],"properties":{"gatewayId":{"type":"string","maxLength":200},"model":{"type":"string","maxLength":512}}}}}`),
		projectThreadDefinition(agentruntime.RuntimeToolQuery, "project_thread_list", "列出当前项目最多12项工作摘要、执行与验收状态；有nextCursor时用project_work_recall续读，不返回全量冻结上下文。", `{"type":"object","additionalProperties":false,"properties":{}}`),
		localProjectToolDefinition(native.SessionToolProjectThreadGet),
		projectThreadDefinition(agentruntime.RuntimeToolCommand, "project_thread_send", "遗留接口，仅向未绑定 WorkItem 的人工 Thread 投递消息；WorkItem 已绑定的 Thread 严禁调用，须使用 project_thread_dispatch__v1。", `{"type":"object","additionalProperties":false,"required":["threadId","text"],"properties":{"threadId":{"type":"string","minLength":1,"maxLength":200},"text":{"type":"string","minLength":1,"maxLength":8000}}}`),
		localProjectToolDefinition(native.SessionToolProjectThreadReview),
	}
	return append(definitions, projectThreadEvidenceDefinitions()...)
}
