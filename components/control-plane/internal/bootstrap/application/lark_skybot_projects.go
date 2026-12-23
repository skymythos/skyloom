package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (backend *larkPlatformBackend) selectProject(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, error) {
	if session.WorkspaceID == "" {
		workspaces := larkAccessibleWorkspaceIDs(principal)
		if len(workspaces) != 1 {
			return backend.selectWorkspace(session, principal, nil)
		}
		session.WorkspaceID = workspaces[0]
	}
	if !principal.CanAccessWorkspace(session.WorkspaceID) {
		return botchannel.Result{}, workspaceagent.ErrForbidden
	}
	if len(args) > 1 {
		return reply(session, "用法：/project <ID> 选择 SkyBot 项目；/project 查看项目。"), nil
	}
	projects, err := backend.listSkyBotProjects(ctx, principal, session.WorkspaceID)
	if err != nil {
		return botchannel.Result{}, err
	}
	if len(args) == 0 {
		return reply(session, larkSkyBotProjectList(projects)), nil
	}
	for _, project := range projects {
		if project.ID == args[0] {
			return backend.selectSkyBotProject(ctx, session, principal, project)
		}
	}
	return reply(session, "未找到当前用户在此 Workspace 中可访问的 SkyBot 项目。"), nil
}

func (backend *larkPlatformBackend) listSkyBotProjects(ctx context.Context, principal iam.Principal, workspace string) ([]api.Project, error) {
	if backend.Projects == nil {
		return nil, workspaceagent.ErrCapabilityUnavailable
	}
	raw, err := backend.Projects.ProjectOperation(executionenvironment.WithMachine(ctx, ""), principal, api.Request{Operation: "project.list", WorkspaceID: workspace})
	if err != nil {
		return nil, err
	}
	var projects []api.Project
	if err = json.Unmarshal(raw, &projects); err != nil {
		return nil, err
	}
	active := make([]api.Project, 0, len(projects))
	for _, project := range projects {
		if project.UserID != principal.SubjectID || project.WorkspaceID != workspace || project.ID == "" {
			return nil, workspaceagent.ErrForbidden
		}
		if !project.Archived {
			active = append(active, project)
		}
	}
	return active, nil
}

func larkSkyBotProjectList(projects []api.Project) string {
	if len(projects) == 0 {
		return "当前 Workspace 没有可用的 SkyBot 项目。"
	}
	lines := make([]string, 0, len(projects))
	for _, project := range projects {
		lines = append(lines, fmt.Sprintf("%s — %s", project.ID, project.Name))
	}
	return "SkyBot 项目：\n- " + strings.Join(lines, "\n- ") + "\n使用 /project <ID> 进入项目主会话。"
}

func (backend *larkPlatformBackend) selectSkyBotProject(ctx context.Context, session botchannel.Session, principal iam.Principal, project api.Project) (botchannel.Result, error) {
	var main workspaceagent.Conversation
	if project.MainConversationID != "" {
		var err error
		main, err = backend.skyBotProjectMain(ctx, principal, project, project.MainConversationID)
		if err != nil {
			return botchannel.Result{}, err
		}
	}
	session.Mode, session.TargetID = larkModeFusionBot, "assistant"
	session.ProjectID, session.ConversationID, session.RuntimeID = project.ID, main.ID, main.RuntimeID
	session.MachineID, session.EnvironmentID = "", ""
	session.History, session.Skills, session.LastExecution, session.ModelRef = nil, nil, nil, nil
	return reply(session, "已进入 SkyBot 项目："+project.Name+"。发送消息将继续项目主会话。"), nil
}

func (backend *larkPlatformBackend) readSkyBotProject(ctx context.Context, principal iam.Principal, workspace, id string) (api.Project, error) {
	if backend.Projects == nil {
		return api.Project{}, workspaceagent.ErrCapabilityUnavailable
	}
	raw, err := backend.Projects.ProjectOperation(executionenvironment.WithMachine(ctx, ""), principal, api.Request{Operation: "project.get", WorkspaceID: workspace, ProjectID: id})
	if err != nil {
		return api.Project{}, fmt.Errorf("读取 SkyBot 项目失败，请重新使用 /project 选择项目: %w", err)
	}
	var project api.Project
	if err = json.Unmarshal(raw, &project); err != nil {
		return project, err
	}
	if project.UserID != principal.SubjectID || project.WorkspaceID != workspace || project.ID != id {
		return project, workspaceagent.ErrForbidden
	}
	if project.Archived {
		return project, workspaceagent.ErrConflict
	}
	return project, nil
}

// prepareSkyBotProjectMain 每次发消息重读 Runner 权威项目；显式恢复的子会话保持精确目标。
// /project 选择的空目标首次发送才准备固定主会话，使用与 Console 相同的稳定键收敛冲突。
func (backend *larkPlatformBackend) prepareSkyBotProjectMain(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Session, error) {
	ctx = executionenvironment.WithMachine(ctx, "")
	project, err := backend.readSkyBotProject(ctx, principal, session.WorkspaceID, session.ProjectID)
	if err != nil {
		return session, err
	}
	if session.ConversationID != "" && session.ConversationID != project.MainConversationID {
		selected, selectedErr := backend.skyBotProjectConversation(ctx, principal, project, session.ConversationID)
		if selectedErr != nil {
			return session, selectedErr
		}
		if project.MainConversationID != "" || !validSkyBotProjectMain(selected, principal, project) {
			session.RuntimeID, session.TargetID = selected.RuntimeID, "assistant"
			session.MachineID, session.EnvironmentID = "", ""
			return session, nil
		}
	}
	id := project.MainConversationID
	if id == "" {
		id, err = backend.prepareUnboundSkyBotMain(ctx, principal, project, session.RuntimeID)
		if err != nil {
			return session, err
		}
	}
	main, err := backend.skyBotProjectMain(ctx, principal, project, id)
	if err != nil {
		return session, err
	}
	session.ConversationID, session.RuntimeID, session.TargetID = main.ID, main.RuntimeID, "assistant"
	session.MachineID, session.EnvironmentID = "", ""
	return session, nil
}

func (backend *larkPlatformBackend) prepareUnboundSkyBotMain(ctx context.Context, principal iam.Principal, project api.Project, runtime string) (string, error) {
	conversations, err := backend.WorkspaceAgent.ListConversations(ctx, principal, project.WorkspaceID, workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		return "", err
	}
	sort.Slice(conversations, func(i, j int) bool {
		if conversations[i].CreatedAt.Equal(conversations[j].CreatedAt) {
			return conversations[i].ID < conversations[j].ID
		}
		return conversations[i].CreatedAt.Before(conversations[j].CreatedAt)
	})
	id := ""
	for _, candidate := range conversations {
		if validSkyBotProjectMain(candidate, principal, project) {
			id = candidate.ID
			break
		}
	}
	if id == "" {
		prepared, prepareErr := backend.WorkspaceAgent.PrepareConversation(ctx, principal, workspaceagent.PrepareConversationRequest{WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "project-main:" + project.ID, RuntimeID: runtime})
		if prepareErr != nil {
			if errors.Is(prepareErr, workspaceagent.ErrConflict) {
				return backend.skyBotMainConflictWinner(ctx, principal, project, prepareErr)
			}
			return "", prepareErr
		}
		id = prepared.Conversation.ID
	}
	if _, err = backend.skyBotProjectMain(ctx, principal, project, id); err != nil {
		return "", err
	}
	return backend.bindSkyBotProjectMain(ctx, principal, project, id)
}

func (backend *larkPlatformBackend) bindSkyBotProjectMain(ctx context.Context, principal iam.Principal, project api.Project, id string) (string, error) {
	value, err := json.Marshal(map[string]string{"conversationId": id})
	if err != nil {
		return "", err
	}
	_, err = backend.Projects.ProjectOperation(ctx, principal, api.Request{Operation: "project.main.bind", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "project-main:" + project.ID + ":" + id, Value: value})
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, workspaceagent.ErrConflict) {
		return "", err
	}
	return backend.skyBotMainConflictWinner(ctx, principal, project, err)
}

func (backend *larkPlatformBackend) skyBotMainConflictWinner(ctx context.Context, principal iam.Principal, project api.Project, conflict error) (string, error) {
	current, readErr := backend.readSkyBotProject(ctx, principal, project.WorkspaceID, project.ID)
	if readErr != nil {
		return "", readErr
	}
	if current.MainConversationID == "" {
		return "", conflict
	}
	return current.MainConversationID, nil
}

func (backend *larkPlatformBackend) skyBotProjectMain(ctx context.Context, principal iam.Principal, project api.Project, id string) (workspaceagent.Conversation, error) {
	value, err := backend.skyBotProjectConversation(ctx, principal, project, id)
	if err != nil {
		return workspaceagent.Conversation{}, err
	}
	if !validSkyBotProjectMain(value, principal, project) {
		return workspaceagent.Conversation{}, workspaceagent.ErrConflict
	}
	return value, nil
}

func (backend *larkPlatformBackend) skyBotProjectConversation(ctx context.Context, principal iam.Principal, project api.Project, id string) (workspaceagent.Conversation, error) {
	detail, err := backend.WorkspaceAgent.GetConversation(executionenvironment.WithMachine(ctx, ""), principal, project.WorkspaceID, id)
	if err != nil {
		return workspaceagent.Conversation{}, err
	}
	if detail.Conversation.ID != id || !validSkyBotProjectConversation(detail.Conversation, principal, project) {
		return workspaceagent.Conversation{}, workspaceagent.ErrConflict
	}
	return detail.Conversation, nil
}

func validSkyBotProjectMain(value workspaceagent.Conversation, principal iam.Principal, project api.Project) bool {
	return validSkyBotProjectConversation(value, principal, project) && value.ProjectRole != "discussion" && value.ThreadID == "" && value.ParentConversationID == ""
}

func validSkyBotProjectConversation(value workspaceagent.Conversation, principal iam.Principal, project api.Project) bool {
	return value.ID != "" && value.UserID == principal.SubjectID && value.WorkspaceID == project.WorkspaceID &&
		value.ProjectID == project.ID && value.Type == workspaceagent.ConversationTypeAgentSession &&
		value.MachineID == ""
}
