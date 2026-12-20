package application

import (
	"context"
	"errors"
	"strings"
	"unicode"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type larkAutomationRuns interface {
	ListFlows(context.Context, iam.Principal, string) ([]agentsservice.FlowOverview, error)
	InvokeFromMessage(context.Context, iam.Principal, string, string, uint64, map[string]any, string, *automation.MessageOrigin) (automation.Run, error)
}

func (bridge *larkAgentRunBridge) ListFlows(ctx context.Context, p iam.Principal, workspace string) ([]agentsservice.FlowOverview, error) {
	if bridge == nil || bridge.service == nil {
		return nil, agentsservice.ErrUnavailable
	}
	return bridge.service.ListFlowOverviews(ctx, p, workspace)
}

// InvokeFromMessage 使用与普通 Invoke 相同的准入链路，额外冻结可信消息来源。
func (bridge *larkAgentRunBridge) InvokeFromMessage(ctx context.Context, p iam.Principal, workspace, id string, revision uint64, input map[string]any, key string, origin *automation.MessageOrigin) (automation.Run, error) {
	if bridge == nil || bridge.service == nil {
		return automation.Run{}, agentsservice.ErrUnavailable
	}
	return bridge.service.InvokeFromMessage(ctx, p, workspace, id, revision, input, key, origin)
}

// automation 只选择发布流程并传递原文，执行、去重和结果由现有 Automation/Bot 任务负责。
func (backend *larkPlatformBackend) automation(ctx context.Context, session botchannel.Session, p iam.Principal, input botchannel.Input) (botchannel.Result, error) {
	runs, ok := backend.AgentRuns.(larkAutomationRuns)
	if !ok {
		return reply(session, "当前部署未启用 Automation 启动。"), nil
	}
	raw := input.Text
	if len(input.Args) > 0 {
		raw = strings.TrimLeftFunc(input.Args[0], unicode.IsSpace)
	}
	action, rest := automationArgument(raw)
	if action == "run" && strings.HasPrefix(rest, "plan-") {
		return backend.submitAutomationPlan(ctx, p, session, strings.TrimSpace(rest), input)
	}
	switch action {
	case "cancel", "retry", "status", "result", "resolve":
		return backend.controlAutomationRun(ctx, p, session, action, rest, input)
	}
	if action == "plan" {
		raw = rest
	}
	candidates, err := listAutomationCandidates(ctx, runs, p, session.WorkspaceID)
	if err != nil {
		return botchannel.Result{}, larkAgentRunError(err)
	}
	if input.Command == "" || action != "run" && action != "plan" {
		return backend.automationFromLanguage(ctx, session, p, input, candidates, raw)
	}
	workspace, id, request, revision := selectAutomationCandidate(candidates, raw)
	if id == "" {
		return automationText(session, backend.automationOrigin(session, input), automationCandidateChoices(candidates)), nil
	}
	session.WorkspaceID = workspace
	if action == "plan" {
		return backend.prepareAutomationPlan(ctx, p, session, workspace, id, revision, request, input)
	}
	return backend.prepareAutomationRun(ctx, p, session, workspace, id, revision, request, input)
}

func (backend *larkPlatformBackend) acceptAutomationRun(ctx context.Context, session botchannel.Session, origin *automation.MessageOrigin, run automation.Run) (botchannel.Result, error) {
	link, err := backend.flowRunLink(ctx, run.WorkspaceID, run.ID)
	if err != nil {
		return botchannel.Result{}, err
	}
	session.WorkspaceID = run.WorkspaceID
	session.Mode, session.AutomationID, session.TargetID = larkModeFusionAgents, run.DefinitionID, run.ID
	session.LastExecution = &botchannel.Execution{ExternalDelivery: origin != nil, Kind: larkExecutionAgentRun, ID: run.ID, WorkspaceID: run.WorkspaceID, StartedAt: backend.Now()}
	result := automationText(session, origin, "已受理「"+larkAgentRunName(run)+"」。\n"+link)
	result.Acknowledge, result.Execution = true, session.LastExecution
	return result, nil
}

func automationArgument(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if index := strings.IndexFunc(raw, unicode.IsSpace); index >= 0 {
		return raw[:index], strings.TrimSpace(raw[index:])
	}
	return raw, ""
}

func (backend *larkPlatformBackend) automationFailure(session botchannel.Session, err error) (botchannel.Result, error) {
	if errors.Is(err, agentsservice.ErrForbidden) {
		return botchannel.Result{}, larkAgentRunError(err)
	}
	if errors.Is(err, agentsservice.ErrConflict) {
		return reply(session, "本次未启动：流程已有运行，或相同触发请求发生冲突。请使用 /automations 查看。"), nil
	}
	if errors.Is(err, agentsservice.ErrInvalid) || errors.Is(err, agentsservice.ErrInvalidInputs) {
		return reply(session, "流程输入不匹配，请确认流程已声明 request 文本参数。"), nil
	}
	if errors.Is(err, agentsservice.ErrNotFound) {
		return reply(session, "未找到可用的已发布流程。"), nil
	}
	return botchannel.Result{}, err
}

func (backend *larkPlatformBackend) pollAutomation(ctx context.Context, p iam.Principal, execution botchannel.Execution) (botchannel.PollResult, error) {
	run, err := backend.agentRun(ctx, p, execution.WorkspaceID, execution.ID)
	if err != nil {
		return botchannel.PollResult{}, err
	}
	if run.Origin != nil {
		return botchannel.PollResult{Done: true}, nil
	}
	if terminalAgentRunStatus(run.Status) {
		if run.NotificationSuppressed() {
			return botchannel.PollResult{Done: true}, nil
		}

		text := truncateRunes(larkAgentRunResult(run), 650)
		link, linkErr := backend.flowRunLink(ctx, run.WorkspaceID, run.ID)
		if linkErr != nil {
			return botchannel.PollResult{}, linkErr
		}
		if link != "" {
			text += "\n" + link
		}
		return botchannel.PollResult{Done: true, Text: text}, nil
	}
	return botchannel.PollResult{Text: larkAgentRunSummary(run)}, nil
}
