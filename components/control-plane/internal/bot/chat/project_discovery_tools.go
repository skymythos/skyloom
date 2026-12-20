package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const projectDiscoveryPrompt = `用户提到项目名称、别名或目录时，先用 project_lookup__v1 查询当前用户、当前 Workspace、当前执行环境中的权威绑定；不要求当前会话已绑定项目。
项目名称可以与 UUID 目录和内部 Git 仓库目录不同。用 project_repositories__v1 查看候选项目内实际 checkout；项目名称不是仓库别名，未登记的仓库别名不能凭猜测映射。
repositories 是磁盘中的实际 checkout；detachedRepositories 标出已取消项目关联的路径，不能选为新 Thread 的仓库范围。取消关联不删除磁盘代码，不能据此声称目录已删除。
matched 是唯一精确匹配；ambiguous 或 candidates 时列出候选名称、ID 和路径，并调用用户提问工具消歧。nextOffset 存在时继续分页；incomplete 或 truncated 表示证据不完整，不得断言项目或仓库不存在。归档项目须显式查询且保留归档状态。
这些工具只查询参考事实，不改变当前会话绑定、工作目录、权限或项目记忆作用域。访问文件前核对真实目录和可用权限，不把查询到的路径当作新增权限。`

// ProjectToolResolver 固定当前发起者的项目发现与 Thread 托管作用域。
type ProjectToolResolver interface {
	ResolveProjectTools(context.Context, iam.Principal, Turn) ([]agentruntime.RuntimeTool, string, error)
}

// ResolveProjectTools 冻结用户、Workspace 和 Turn；跨用户或跨 Workspace 的调用被拒绝。
// 群聊仅提供本人项目的目录事实，私人项目指令与记忆仍由独立边界拒绝。
func (a *Application) ResolveProjectTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	if !projectDiscoveryEnabled(turn) {
		return nil, "", nil
	}
	if principal.IsService() || turn.UserID != principal.SubjectID || !principal.CanAccessWorkspace(turn.WorkspaceID) {
		return nil, "", ErrForbidden
	}
	if err := validSharedGroupScope(ctx, principal, turn.WorkspaceID, turn.ConversationID); err != nil {
		return nil, "", err
	}
	definitions := []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolQuery, Name: "project_lookup", Version: "v1", Description: "按项目名称/别名、ID 或项目内绝对路径查询当前用户在当前执行环境的项目绑定。空 query 分页列举；返回唯一匹配、歧义、待确认候选或未找到。", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"query":{"type":"string","maxLength":4096},"limit":{"type":"integer","minimum":1,"maximum":20},"offset":{"type":"integer","minimum":0,"maximum":1000000},"includeArchived":{"type":"boolean"}}}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status","items","total"],"properties":{"status":{"enum":["list","matched","ambiguous","candidates","not_found"]},"items":{"type":"array","items":{"type":"object"}},"total":{"type":"integer","minimum":0},"nextOffset":{"type":"integer","minimum":0}},"additionalProperties":false}`), Timeout: 30 * time.Second, MaxOutputBytes: 128 << 10},
		{Kind: agentruntime.RuntimeToolQuery, Name: "project_repositories", Version: "v1", Description: "读取指定项目内的实际 Git checkout；可按目录名、项目相对路径或绝对路径筛选。名称不同不代表仓库缺失；正在克隆或结果截断时返回 incomplete。", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["projectId"],"properties":{"projectId":{"type":"string","minLength":1,"maxLength":200},"query":{"type":"string","maxLength":4096}}}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status","project","repositories","truncated"],"properties":{"status":{"enum":["list","matched","ambiguous","not_found","incomplete"]},"project":{"type":"object"},"repositories":{"type":"array","items":{"type":"object"}},"detachedRepositories":{"type":"array","items":{"type":"string"}},"cloneProgress":{"type":"array","items":{"type":"object"}},"truncated":{"type":"boolean"}},"additionalProperties":false}`), Timeout: 30 * time.Second, MaxOutputBytes: 128 << 10},
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.WorkspaceID != turn.WorkspaceID || call.TurnID != turn.ID {
			return nil, ErrForbidden
		}
		switch call.Name {
		case "project_lookup__v1":
			return a.lookupProjectTool(ctx, principal, turn.WorkspaceID, call.Arguments)
		case "project_repositories__v1":
			return a.projectRepositoriesTool(ctx, principal, turn.WorkspaceID, call.Arguments)
		default:
			return nil, ErrInvalid
		}
	}))
	if err != nil {
		return nil, "", err
	}
	threads, prompt, err := a.projectThreadTools(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	return gateRuntimeTools(ctx, a.toolPolicy, append(tools, threads...), strings.TrimSpace(projectDiscoveryPrompt+"\n"+prompt))
}

func (a *Application) lookupProjectTool(ctx context.Context, principal iam.Principal, workspace string, raw json.RawMessage) (json.RawMessage, error) {
	var request api.ProjectLookupRequest
	if json.Unmarshal(raw, &request) != nil {
		return nil, ErrInvalid
	}
	value, _ := json.Marshal(request)
	output, err := a.ProjectOperation(ctx, principal, api.Request{Operation: "project.lookup", WorkspaceID: workspace, Value: value})
	if err != nil {
		return nil, err
	}
	var result api.ProjectLookupResult
	if json.Unmarshal(output, &result) != nil || !validProjectLookupResult(result) {
		return nil, ErrAgentServerUnavailable
	}
	for _, project := range result.Items {
		if project.WorkspaceID != workspace || project.ID == "" || !validProjectRoot(project.RootPath) {
			return nil, ErrForbidden
		}
	}
	return json.Marshal(result)
}

// resolveProjectTools 统一各 Runtime 的装配；每次调用重新检查主体权限与轮次边界。
func (w *Worker) resolveProjectTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	if w.config.ProjectTools == nil || !projectDiscoveryEnabled(turn) {
		return nil, "", nil
	}
	tools, prompt, err := w.config.ProjectTools.ResolveProjectTools(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := make(map[string]agentruntime.RuntimeTool, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		definitions = append(definitions, definition)
		byName[definition.ProviderName()] = tool
	}
	wrapped, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		callCtx = projectDiscoveryContext(ctx, callCtx, turn.Model.LocalMachineID)
		return w.executeTurnTool(callCtx, principal, turn, byName, call)
	}))
	return wrapped, strings.TrimSpace(prompt), err
}

// 无私人记忆标记不代表项目不可见；只有已冻结群上下文和群绑定的轮次放行目录查询。
func projectDiscoveryEnabled(turn Turn) bool {
	if turn.PersonalMemorySnapshotID != SharedContextSnapshotID {
		return true
	}
	if turn.Instructions == nil {
		return false
	}
	contextReady, bindingReady := false, false
	for _, source := range turn.Instructions.Sources {
		if !source.Enabled || source.ID == "" {
			continue
		}
		switch source.Kind {
		case "group_context":
			contextReady = source.Digest != ""
		case "group_context_binding":
			bindingReady = source.Version != ""
		}
	}
	return contextReady && bindingReady
}

// projectDiscoveryContext 保留会话已解析的环境，MCP 请求不能重新选择机器。
// 空 machine 也显式固定平台环境，防止 project.get 按项目绑定跳到另一台机器。
func projectDiscoveryContext(source, target context.Context, fallbackMachine string) context.Context {
	machine, selected := executionenvironment.Selected(source)
	if !selected {
		machine = fallbackMachine
	}
	target = executionenvironment.WithMachine(target, machine)
	if constraint, ok := executionenvironment.RuntimeConstraintFromContext(source); ok {
		target = executionenvironment.WithRuntimeConstraint(target, constraint)
	}
	return target
}
