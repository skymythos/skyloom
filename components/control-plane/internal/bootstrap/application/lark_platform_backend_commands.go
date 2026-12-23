package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (backend *larkPlatformBackend) newConversation(session botchannel.Session) (botchannel.Result, error) {
	if session.ProjectID != "" && session.Mode == larkModeFusionBot {
		return reply(session, "项目内 /new 不创建额外会话，当前选择保持不变。可用 /project <ID> 返回项目主会话，或 /dev-machine 选择开发机后新建独立会话。"), nil
	}
	session.ConversationID = ""
	session.History, session.Skills, session.LastExecution = nil, nil, nil
	session.ModelRef = nil
	return reply(session, "已准备新会话，下一条消息会创建会话。"), nil
}

func (backend *larkPlatformBackend) listSessions(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, error) {
	if session.WorkspaceID == "" {
		return reply(session, "请先选择 Workspace。"), nil
	}
	values, err := backend.WorkspaceAgent.ListConversations(ctx, principal, session.WorkspaceID, workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		return botchannel.Result{}, err
	}
	if len(values) == 0 {
		return reply(session, "当前没有 SkyBot 会话。"), nil
	}
	if len(args) > 0 {
		return restoreSkyBotSession(session, values, args[0]), nil
	}
	lines := make([]string, 0, len(values))
	for _, value := range values {
		lines = append(lines, fmt.Sprintf("%s — %s", value.ID, value.Title))
	}
	return reply(session, "SkyBot 会话s：\n- "+strings.Join(lines, "\n- ")), nil
}

func restoreSkyBotSession(session botchannel.Session, values []workspaceagent.Conversation, id string) botchannel.Result {
	for _, value := range values {
		if value.ID != id || value.AgentBotID != "assistant" || value.MachineID != "" {
			continue
		}
		session.Mode, session.ConversationID = larkModeFusionBot, value.ID
		session.ProjectID, session.MachineID, session.EnvironmentID, session.RuntimeID = value.ProjectID, value.MachineID, "", value.RuntimeID
		session.TargetID, session.Skills, session.History, session.LastExecution = value.AgentBotID, nil, nil, nil
		session.ModelRef = nil
		return reply(session, "已恢复 SkyBot 会话："+value.Title)
	}
	return reply(session, "未找到当前用户在此 Workspace 的 SkyBot 会话。")
}

func (backend *larkPlatformBackend) selectAssistant(session botchannel.Session) botchannel.Result {
	session.Mode, session.WorkspaceID, session.MachineID, session.EnvironmentID, session.ProjectID = larkModeAssistant, "", "", "", ""
	session.TargetID, session.ConversationID, session.RuntimeID = "", "", ""
	session.Skills, session.History, session.LastExecution = nil, nil, nil
	session.ModelRef = nil
	text := "已返回平台助手。将以你的当前身份查询和操作有权限的平台资源；Workspace 仅用于明确操作范围。"
	if session.TaskDraft != nil && session.TaskDraft.SubmittedTaskID == "" {
		text += "\n未提交的 Task 草稿已保留；重新选择原 Workspace 后使用 /task new 恢复。"
	}
	return reply(session, text)
}

func (backend *larkPlatformBackend) context(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	skills := make([]string, 0, len(session.Skills))
	for _, skill := range session.Skills {
		skills = append(skills, skill.ID+"@"+skill.Version)
	}
	execution := "无"
	if session.LastExecution != nil {
		execution = session.LastExecution.Kind + ":" + session.LastExecution.ID
	}
	summary := fmt.Sprintf("模式：%s\nWorkspace：%s\n平台开发机：%s\n本地 Machine：%s\nProject：%s\nTarget：%s\nConversation：%s\nSkills：%s\nLastExecution：%s", chatbridge.LarkProductMode(session.Mode), emptyAs(session.WorkspaceID, "未选择"), emptyAs(session.EnvironmentID, "未选择"), emptyAs(session.MachineID, "未选择"), emptyAs(session.ProjectID, "未选择"), emptyAs(session.TargetID, "未选择"), emptyAs(session.ConversationID, "未创建"), emptyAs(strings.Join(skills, ", "), "无"), execution)
	if session.WorkspaceID == "" || session.ConversationID == "" {
		return reply(session, summary), nil
	}
	detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, session.WorkspaceID, session.ConversationID)
	if err != nil {
		return botchannel.Result{}, err
	}
	return reply(session, summary+fmt.Sprintf("\n会话 %s：%d 条消息，%d 个 Turn。", detail.Conversation.Title, len(detail.Messages), len(detail.Turns))), nil
}

func (backend *larkPlatformBackend) clear(ctx context.Context, session botchannel.Session, principal iam.Principal, key string) (botchannel.Result, error) {
	if session.WorkspaceID == "" || session.ConversationID == "" {
		session.History = nil
		session.ContextEpoch++
		return reply(session, "已清空平台助手上下文。"), nil
	}
	if strings.TrimSpace(key) == "" {
		return reply(session, "当前请求缺少幂等键，未清理上下文。"), nil
	}
	detail, err := backend.WorkspaceAgent.CleanContext(ctx, principal, workspaceagent.CleanContextRequest{WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID, IdempotencyKey: key})
	if err != nil {
		if errors.Is(err, workspaceagent.ErrConflict) {
			return reply(session, "会话仍在执行，暂时不能清理上下文。"), nil
		}
		return botchannel.Result{}, err
	}
	session.ConversationID = detail.Conversation.ID
	session.ContextEpoch++
	return reply(session, "已清理会话上下文。"), nil
}

func (backend *larkPlatformBackend) listSkills(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	if session.WorkspaceID == "" {
		return reply(session, "请先选择 Workspace。"), nil
	}
	if backend.Capabilities == nil {
		return reply(session, "当前部署未启用 Skill 查询。"), nil
	}
	values, err := backend.Capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: session.WorkspaceID, Kind: capabilityregistry.KindSkill})
	if err != nil {
		return botchannel.Result{}, err
	}
	lines := make([]string, 0)
	for _, value := range values {
		for _, release := range value.Releases {
			lines = append(lines, fmt.Sprintf("%s %s — %s", value.ID, release.Version, value.Name))
		}
	}
	if len(lines) == 0 {
		return reply(session, "当前没有可用的 Skill Release。"), nil
	}
	return reply(session, "可用 Skill Release：\n- "+strings.Join(lines, "\n- ")), nil
}

func (backend *larkPlatformBackend) loadSkill(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, error) {
	if session.WorkspaceID == "" || len(args) != 2 {
		return reply(session, "用法：/skill-load <CapabilityID> <精确版本>。"), nil
	}
	if strings.ContainsAny(args[1], "*^~<>= ") {
		return reply(session, "Skill 必须指定精确 Release 版本。"), nil
	}
	if backend.Capabilities == nil {
		return reply(session, "当前部署未启用 Skill 查询。"), nil
	}
	bundle, found := backend.lookupSkillReleaseBundle(ctx, principal, session.WorkspaceID, args[0], args[1])
	if !found {
		return reply(session, "找不到已授权的精确 Skill Release。"), nil
	}
	visible, err := backend.Capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: session.WorkspaceID, Kind: capabilityregistry.KindSkill})
	if err != nil {
		return botchannel.Result{}, err
	}
	if !capabilityContainsSkill(visible, bundle.CapabilityID) {
		return reply(session, "该 Release 不是可授权的 Skill。"), nil
	}
	return applyLoadedSkillRelease(session, args[0], args[1], bundle.Name), nil
}

func (backend *larkPlatformBackend) lookupSkillReleaseBundle(ctx context.Context, principal iam.Principal, workspaceID, capabilityID, version string) (capabilityregistry.ReleaseBundle, bool) {
	bundle, err := backend.Capabilities.GetReleaseBundle(ctx, principal, capabilityregistry.ReleaseBundleRequest{WorkspaceID: workspaceID, CapabilityID: capabilityID, Version: version})
	return bundle, err == nil
}

func capabilityContainsSkill(visible []capabilityregistry.Capability, capabilityID string) bool {
	for _, capability := range visible {
		if capability.ID == capabilityID {
			return true
		}
	}
	return false
}

func applyLoadedSkillRelease(session botchannel.Session, id, version, name string) botchannel.Result {
	for index, loaded := range session.Skills {
		if loaded.ID == id && loaded.Version == version {
			return reply(session, "该 Skill Release 已加载。")
		}
		if loaded.ID == id {
			session.Skills[index] = botchannel.Skill{ID: id, Version: version, Name: name}
			return reply(session, "已将 Skill 更新到精确 Release："+name+" "+version+"。")
		}
	}
	if len(session.Skills) >= 8 {
		return reply(session, "每个会话最多加载 8 个 Skill，请先卸载一个。")
	}
	session.Skills = append(session.Skills, botchannel.Skill{ID: id, Version: version, Name: name})
	return reply(session, "已加载 Skill："+name+" "+version+"。")
}

func (backend *larkPlatformBackend) unloadSkill(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string, key string) (botchannel.Result, error) {
	if len(args) != 1 {
		return reply(session, "用法：/skill-unload <CapabilityID>。卸载会清理当前会话历史。"), nil
	}
	index := -1
	for i, value := range session.Skills {
		if value.ID == args[0] {
			index = i
			break
		}
	}
	if index < 0 {
		return reply(session, "当前会话未加载该 Skill。"), nil
	}
	if session.ConversationID != "" {
		if strings.TrimSpace(key) == "" {
			return reply(session, "当前请求缺少幂等键，未卸载 Skill。"), nil
		}
		if _, err := backend.WorkspaceAgent.CleanContext(ctx, principal, workspaceagent.CleanContextRequest{WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID, IdempotencyKey: key}); err != nil {
			if errors.Is(err, workspaceagent.ErrConflict) {
				return reply(session, "会话仍在执行，不能卸载 Skill。请先取消或等待完成。"), nil
			}
			return botchannel.Result{}, err
		}
	}
	session.Skills = append(session.Skills[:index], session.Skills[index+1:]...)
	return reply(session, "已卸载 Skill，并清理其可能影响的当前会话上下文。"), nil
}

func (backend *larkPlatformBackend) cancel(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	if session.LastExecution == nil {
		return reply(session, "没有可取消的执行。"), nil
	}
	if session.LastExecution.Kind == "task" {
		return backend.cancelTask(ctx, session, principal)
	}
	if session.LastExecution.Kind == "workspace-turn-group" {
		return backend.cancelTurnGroup(ctx, session, principal)
	}
	detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, session.LastExecution.WorkspaceID, session.LastExecution.ConversationID)
	if err != nil {
		return botchannel.Result{}, err
	}
	turn, ok := findTurn(detail, session.LastExecution.ID)
	if !ok {
		return reply(session, "未找到该执行。"), nil
	}
	if _, _, err = backend.WorkspaceAgent.CancelTurn(ctx, principal, workspaceagent.CancelTurnRequest{WorkspaceID: session.LastExecution.WorkspaceID, ConversationID: session.LastExecution.ConversationID, TurnID: turn.ID, ExpectedRevision: turn.Revision}); err != nil {
		return botchannel.Result{}, err
	}
	return reply(session, "已取消当前执行。"), nil
}

func (backend *larkPlatformBackend) cancelTurnGroup(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	if err := validateGroupCancelTarget(session); err != nil {
		return botchannel.Result{}, err
	}
	var requested int
	var failures []string
	for _, member := range session.LastExecution.Members {
		done, canceled, name := backend.cancelSingleGroupMember(ctx, principal, member)
		if done {
			continue
		}
		if canceled {
			requested++
			continue
		}
		failures = append(failures, name)
	}
	text := fmt.Sprintf("已向 %d 位协作成员提交取消请求；执行状态将继续刷新。", requested)
	if len(failures) > 0 {
		text += " 未能确认取消：" + strings.Join(failures, "、") + "；请使用 /result 查看状态。"
	}
	return reply(session, text), nil
}

func validateGroupCancelTarget(session botchannel.Session) error {
	if session.WorkspaceID != session.LastExecution.WorkspaceID || session.ConversationID != session.LastExecution.ConversationID {
		return conversation.ErrForbidden
	}
	for _, member := range session.LastExecution.Members {
		if member.Kind != "workspace-turn" || member.WorkspaceID != session.WorkspaceID || member.ConversationID != session.ConversationID || member.ID == "" {
			return conversation.ErrConflict
		}
	}
	return nil
}

func (backend *larkPlatformBackend) cancelSingleGroupMember(ctx context.Context, principal iam.Principal, member botchannel.Execution) (alreadyDone bool, canceled bool, failedName string) {
	detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, member.WorkspaceID, member.ConversationID)
	if err != nil {
		return false, false, member.Name
	}
	turn, ok := findTurn(detail, member.ID)
	if !ok {
		return false, false, member.Name
	}
	if turn.Status != workspaceagent.TurnRunning && turn.Status != workspaceagent.TurnQueued {
		return true, false, ""
	}
	if backend.RoleAgents == nil || backend.RoleAgents.CancelDirect(ctx, principal, member.WorkspaceID, member.ConversationID, member.ID) != nil {
		return false, false, member.Name
	}
	return false, true, ""
}

func (backend *larkPlatformBackend) retry(ctx context.Context, session botchannel.Session, principal iam.Principal, key string) (botchannel.Result, error) {
	if session.LastExecution == nil {
		return reply(session, "没有可重试的执行。"), nil
	}
	switch session.LastExecution.Kind {
	case "workspace-turn-group":
		return reply(session, "请在当前控制卡重新选择需要重试的协作成员并提交指令。"), nil
	case "task":
		return backend.retryTask(ctx, session, principal)
	}
	return backend.retryWorkspaceTurn(ctx, session, principal, key)
}

func (backend *larkPlatformBackend) retryWorkspaceTurn(ctx context.Context, session botchannel.Session, principal iam.Principal, key string) (botchannel.Result, error) {
	if session.ConversationID != session.LastExecution.ConversationID || session.WorkspaceID != session.LastExecution.WorkspaceID {
		return reply(session, "只能重试当前已选择会话的最后一次执行。请先用 /conversations 恢复对应会话。"), nil
	}
	detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, session.LastExecution.WorkspaceID, session.LastExecution.ConversationID)
	if err != nil {
		return botchannel.Result{}, err
	}
	turn, ok := findTurn(detail, session.LastExecution.ID)
	if !ok || (turn.Status != workspaceagent.TurnFailed && turn.Status != workspaceagent.TurnCanceled) {
		return reply(session, "该 Turn 当前不能重试。"), nil
	}
	input := botchannel.Input{Text: turn.Text, IdempotencyKey: key}
	if input.IdempotencyKey == "" {
		input.IdempotencyKey = "lark-retry-" + turn.ID
	}
	session.WorkspaceID, session.ConversationID = session.LastExecution.WorkspaceID, session.LastExecution.ConversationID
	return backend.submitWorkspaceTurn(ctx, session, principal, input, turn.ID)
}

func (backend *larkPlatformBackend) result(ctx context.Context, actor botchannel.Actor, session botchannel.Session) (botchannel.Result, error) {
	if session.LastExecution == nil {
		return reply(session, "当前没有执行结果。"), nil
	}
	polled, err := backend.Poll(ctx, actor, session, *session.LastExecution)
	if err != nil {
		return botchannel.Result{}, err
	}
	return reply(session, polled.Text), nil
}

func (backend *larkPlatformBackend) status(ctx context.Context, actor botchannel.Actor, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	if larkDraftActive(session) {
		return reply(session, larkDraftCardBrief(*session.TaskDraft)), nil
	}
	if session.Mode == larkModeFusionTask {
		return backend.taskStatus(ctx, session, principal)
	}
	lines := []string{"模式：" + chatbridge.LarkProductMode(session.Mode), "Workspace：" + emptyAs(session.WorkspaceID, "未选择")}
	switch {
	case session.EnvironmentID != "":
		lines = append(lines, "开发机："+session.EnvironmentID)
	case session.MachineID != "":
		lines = append(lines, "机器："+session.MachineID)
	}
	if session.ProjectID != "" {
		lines = append(lines, "项目："+session.ProjectID)
	}
	if session.LastExecution == nil {
		lines = append(lines, "最近执行：无")
		return reply(session, strings.Join(lines, "\n")), nil
	}
	polled, err := backend.Poll(ctx, actor, session, *session.LastExecution)
	if err != nil {
		return botchannel.Result{}, err
	}
	if polled.Done {
		lines = append(lines, "最近执行：已结束，使用 /result 查看结果")
	} else {
		lines = append(lines, "最近执行：进行中，可使用 /cancel 取消")
	}
	return reply(session, strings.Join(lines, "\n")), nil
}
