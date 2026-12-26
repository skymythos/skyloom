package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"slices"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

func (backend *larkPlatformBackend) selectTaskMode(ctx context.Context, session botchannel.Session, principal iam.Principal, command string, args []string) (botchannel.Result, error) {
	if session.WorkspaceID == "" {
		return reply(session, "请先选择 Workspace。"), nil
	}
	if backend.Tasks == nil {
		return reply(session, "当前部署未启用 任务。"), nil
	}
	values, err := integrations.ListWorkspaceTasks(ctx, backend.Tasks, session.WorkspaceID)
	if err != nil {
		return botchannel.Result{}, err
	}
	owned := filterOwnedTasks(values, principal.SubjectID)
	if len(args) == 0 {
		return formatSelectableTasks(session, owned, command), nil
	}
	return selectOwnedTask(backend, session, owned, args[0]), nil
}

func filterOwnedTasks(values []taskcontract.Snapshot, subjectID string) []taskcontract.Snapshot {
	owned := values[:0]
	for _, value := range values {
		if value.CreatedByUserID == subjectID {
			owned = append(owned, value)
		}
	}
	return owned
}

func formatSelectableTasks(session botchannel.Session, values []taskcontract.Snapshot, command string) botchannel.Result {
	if len(values) == 0 {
		return reply(session, "当前 Workspace 没有 Task。使用 /"+command+" new 新建 Task 草稿。")
	}
	lines := make([]string, 0, len(values))
	for _, value := range values {
		lines = append(lines, fmt.Sprintf("%s — %s", value.TaskID, value.Status))
	}
	return reply(session, "可选 Task：\n- "+strings.Join(lines, "\n- ")+"\n使用 /"+command+" <TaskID> 选择，/"+command+" new 新建 Task 草稿。")
}

func selectOwnedTask(backend *larkPlatformBackend, session botchannel.Session, values []taskcontract.Snapshot, targetID string) botchannel.Result {
	for _, value := range values {
		if value.TaskID != targetID {
			continue
		}
		session.Mode, session.TargetID, session.ConversationID = larkModeFusionTask, value.TaskID, ""
		session.ProjectID, session.RuntimeID, session.MachineID, session.EnvironmentID = value.ProjectID, "", "", ""
		session.History, session.Skills = nil, nil
		session.ModelRef = nil
		startedAt := backend.Now()
		session.LastExecution = &botchannel.Execution{Kind: "task", ID: value.TaskID, WorkspaceID: value.WorkspaceID, StartedAt: startedAt}
		return reply(session, "已选择 Task："+value.TaskID)
	}
	return reply(session, "未找到当前 Workspace 中的 Task。")
}

func (backend *larkPlatformBackend) submit(ctx context.Context, actor botchannel.Actor, session botchannel.Session, principal iam.Principal, input botchannel.Input) (botchannel.Result, error) {
	if session.Mode == larkModeAssistant {
		if !session.Group && !legacyAssistantInFlight(session.AssistantTurn) {
			return backend.submitNativeAssistant(ctx, session, principal, input)
		}
		return backend.submitAssistant(ctx, actor, session, principal, input)
	}
	if larkDraftActive(session) {
		return backend.setDraftRequirement(ctx, session, principal, input.Text)
	}
	if session.Mode == larkModeFusionTask {
		return backend.taskStatus(ctx, session, principal)
	}
	return backend.submitWorkspaceTurn(ctx, session, principal, input, "")
}

func (backend *larkPlatformBackend) submitWorkspaceTurn(ctx context.Context, session botchannel.Session, principal iam.Principal, input botchannel.Input, retryID string) (botchannel.Result, error) {
	ctx, prepared, notice, err := backend.prepareWorkspaceTurnSession(ctx, session, principal, retryID)
	if err != nil {
		return botchannel.Result{}, err
	}
	if notice != "" {
		return reply(prepared, notice), nil
	}
	session = prepared
	sandboxWaking, notice, err := backend.validateSelectedTurnEnvironment(ctx, session, principal)
	if err != nil {
		return botchannel.Result{}, err
	}
	if notice != "" {
		return reply(session, notice), nil
	}
	req := buildWorkspaceTurnRequest(session, input, retryID)
	eventProvider := ""
	if input.Event != nil {
		eventProvider = input.Event.Provider
	}
	req.MCPSelection = integrations.AutoLarkSelectionForPlatformTurn(ctx, backend.WorkspaceAgent, principal, session.WorkspaceID, session.Provider, eventProvider, backend.External.config.Provider, session.Group, req.MCPSelection)
	accepted, err := backend.WorkspaceAgent.SubmitTurn(backend.withChannelBotName(ctx), principal, req)
	if err != nil {
		if errors.Is(err, workspaceagent.ErrSandboxRecoveryRequired) {
			return reply(session, "个人开发沙箱需要恢复或清理，请前往控制台个人沙箱设置处理。"), nil
		}
		return botchannel.Result{}, err
	}
	return backend.finalizeSubmittedTurn(ctx, session, principal, accepted, sandboxWaking), nil
}

func (backend *larkPlatformBackend) prepareWorkspaceTurnSession(ctx context.Context, session botchannel.Session, principal iam.Principal, retryID string) (context.Context, botchannel.Session, string, error) {
	if session.Mode == larkModeAssistant && !session.Group {
		prepared, err := backend.prepareNativeAssistant(ctx, session, principal, retryID)
		if err != nil {
			return ctx, session, "", err
		}
		session = prepared
		ctx = executionenvironment.WithMachine(ctx, "")
	}
	if session.Mode == larkModeFusionBot && session.ProjectID != "" {
		ctx = executionenvironment.WithMachine(ctx, "")
		prepared, err := backend.prepareSkyBotProjectMain(ctx, session, principal)
		if errors.Is(err, workspaceagent.ErrNotFound) || errors.Is(err, workspaceagent.ErrConflict) {
			return ctx, session, "当前 SkyBot 项目或所选会话已不可用，请重新使用 /project 选择项目，或 /conversations 选择会话。", nil
		}
		if err != nil {
			return ctx, session, "", err
		}
		session = prepared
	}
	if session.WorkspaceID == "" {
		return ctx, session, "请先选择 Workspace，或 /clear 后使用平台助手。", nil
	}
	return ctx, session, "", nil
}

func (backend *larkPlatformBackend) validateSelectedTurnEnvironment(ctx context.Context, session botchannel.Session, principal iam.Principal) (bool, string, error) {
	if session.EnvironmentID == "" {
		return false, "", nil
	}
	if backend.Development == nil {
		return false, "无法重新验证所选平台开发机，请重新选择。", nil
	}
	environments, err := backend.Development.List(ctx, principal)
	if err != nil {
		return false, "", err
	}
	for _, value := range environments {
		if value.ID == session.EnvironmentID && larkEnvironmentUsable(value, principal.SubjectID) {
			return !value.Ready, "", nil
		}
	}
	return false, "所选平台开发机已不可用，请重新使用 /dev-machine 选择或前往控制台恢复。", nil
}

func buildWorkspaceTurnRequest(session botchannel.Session, input botchannel.Input, retryID string) workspaceagent.SubmitTurnRequest {
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: session.WorkspaceID, ProjectID: session.ProjectID, ConversationID: session.ConversationID, Text: input.Text, IdempotencyKey: input.IdempotencyKey, ConversationType: workspaceagent.ConversationTypeAssistantChat, RetryTurnID: retryID}
	if nativePlatformSession(session) {
		request.ConversationType, request.AgentBotID, request.RuntimeID = workspaceagent.ConversationTypeAgentSession, "assistant", session.RuntimeID
		if session.ModelRef != nil {
			request.ModelRef = &workspaceagent.ModelRef{GatewayID: session.ModelRef.GatewayID, Model: session.ModelRef.Model}
		}
	}
	for _, skill := range session.Skills {
		request.SkillReferences = append(request.SkillReferences, workspaceagent.SkillReference{CapabilityID: skill.ID, ReleaseVersion: skill.Version, Name: skill.Name})
	}
	return request
}

func (backend *larkPlatformBackend) finalizeSubmittedTurn(ctx context.Context, session botchannel.Session, principal iam.Principal, accepted workspaceagent.Acceptance, sandboxWaking bool) botchannel.Result {
	session.ConversationID, session.RuntimeID, session.MachineID = accepted.Conversation.ID, accepted.Conversation.RuntimeID, accepted.Conversation.MachineID
	execution := &botchannel.Execution{Kind: "workspace-turn", ID: accepted.Turn.ID, ConversationID: accepted.Conversation.ID, WorkspaceID: accepted.Conversation.WorkspaceID, MachineID: accepted.Conversation.MachineID, StartedAt: backend.Now()}
	session.LastExecution = execution
	if nativePlatformSession(session) && !sandboxWaking && backend.Development != nil && accepted.Turn.Status == workspaceagent.TurnQueued {
		if environments, listErr := backend.Development.List(ctx, principal); listErr == nil {
			sandboxWaking = larkPersonalSandboxWaking(environments, principal.SubjectID)
		}
	}
	replyText := "已提交执行。"
	if sandboxWaking {
		replyText = "个人开发沙箱正在唤醒，已为您排队执行，就绪后将自动开始。"
	}
	return botchannel.Result{Session: session, Text: replyText, Execution: execution}
}

func (backend *larkPlatformBackend) withChannelBotName(ctx context.Context) context.Context {
	if backend == nil {
		return chatbridge.WithIMTurnContext(ctx, nil)
	}
	return chatbridge.WithIMTurnContext(ctx, backend.ResolveBotName)
}

func larkEnvironmentUsable(value developmentenvironment.Environment, ownerID string) bool {
	if value.OwnerID != ownerID || value.DeletedAt != nil {
		return false
	}
	switch value.Status {
	case developmentenvironment.StatusDeleted, developmentenvironment.StatusRecoveryFailed, developmentenvironment.StatusLegacyUnrecoverable:
		return false
	}
	if value.LegacyMigrationStatus == developmentenvironment.StatusLegacyUnrecoverable {
		return false
	}
	if value.Ready {
		return true
	}
	return value.DesiredState == developmentenvironment.DesiredStopped ||
		value.Status == developmentenvironment.StatusStopped ||
		value.Status == developmentenvironment.StatusCreating ||
		value.Status == developmentenvironment.StatusStarting ||
		value.Status == "pending"
}

func larkPersonalSandboxWaking(environments []developmentenvironment.Environment, ownerID string) bool {
	for _, value := range environments {
		if value.OwnerID != ownerID || value.DeletedAt != nil {
			continue
		}
		if value.Ready {
			return false
		}
	}
	return true
}

func (backend *larkPlatformBackend) pollWorkspaceTurn(ctx context.Context, principal iam.Principal, execution botchannel.Execution) (botchannel.PollResult, error) {
	detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, execution.WorkspaceID, execution.ConversationID)
	if err != nil {
		return botchannel.PollResult{}, err
	}
	turn, ok := findTurn(detail, execution.ID)
	if !ok {
		return botchannel.PollResult{Done: true, Text: "未找到执行记录。"}, nil
	}
	detail, turn, err = backend.refreshRunningRoleTurn(ctx, principal, execution, detail, turn)
	if err != nil {
		return botchannel.PollResult{}, err
	}
	return formatPolledWorkspaceTurn(detail, turn), nil
}

func (backend *larkPlatformBackend) refreshRunningRoleTurn(ctx context.Context, principal iam.Principal, execution botchannel.Execution, detail workspaceagent.ConversationDetail, turn workspaceagent.Turn) (workspaceagent.ConversationDetail, workspaceagent.Turn, error) {
	if turn.Status != workspaceagent.TurnRunning {
		return detail, turn, nil
	}
	advanced, err := backend.advancePlatformRoleTurn(ctx, principal, execution, detail)
	if err != nil || !advanced {
		return detail, turn, err
	}
	detail, err = backend.WorkspaceAgent.GetConversation(ctx, principal, execution.WorkspaceID, execution.ConversationID)
	if err != nil {
		return detail, turn, err
	}
	refreshed, ok := findTurn(detail, execution.ID)
	if !ok {
		return detail, turn, conversation.ErrNotFound
	}
	return detail, refreshed, nil
}

func formatPolledWorkspaceTurn(detail workspaceagent.ConversationDetail, turn workspaceagent.Turn) botchannel.PollResult {
	switch turn.Status {
	case workspaceagent.TurnQueued, workspaceagent.TurnRunning:
		candidate := conversation.ProgressCandidate{TurnID: turn.ID}
		projectLarkChatEvents(&candidate, detail.Events)
		if strings.TrimSpace(candidate.Answer) != "" {
			return botchannel.PollResult{Text: candidate.Answer}
		}
		return botchannel.PollResult{Text: "执行中…"}
	case workspaceagent.TurnSucceeded:
		for _, message := range slices.Backward(detail.Messages) {
			if message.TurnID == turn.ID && message.Role == "assistant" {
				return botchannel.PollResult{Done: true, Text: message.Text}
			}
		}
		return botchannel.PollResult{Done: true, Text: "执行已完成，但没有可投递的回答。"}
	case workspaceagent.TurnCanceled:
		return botchannel.PollResult{Done: true, Text: "执行已取消。"}
	default:
		return botchannel.PollResult{Done: true, Text: "执行失败：" + safeFailure(turn.FailureMessage)}
	}
}

// pollWorkspaceTurnGroup 汇总一次批量派发的持久 Turn。每个成员按原有单 Turn 路径推进，
// 直到全部终态才结束聚合轮询；单个失败不会遮蔽其他成员的结果。
func (backend *larkPlatformBackend) pollWorkspaceTurnGroup(ctx context.Context, principal iam.Principal, execution botchannel.Execution) (botchannel.PollResult, error) {
	return aggregatePlatformMemberTurns(ctx, execution, func(ctx context.Context, member botchannel.Execution) (botchannel.PollResult, error) {
		return backend.pollWorkspaceTurn(ctx, principal, member)
	})
}

func aggregatePlatformMemberTurns(ctx context.Context, execution botchannel.Execution, poll func(context.Context, botchannel.Execution) (botchannel.PollResult, error)) (botchannel.PollResult, error) {
	if err := validateMemberTurnGroup(execution); err != nil {
		return botchannel.PollResult{}, err
	}
	var lines []string
	allDone := true
	for _, member := range execution.Members {
		result, err := poll(ctx, member)
		if err != nil {
			return botchannel.PollResult{}, err
		}
		allDone = allDone && result.Done
		lines = append(lines, emptyAs(member.Name, "协作成员")+"："+result.Text)
	}
	if execution.Notice != "" {
		lines = append(lines, execution.Notice)
	}
	return botchannel.PollResult{Done: allDone, Text: strings.Join(lines, "\n")}, nil
}

func validateMemberTurnGroup(execution botchannel.Execution) error {
	if len(execution.Members) == 0 || len(execution.Members) > 100 {
		return conversation.ErrInvalid
	}
	for _, member := range execution.Members {
		if member.Kind != "workspace-turn" || member.ID == "" || member.WorkspaceID != execution.WorkspaceID || member.ConversationID != execution.ConversationID {
			return conversation.ErrConflict
		}
	}
	return nil
}

func reply(session botchannel.Session, text string) botchannel.Result {
	return botchannel.Result{Session: session, Text: text}
}

func trimArgs(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}

func uniqueSorted(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			seen[value] = struct{}{}
		}
	}
	for value := range seen {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func findTurn(detail workspaceagent.ConversationDetail, id string) (workspaceagent.Turn, bool) {
	for _, turn := range detail.Turns {
		if turn.ID == id {
			return turn, true
		}
	}
	return workspaceagent.Turn{}, false
}

func safeFailure(_ string) string {
	return "请稍后重试，或在 Console 中按 Turn ID 查看安全诊断。"
}

func emptyAs(value, fallback string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return fallback
}
