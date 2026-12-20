package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// Automations 模式复用现有 Run 查询；启动由 /automation 进入统一准入。
// 取消和恢复仍在 Console 中操作。
const (
	larkModeFusionAgents  = "fusion-agents"
	larkExecutionAgentRun = "agents-run"
	larkAgentRunListLimit = 10
	larkAgentResultLimit  = 3000
)

type larkAgentRuns interface {
	ListRuns(context.Context, iam.Principal, string) ([]automation.Run, error)
	GetRun(context.Context, iam.Principal, string, string) (automation.Run, error)
}

// larkAgentRunBridge 把 Cowork 服务交给飞书渠道。Cowork 服务在飞书控制器之后装配，
// 所以 service 字段在启动时后绑定；会话只在控制器启动后才读取它。
type larkAgentRunBridge struct{ service *agentsservice.Service }

func (bridge *larkAgentRunBridge) ListRuns(ctx context.Context, p iam.Principal, workspace string) ([]automation.Run, error) {
	if bridge == nil || bridge.service == nil {
		return nil, agentsservice.ErrUnavailable
	}
	return bridge.service.ListRuns(ctx, p, workspace)
}

func (bridge *larkAgentRunBridge) GetRun(ctx context.Context, p iam.Principal, workspace, id string) (automation.Run, error) {
	if bridge == nil || bridge.service == nil {
		return automation.Run{}, agentsservice.ErrUnavailable
	}
	return bridge.service.GetRun(ctx, p, workspace, id)
}

// RunDigest 读取运行状态摘要，只供运行卡刷新扫描判断是否变化；摘要不含运行内容，
// 刷新任务仍以卡片所有人的身份重新读取并渲染。
func (bridge *larkAgentRunBridge) RunDigest(ctx context.Context, workspace, id string) (string, error) {
	if bridge == nil || bridge.service == nil || bridge.service.Store == nil {
		return "", agentsservice.ErrUnavailable
	}
	run, err := bridge.service.Store.GetRun(ctx, workspace, id)
	if err != nil {
		return "", err
	}
	if run.WorkspaceID != workspace {
		return "", agentsservice.ErrNotFound
	}
	return larkAgentRunDigest(run), nil
}

// route 先处理 Automations 模式下的指令，其余指令交给 dispatch。
func (backend *larkPlatformBackend) route(ctx context.Context, actor botchannel.Actor, session botchannel.Session, principal iam.Principal, input botchannel.Input) (botchannel.Result, error) {
	if input.Command == "" && input.Event != nil && input.PlatformBotID != "" && (input.Event.Source != nil || session.Mode == larkModeAssistant) {
		return backend.automation(ctx, session, principal, input)
	}
	// 动作和原文分开解析，拼回后统一选择流程。
	if input.Command == "automation" && len(input.Args) == 1 && input.Text != "" {
		input.Args = []string{input.Args[0] + " " + input.Text}
	}
	if input.Command == "automation" {
		result, err := backend.automation(ctx, session, principal, input)
		result.PlainText = true
		if origin := backend.automationOrigin(session, input); origin != nil {
			result.ReplyTo, result.Threaded = origin.RootMessageID, true
		}
		return result, err
	}
	if session.Mode == larkModeFusionAgents {
		if result, handled, err := backend.agentsModeCommand(ctx, session, principal, input); handled {
			return result, err
		}
	}
	return backend.dispatch(ctx, actor, session, principal, input)
}

func (backend *larkPlatformBackend) agentsModeCommand(ctx context.Context, session botchannel.Session, principal iam.Principal, input botchannel.Input) (botchannel.Result, bool, error) {
	switch strings.ToLower(strings.TrimSpace(input.Command)) {
	case "", "status":
		result, err := backend.agentRunReply(ctx, session, principal, larkAgentRunSummary, true)
		return result, true, err
	case "result":
		result, err := backend.agentRunReply(ctx, session, principal, larkAgentRunResult, false)
		return result, true, err
	case "run", "cancel", "retry":
		return reply(session, "启动请使用 /automation run <流程名称>；取消与恢复使用 /automation cancel <RunID> 或 /automation retry <RunID>。"), true, nil
	case "project", "new", "clear", "skill-load", "skill-unload":
		return reply(session, "当前处于 Automations 模式，该指令不适用。请先使用 /assistant 或 /dev-machine 切换模式。"), true, nil
	}
	return botchannel.Result{}, false, nil
}

// agentRunReply 以文字回复运行状态或结果；card 为 true 时同时原位刷新这次运行的运行卡。
func (backend *larkPlatformBackend) agentRunReply(ctx context.Context, session botchannel.Session, principal iam.Principal, render func(automation.Run) string, card bool) (botchannel.Result, error) {
	execution := session.LastExecution
	if execution == nil || execution.Kind != larkExecutionAgentRun {
		return reply(session, "当前没有选中的运行，请使用 /automations 选择。"), nil
	}
	run, err := backend.agentRun(ctx, principal, execution.WorkspaceID, execution.ID)
	if err != nil {
		return botchannel.Result{}, err
	}

	return botchannel.Result{Session: session, Text: render(run), PlainText: true}, nil
}

func (backend *larkPlatformBackend) selectAgentsMode(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, error) {
	if session.WorkspaceID == "" {
		return reply(session, "请先选择 Workspace。"), nil
	}
	if backend.AgentRuns == nil {
		return reply(session, "当前部署未启用 Automations。"), nil
	}
	if len(args) == 0 {
		return backend.listAgentRuns(ctx, session, principal)
	}
	run, err := backend.agentRun(ctx, principal, session.WorkspaceID, args[0])
	if errors.Is(err, agentsservice.ErrNotFound) {
		return reply(session, "未找到当前 Workspace 中的运行。"), nil
	}
	if err != nil {
		return botchannel.Result{}, err
	}
	session.Mode, session.TargetID, session.ConversationID = larkModeFusionAgents, run.ID, ""
	session.ProjectID, session.RuntimeID, session.MachineID, session.EnvironmentID = "", "", "", ""
	session.History, session.Skills, session.ModelRef = nil, nil, nil
	session.LastExecution = &botchannel.Execution{Kind: larkExecutionAgentRun, ID: run.ID, WorkspaceID: run.WorkspaceID, StartedAt: backend.Now()}
	return botchannel.Result{Session: session, Text: "已选择运行：" + run.ID + "。使用 /status 或 /result 查看。", PlainText: true}, nil
}

func (backend *larkPlatformBackend) listAgentRuns(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	runs, err := backend.AgentRuns.ListRuns(ctx, principal, session.WorkspaceID)
	if err != nil {
		return botchannel.Result{}, larkAgentRunError(err)
	}
	if len(runs) == 0 {
		return reply(session, "当前 Workspace 没有 Automations 运行。请在 Console 的 Automations 页面运行编排。"), nil
	}
	if len(runs) > larkAgentRunListLimit {
		runs = runs[:larkAgentRunListLimit]
	}
	lines := make([]string, 0, len(runs))
	for _, run := range runs {
		lines = append(lines, fmt.Sprintf("%s — %s — %s — %s", run.ID, larkAgentRunName(run), larkAgentRunStatus(run.Status), larkDisplayTime(run.CreatedAt, time.Local)))
	}
	return reply(session, "最近的运行：\n- "+strings.Join(lines, "\n- ")+"\n使用 /automations <RunID> 选择，选择后用 /status 查看状态，/result 查看结果。"), nil
}

// agentRun 每次重新读取 Run；Session 中的 Run ID 只用于定位，权限由 Cowork 服务实时校验。
func (backend *larkPlatformBackend) agentRun(ctx context.Context, principal iam.Principal, workspace, id string) (automation.Run, error) {
	if backend.AgentRuns == nil {
		return automation.Run{}, agentsservice.ErrUnavailable
	}
	run, err := backend.AgentRuns.GetRun(ctx, principal, workspace, id)
	return run, larkAgentRunError(err)
}

// larkAgentRunError 把撤权映射为渠道的未授权错误，渠道因此不投递资源结果。
func larkAgentRunError(err error) error {
	if errors.Is(err, agentsservice.ErrForbidden) {
		return errors.Join(botchannel.ErrUnauthorized, err)
	}
	return err
}

func larkAgentRunName(run automation.Run) string {
	return emptyAs(run.DefinitionName, run.DefinitionID)
}

func larkAgentRunStatus(status string) string {
	switch status {
	case "queued":
		return "排队中"
	case "running":
		return "执行中"
	case "canceling":
		return "取消中"
	case automation.StatusWaiting:
		return "等待恢复"
	case "succeeded":
		return "已成功"
	case "failed":
		return "已失败"
	case "canceled":
		return "已取消"
	}
	return status
}

func larkAgentRunSummary(run automation.Run) string {
	lines := []string{
		fmt.Sprintf("运行 %s：%s", run.ID, larkAgentRunStatus(run.Status)),
		fmt.Sprintf("编排：%s（修订 %d）", larkAgentRunName(run), run.Revision),
	}
	if run.Trial {
		lines = append(lines, "类型：试运行")
	}
	if len(run.Nodes) > 0 {
		lines = append(lines, "节点：")
		for _, node := range run.Nodes {
			lines = append(lines, "- "+node.ID+"："+larkAgentRunStatus(node.Status))
		}
	}
	if run.Failure != "" {
		lines = append(lines, "失败原因："+truncateRunes(run.Failure, 300))
	}
	if terminalAgentRunStatus(run.Status) {
		lines = append(lines, "可用操作：/result 查看结果。")
	} else {
		lines = append(lines, "可用操作：/status 刷新，/result 查看已完成节点的输出。")
	}
	return strings.Join(lines, "\n")
}

// larkAgentRunResult 与运行卡共用结论优先的预览，不展示提示词、日志或环境值。
func larkAgentRunResult(run automation.Run) string {
	header := fmt.Sprintf("运行 %s（%s）：%s", run.ID, larkAgentRunName(run), larkAgentRunStatus(run.Status))
	var sections []string
	for _, node := range run.Nodes {
		if output, ok := larkNodeOutput(node, larkAgentResultLimit); ok {
			sections = append(sections, "【"+node.ID+"】\n"+output.Text)
		}
	}
	lines := []string{header}
	if run.Failure != "" {
		lines = append(lines, "失败原因："+truncateRunes(run.Failure, 300))
	}
	switch {
	case len(sections) > 0:
		lines = append(lines, truncateRunes(strings.Join(sections, "\n\n"), larkAgentResultLimit))
	case terminalAgentRunStatus(run.Status):
		lines = append(lines, "该运行没有节点输出。")
	default:
		lines = append(lines, "还没有节点完成，稍后使用 /result 再次查看。")
	}
	if !terminalAgentRunStatus(run.Status) && len(sections) > 0 {
		lines = append(lines, "运行尚未结束，以上为已完成节点的输出。")
	}
	return strings.Join(lines, "\n")
}

// larkDisplayTime 按部署时区展示时间，并带上 UTC 偏移，避免读者误判时区。
// 部署时区来自进程的 TZ（Helm 的 controlPlane.timezone）。
func larkDisplayTime(value time.Time, location *time.Location) string {
	return value.In(location).Format("2006-01-02 15:04（UTC-07:00）")
}

func terminalAgentRunStatus(status string) bool {
	return status == "succeeded" || status == "failed" || status == "canceled"
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…（内容过长已截断，完整结果请在 Console 查看）"
}
