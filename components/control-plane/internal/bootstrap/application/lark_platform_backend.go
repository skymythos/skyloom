package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const (
	larkModeAssistant  = "assistant"
	larkModeFusionBot  = "fusion-bot"
	larkModeFusionTask = "fusion-task"
)

var errLarkPlatformBackendInvalid = errors.New("invalid lark platform backend")

type larkPlatformAssistantPort interface {
	Respond(context.Context, botchannel.Actor, botchannel.Session, string) (string, error)
}

type larkPlatformStreamingAssistant interface {
	RespondStreaming(context.Context, botchannel.Actor, botchannel.Session, string, func(context.Context, string) error) (string, error)
}

// larkPlatformTurnAssistant 接收持久入站幂等键，使模型的重复工具调用沿用同一业务请求。
type larkPlatformTurnAssistant interface {
	RespondTurn(context.Context, botchannel.Actor, botchannel.Session, botchannel.Input) (string, error)
}

type larkProjectService interface {
	ProjectOperation(context.Context, iam.Principal, agentconversationv1.Request) (json.RawMessage, error)
}

type larkCapabilityRegistry interface {
	List(context.Context, iam.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
	GetReleaseBundle(context.Context, iam.Principal, capabilityregistry.ReleaseBundleRequest) (capabilityregistry.ReleaseBundle, error)
}

type larkTaskService interface {
	List(context.Context, taskcontract.ListQuery) (taskcontract.ListPage, error)
	Snapshot(context.Context, string, string) (taskcontract.Snapshot, error)
	RetryCreation(context.Context, string, string) error
}

type larkTaskControl interface {
	CancelTask(context.Context, string, string, string, string) error
}

type larkDevelopmentEnvironments interface {
	List(context.Context, iam.Principal) ([]developmentenvironment.Environment, error)
}

type larkRoleAgents interface {
	List(context.Context, iam.Principal, string, string) (collaboration.ConversationState, error)
	Discover(context.Context, iam.Principal, string, string) ([]collaboration.AgentSummary, error)
	DispatchDirect(context.Context, iam.Principal, collaboration.DirectDispatchRequest) (collaboration.DirectDispatchResult, error)
	CancelDirect(context.Context, iam.Principal, string, string, string) error
	Decide(context.Context, iam.Principal, collaboration.DecisionRequest) (collaboration.Recommendation, *collaboration.Session, error)
	Leave(context.Context, iam.Principal, collaboration.LeaveRequest) (collaboration.Session, error)
	Poll(context.Context, iam.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error)
}

// larkPlatformBackendDependencies 显式列出 Bot 可调用的平台能力。
//
// 输入中的服务仍执行各自的领域授权；Backend 在每次调用前重新解析 IAM
// Principal，Session 中的资源 ID 只作定位，不能替代实时权限检查。
type larkPlatformBackendDependencies struct {
	ConsoleBase        string
	ResolveConsoleBase func(context.Context) (string, error)
	ResolveBotName     func(context.Context) string
	GroupChats         *groupChatIM
	Identity           *iam.Service
	External           larkIdentityResolver
	WorkspaceAgent     *workspaceagent.Application
	RoleAgents         larkRoleAgents
	Projects           larkProjectService
	Capabilities       larkCapabilityRegistry
	Tasks              larkTaskService
	TaskControl        larkTaskControl
	TaskCatalog        larkTaskDraftCatalog
	TaskCreator        larkTaskCreator
	Development        larkDevelopmentEnvironments
	AutomationSource   larkAutomationSource
	AgentRuns          larkAgentRuns
	Assistant          larkPlatformAssistantPort
	Now                func() time.Time
}

type larkPlatformBackend struct {
	larkPlatformBackendDependencies
}

func newLarkPlatformBackend(dependencies larkPlatformBackendDependencies) (*larkPlatformBackend, error) {
	if dependencies.Identity == nil || dependencies.WorkspaceAgent == nil || dependencies.Assistant == nil || dependencies.External.identity == nil {
		return nil, errLarkPlatformBackendInvalid
	}
	if dependencies.Now == nil {
		dependencies.Now = func() time.Time { return time.Now().UTC() }
	}
	return &larkPlatformBackend{larkPlatformBackendDependencies: dependencies}, nil
}

func (backend *larkPlatformBackend) flowRunLink(ctx context.Context, workspace, run string) (string, error) {
	base := backend.ConsoleBase
	if backend.ResolveConsoleBase != nil {
		var err error
		base, err = backend.ResolveConsoleBase(ctx)
		if err != nil {
			return "", err
		}
	}
	return conversation.FlowRunLink(base, workspace, run), nil
}

func (backend *larkPlatformBackend) Resolve(ctx context.Context, event botchannel.Event) (botchannel.Actor, error) {
	if backend == nil || backend.Identity == nil || strings.TrimSpace(event.SenderID) == "" {
		return botchannel.Actor{}, conversation.ErrForbidden
	}
	resolved, err := backend.External.ResolveExternalIdentity(ctx, conversation.ExternalIdentityRef{Provider: event.Provider, TenantID: event.TenantID, Subject: event.SenderID})
	if err != nil {
		return botchannel.Actor{}, larkAuthorizationError(err)
	}
	if resolved == nil {
		return botchannel.Actor{}, botchannel.ErrUnauthorized
	}
	principal, err := backend.Identity.ResolveActivePrincipal(ctx, resolved.SubjectID())
	if err != nil {
		return botchannel.Actor{}, larkAuthorizationError(err)
	}
	if principal.IsService() {
		return botchannel.Actor{}, botchannel.ErrUnauthorized
	}
	return botchannel.Actor{UserID: principal.SubjectID, Admin: principal.CanOperatePlatform()}, nil
}

func (backend *larkPlatformBackend) Process(ctx context.Context, actor botchannel.Actor, session botchannel.Session, input botchannel.Input) (botchannel.Result, error) {
	input.Command = botchannel.CanonicalCommand(input.Command)
	principal, err := backend.authorize(ctx, actor, session)
	if err != nil {
		return botchannel.Result{}, err
	}
	if session.Mode == "" {
		session.Mode = larkModeAssistant
	}
	result, err := backend.route(ctx, actor, session, principal, input)
	if err != nil {
		return result, err
	}
	if result.Session.Mode != larkModeAssistant || len(result.Session.History) == 0 && result.Assistant == nil {
		result.Session.PlatformAuthority = nil
	}
	return backend.attachDraftCards(ctx, principal, session, result), nil
}

func (backend *larkPlatformBackend) dispatch(ctx context.Context, actor botchannel.Actor, session botchannel.Session, principal iam.Principal, input botchannel.Input) (botchannel.Result, error) {
	command := botchannel.CanonicalCommand(input.Command)
	args := trimArgs(input.Args)
	if command == "group-admin" {
		return backend.transferGroupAdministrator(ctx, session, principal, input)
	}
	if session.WorkspaceID != "" && !principal.CanAccessWorkspace(session.WorkspaceID) && command != "workspace" && command != "assistant" {
		return botchannel.Result{}, errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	}
	if session.Mode == larkModeFusionTask && (command == "project" || command == "new" || command == "clear" || command == "skill-load" || command == "skill-unload") {
		if larkDraftActive(session) {
			return reply(session, "当前正在编辑 Task 草稿，该指令不适用。可用 /cancel 丢弃草稿，或 /assistant、/dev-machine 切换模式（草稿会保留）。"), nil
		}
		return reply(session, "当前处于 任务 模式，不能修改该 Task 的冻结会话或 Skill。请先使用 /assistant 或 /dev-machine 切换模式。"), nil
	}
	switch command {
	case "assistant":
		return backend.selectAssistant(session), nil
	case "workspace":
		return backend.selectWorkspace(session, principal, args)
	case "dev-machine":
		return backend.selectFusionBot(ctx, session, principal, args)
	case "project":
		return backend.selectProject(ctx, session, principal, args)
	case "new":
		return backend.newConversation(session)
	case "conversations":
		return backend.listSessions(ctx, session, principal, args)
	case "context":
		return backend.context(ctx, session, principal)
	case "clear":
		return backend.clear(ctx, session, principal, input.IdempotencyKey)
	case "skill-list":
		return backend.listSkills(ctx, session, principal)
	case "skill-load":
		return backend.loadSkill(ctx, session, principal, args)
	case "skill-unload":
		return backend.unloadSkill(ctx, session, principal, args, input.IdempotencyKey)
	case "cancel":
		if larkDraftActive(session) {
			return backend.discardTaskDraft(session, principal)
		}
		return backend.cancel(ctx, session, principal)
	case "retry":
		return backend.retry(ctx, session, principal, input.IdempotencyKey)
	case "result":
		return backend.result(ctx, actor, session)
	case "status":
		return backend.status(ctx, actor, session, principal)
	case "run":
		if session.Mode == larkModeFusionTask {
			return backend.runTask(ctx, session, principal, args)
		}
		return reply(session, "/run 仅用于执行 任务 草稿；当前模式没有可执行的准备项。"), nil
	case "draft":
		return backend.draftCommand(ctx, session, principal, input.Args)
	case "task":
		if len(args) > 0 && strings.EqualFold(args[0], "new") {
			return backend.openTaskDraft(ctx, session, principal)
		}
		return backend.selectTaskMode(ctx, session, principal, command, args)
	case "automations":
		return backend.selectAgentsMode(ctx, session, principal, args)
	case "":
		return backend.submit(ctx, actor, session, principal, input)
	default:
		return reply(session, "暂不支持该命令。使用 /help 查看可用命令。"), nil
	}
}

func (backend *larkPlatformBackend) transferGroupAdministrator(ctx context.Context, session botchannel.Session, principal iam.Principal, input botchannel.Input) (botchannel.Result, error) {
	args := trimArgs(input.Args)
	if len(args) != 1 {
		return reply(session, "使用 /group-admin <platform-user-id> 转交当前群管理员。"), nil
	}
	config, event := backend.External.config, input.Event
	if !session.Group || event == nil || !event.Group || session.ChatID == "" {
		return reply(session, "请在需要转交管理员的群内使用此命令。"), nil
	}
	if !groupAdministratorEventMatches(config, session, *event) {
		return botchannel.Result{}, conversation.ErrForbidden
	}
	if err := backend.GroupChats.transferAdministrator(ctx, config, principal, session.ChatID, args[0]); err != nil {
		return botchannel.Result{}, err
	}
	return reply(session, "已将当前群管理员转交给 "+args[0]+"。"), nil
}

func groupAdministratorEventMatches(config larkChannelBootstrap, session botchannel.Session, event botchannel.Event) bool {
	if event.Provider != session.Provider || event.TenantID != session.TenantID || event.ChatID != session.ChatID || event.Provider != config.Provider || event.TenantID != config.TenantID {
		return false
	}
	return event.PlatformBotID == "" || event.PlatformBotID == automation.PlatformBotConnectorID(config.OrganizationID, config.Provider, config.TenantID, config.AppID, config.Domain)
}

func (backend *larkPlatformBackend) Poll(ctx context.Context, actor botchannel.Actor, session botchannel.Session, execution botchannel.Execution) (botchannel.PollResult, error) {
	principal, err := backend.authorize(ctx, actor, session)
	if err != nil {
		return botchannel.PollResult{}, err
	}
	if execution.WorkspaceID != "" && !principal.CanAccessWorkspace(execution.WorkspaceID) {
		return botchannel.PollResult{}, errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	}
	switch execution.Kind {
	case larkExecutionAgentRun:
		return backend.pollAutomation(ctx, principal, execution)
	case "workspace-turn":
		return backend.pollWorkspaceTurn(ctx, principal, execution)
	case "workspace-turn-group":
		return backend.pollWorkspaceTurnGroup(ctx, principal, execution)
	case "task":
		return backend.pollTask(ctx, principal, execution)
	default:
		return botchannel.PollResult{Done: true, Text: "该执行类型不支持查询。"}, nil
	}
}

func (backend *larkPlatformBackend) CanDeliver(ctx context.Context, actor botchannel.Actor, session botchannel.Session) error {
	principal, err := backend.authorize(ctx, actor, session)
	if err != nil {
		return err
	}
	if session.WorkspaceID != "" && !principal.CanAccessWorkspace(session.WorkspaceID) {
		return errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	}
	if validator, ok := backend.Assistant.(platformAssistantDeliveryValidator); ok && (session.Mode == larkModeAssistant || session.Mode == "") {
		if err := validator.ValidateDelivery(ctx, actor, session); errors.Is(err, errAssistantSourceChanged) {
			return botchannel.ErrUnauthorized
		} else {
			return err
		}
	}
	return nil
}

func (backend *larkPlatformBackend) authorize(ctx context.Context, actor botchannel.Actor, session botchannel.Session) (iam.Principal, error) {
	if backend == nil || backend.Identity == nil || actor.UserID == "" || actor.UserID != session.UserID {
		return iam.Principal{}, conversation.ErrForbidden
	}
	principal, err := backend.Identity.ResolveActivePrincipal(ctx, actor.UserID)
	if err != nil {
		return iam.Principal{}, larkAuthorizationError(err)
	}
	return principal, nil
}

func larkAuthorizationError(err error) error {
	if errors.Is(err, iam.ErrAuthenticationFailed) || errors.Is(err, iam.ErrForbidden) || errors.Is(err, iam.ErrNotFound) || errors.Is(err, conversation.ErrForbidden) || errors.Is(err, conversation.ErrNotFound) {
		return errors.Join(botchannel.ErrUnauthorized, err)
	}
	return err
}

func (backend *larkPlatformBackend) selectWorkspace(session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, error) {
	workspaceIDs := larkAccessibleWorkspaceIDs(principal)
	if len(args) == 0 {
		if len(workspaceIDs) == 0 {
			return reply(session, "你当前没有可访问的 Workspace。"), nil
		}
		return reply(session, "可选 Workspace：\n- "+strings.Join(workspaceIDs, "\n- ")+"\n使用 /workspace <ID> 选择。"), nil
	}
	if !principal.CanAccessWorkspace(args[0]) {
		return reply(session, "无法访问该 Workspace。"), nil
	}
	if session.TaskDraft != nil && session.TaskDraft.WorkspaceID != args[0] && larkDraftCreating(*session.TaskDraft) {
		return reply(session, "Task 正在创建中，完成或失败前不能切换到其他 Workspace；结果会更新在草稿卡中。"), nil
	}
	session.WorkspaceID, session.ProjectID, session.ConversationID, session.MachineID, session.EnvironmentID = args[0], "", "", "", ""
	session.Mode, session.TargetID, session.RuntimeID = larkModeAssistant, "", ""
	session.Skills, session.History, session.LastExecution = nil, nil, nil
	session.ModelRef = nil
	text := "已选择 Workspace：" + args[0]
	if session.TaskDraft != nil && session.TaskDraft.WorkspaceID != args[0] {
		if session.TaskDraft.SubmittedTaskID == "" {
			text += "\n已丢弃原 Workspace 中未提交的 Task 草稿。"
		}
		session.TaskDraft = nil
	}
	return reply(session, text), nil
}

// Workspace 候选来自发言者的当前 IAM，不读取群绑定或其他群成员的选择。
func larkAccessibleWorkspaceIDs(principal iam.Principal) []string {
	ids := append([]string(nil), principal.WorkspaceIDs...)
	for _, membership := range principal.Memberships {
		ids = append(ids, membership.WorkspaceID)
	}
	return uniqueSorted(ids)
}

func (backend *larkPlatformBackend) selectFusionBot(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, error) {
	if session.WorkspaceID == "" {
		workspaces := larkAccessibleWorkspaceIDs(principal)
		if len(workspaces) != 1 {
			return backend.selectWorkspace(session, principal, nil)
		}
		session.WorkspaceID = workspaces[0]
	}
	if backend.Development == nil {
		return reply(session, "当前部署未启用开发机查询，不能在 Bot 中选择执行环境。"), nil
	}
	environments, err := backend.Development.List(ctx, principal)
	if err != nil {
		return botchannel.Result{}, err
	}
	if len(args) == 0 {
		if len(environments) == 0 {
			return reply(session, "你当前没有可用的平台开发机；本地 Machine 暂不支持从 Bot 选择。"), nil
		}
		lines := make([]string, 0, len(environments))
		for _, value := range environments {
			lines = append(lines, fmt.Sprintf("%s — %s（%s）", value.ID, value.Name, value.Status))
		}
		return reply(session, "可选平台开发机：\n- "+strings.Join(lines, "\n- ")+"\n使用 /dev-machine <开发机ID> 选择。本地 Machine 暂不支持从 Bot 选择。"), nil
	}
	selected := false
	for _, value := range environments {
		if value.ID == args[0] && larkEnvironmentUsable(value, principal.SubjectID) {
			selected = true
			break
		}
	}
	if !selected {
		return reply(session, "未找到本人可用平台开发机，或开发机需要恢复处理。"), nil
	}
	session.EnvironmentID, session.MachineID = args[0], ""
	if _, err := backend.WorkspaceAgent.ValidateAgentSession(ctx, principal, session.WorkspaceID, "assistant"); err != nil {
		return botchannel.Result{}, larkAuthorizationError(err)
	}
	session.Mode, session.TargetID, session.ConversationID = larkModeFusionBot, "assistant", ""
	session.ProjectID, session.RuntimeID, session.History, session.Skills, session.LastExecution = "", "", nil, nil, nil
	session.ModelRef = nil
	return reply(session, "已切换到 SkyBot；发送消息时会验证所选开发机并新建 SkyBot 会话。"), nil
}
