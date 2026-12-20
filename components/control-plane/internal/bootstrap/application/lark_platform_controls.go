package application

import (
	"context"
	"encoding/json"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	questions "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// ValidateQuestionAnswer 在回调入队前仅验证表单形状，不读取会话或写入问题。
// 执行阶段仍以持久 Question.Schema 重新校验，防止卡片 Schema 成为授权事实。
func (backend *larkPlatformBackend) ValidateQuestionAnswer(schema, answers json.RawMessage) error {
	_, err := conversation.NormalizeQuestionAnswers(schema, answers)
	return err
}

// ProjectConversation 只投影当前身份能读取的平台会话事实。卡片上的模型、成员和
// 问题 ID 均为显示与选择值，后续 ProcessControl 会重新鉴权并查询领域服务。
func (backend *larkPlatformBackend) ProjectConversation(ctx context.Context, actor botchannel.Actor, session botchannel.Session, execution *botchannel.Execution) (botchannel.ConversationViews, error) {
	principal, err := backend.authorize(ctx, actor, session)
	if err != nil {
		return botchannel.ConversationViews{}, err
	}
	control := &imgateway.SessionControlView{
		Revision: session.Revision, Mode: emptyAs(session.Mode, larkModeAssistant),
		Target: session.TargetID, ConversationID: session.ConversationID,
		CanNew:   session.Mode != larkModeFusionTask,
		CanClear: session.Mode != larkModeFusionTask,
	}
	if session.ModelRef != nil {
		control.Model = &imgateway.ModelRef{GatewayID: session.ModelRef.GatewayID, Model: session.ModelRef.Model}
	}
	views := botchannel.ConversationViews{Control: control}
	if session.Mode == larkModeFusionBot && session.WorkspaceID != "" {
		if err := backend.projectFusionControls(ctx, principal, session, control); err != nil {
			return botchannel.ConversationViews{}, err
		}
	}
	if execution == nil {
		if nativePlatformSession(session) && session.WorkspaceID != "" && session.ConversationID != "" {
			items, err := backend.WorkspaceAgent.ListUserQuestions(ctx, principal, session.WorkspaceID, session.ConversationID)
			if err != nil {
				return botchannel.ConversationViews{}, larkActionError(err)
			}
			views.Questions = projectPendingPlatformQuestions(items, control.Members)
		}
		return views, nil
	}
	if execution.Kind != "workspace-turn" {
		if execution.Kind == "workspace-turn-group" {
			if execution.WorkspaceID != session.WorkspaceID || execution.ConversationID != session.ConversationID || len(execution.Members) == 0 {
				return botchannel.ConversationViews{}, conversation.ErrConflict
			}
			detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, execution.WorkspaceID, execution.ConversationID)
			if err != nil {
				return botchannel.ConversationViews{}, larkActionError(err)
			}
			state := string(workspaceagent.TurnSucceeded)
			for _, member := range execution.Members {
				if member.Kind != "workspace-turn" || member.WorkspaceID != execution.WorkspaceID || member.ConversationID != execution.ConversationID {
					return botchannel.ConversationViews{}, conversation.ErrConflict
				}
				turn, ok := findTurn(detail, member.ID)
				if !ok {
					return botchannel.ConversationViews{}, conversation.ErrNotFound
				}
				if turn.Status == workspaceagent.TurnRunning || turn.Status == workspaceagent.TurnQueued {
					state = string(workspaceagent.TurnRunning)
				} else if state != string(workspaceagent.TurnRunning) && turn.Status != workspaceagent.TurnSucceeded {
					state = string(workspaceagent.TurnFailed)
				}
			}
			views.Answer = &imgateway.AnswerView{Agent: "协作成员", State: state, TurnID: execution.ID}
			items, err := backend.WorkspaceAgent.ListUserQuestions(ctx, principal, execution.WorkspaceID, execution.ConversationID)
			if err != nil {
				return botchannel.ConversationViews{}, larkActionError(err)
			}
			views.Questions = projectGroupPlatformQuestions(items, control.Members, execution.Members)
		}
		return views, nil
	}
	if execution.WorkspaceID != session.WorkspaceID || execution.ConversationID != session.ConversationID || execution.ID == "" {
		return botchannel.ConversationViews{}, conversation.ErrConflict
	}
	detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, execution.WorkspaceID, execution.ConversationID)
	if err != nil {
		return botchannel.ConversationViews{}, larkActionError(err)
	}
	turn, ok := findTurn(detail, execution.ID)
	if !ok {
		return botchannel.ConversationViews{}, conversation.ErrNotFound
	}
	agent := "SkyBot"
	for _, message := range detail.Messages {
		if message.TurnID == turn.ID && message.Recipient != nil && message.Recipient.Kind == "role_agent" {
			agent = message.Recipient.DisplayName
			break
		}
	}
	views.Answer = &imgateway.AnswerView{Agent: agent, Model: turn.Model.LogicalModel, State: string(turn.Status), TurnID: turn.ID}
	items, err := listPlatformUserQuestions(ctx, backend.WorkspaceAgent, principal, *execution)
	if err != nil {
		return botchannel.ConversationViews{}, err
	}
	views.Questions = projectPlatformQuestions(items, control.Members, execution.ID)
	return views, nil
}

func (backend *larkPlatformBackend) projectFusionControls(ctx context.Context, principal iam.Principal, session botchannel.Session, control *imgateway.SessionControlView) error {
	models, err := backend.availablePlatformModels(ctx, principal, session)
	if err != nil {
		if platformControlAuthorizationError(err) {
			return err
		}
		control.Notice = "模型目录暂不可用；已提交的执行仍按冻结模型继续。"
	}
	for _, model := range models.Models {
		control.Models = append(control.Models, imgateway.ModelOption{ID: platformControlOptionID(model.ModelRef.GatewayID, model.ModelRef.Model), Label: model.DisplayName, Ref: imgateway.ModelRef{GatewayID: model.ModelRef.GatewayID, Model: model.ModelRef.Model}})
	}
	if control.Model == nil && models.DefaultModelRef != nil {
		control.Model = &imgateway.ModelRef{GatewayID: models.DefaultModelRef.GatewayID, Model: models.DefaultModelRef.Model}
	}
	if err == nil && session.ModelRef != nil {
		found := false
		for _, option := range control.Models {
			if option.Ref == *session.ModelRef {
				found = true
				break
			}
		}
		if !found {
			control.Notice = "所选模型已不可用，请重新选择后再提交。"
		}
	}
	if backend.RoleAgents != nil {
		agents, err := backend.RoleAgents.Discover(ctx, principal, session.WorkspaceID, "")
		if err != nil {
			if platformControlAuthorizationError(err) {
				return larkRoleActionError(err)
			}
			control.Notice = "协作目录暂不可用；已加入成员和执行仍可查看。"
		} else {
			for _, agent := range agents {
				if agent.ExecutionKind == assetlibrary.AgentExecutionManagedRole {
					control.Agents = append(control.Agents, imgateway.AgentOption{ID: platformControlOptionID(agent.AssetID, agent.LatestVersion), Name: agent.DisplayName})
				}
			}
		}
	}
	if session.ConversationID == "" {
		if control.Notice == "" {
			control.Notice = "发送首条消息后可查看会话上下文；明确派发时会先准备 Agent 会话。"
		}
		return nil
	}
	detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, session.WorkspaceID, session.ConversationID)
	if err != nil {
		return larkActionError(err)
	}
	if detail.Conversation.Type != workspaceagent.ConversationTypeAgentSession || detail.Conversation.AgentBotID != "assistant" {
		return conversation.ErrForbidden
	}
	if detail.ContextUsage != nil {
		usage := detail.ContextUsage
		control.ContextUsage = &imgateway.ContextUsageView{UsedTokens: usage.UsedTokens, CapacityTokens: usage.CapacityTokens, Estimated: usage.Estimated}
		if session.ModelRef != nil {
			for i := len(detail.Turns) - 1; i >= 0; i-- {
				last := detail.Turns[i].Model
				if last.GatewayID == "" {
					continue // Direct Role Turn 没有主 Agent 的模型锁。
				}
				if last.GatewayID != session.ModelRef.GatewayID || last.LogicalModel != session.ModelRef.Model {
					control.ContextUsage = nil
					control.Notice = "模型已切换，上下文窗口统计将在下一轮执行后更新。"
				}
				break
			}
		}
	}
	if backend.RoleAgents != nil {
		state, err := backend.RoleAgents.List(ctx, principal, session.WorkspaceID, session.ConversationID)
		if err != nil {
			if platformControlAuthorizationError(err) {
				return larkRoleActionError(err)
			}
			control.Notice = "成员状态暂不可用；执行结果仍从会话读取。"
		} else {
			for _, member := range state.Sessions {
				if member.Status == collaboration.SessionLeft {
					continue
				}
				control.Members = append(control.Members, imgateway.AgentMemberView{ID: member.ID, Name: member.Agent.DisplayName, State: string(member.Status), Task: member.LastInstruction, Revision: member.Revision, CanLeave: member.Status != collaboration.SessionWorking})
			}
			for _, recommendation := range state.Recommendations {
				if recommendation.Status == collaboration.RecommendationPending {
					control.Members = append(control.Members, imgateway.AgentMemberView{ID: recommendation.ID, Name: recommendation.Agent.DisplayName, State: string(recommendation.Status), Revision: recommendation.Revision, CanDecide: true})
				}
			}
		}
	}
	items, err := backend.WorkspaceAgent.ListUserQuestions(ctx, principal, session.WorkspaceID, session.ConversationID)
	if err != nil {
		if platformControlAuthorizationError(err) {
			return larkActionError(err)
		}
		control.Notice = "待回答数量暂不可用；问题卡仍可独立刷新。"
		return nil
	}
	for _, item := range items {
		if item.State == questions.StatePending {
			control.PendingQuestions++
		}
	}
	return nil
}

func (backend *larkPlatformBackend) availablePlatformModels(ctx context.Context, principal iam.Principal, session botchannel.Session) (workspaceagent.AvailableModels, error) {
	if session.RuntimeID != "" {
		return backend.WorkspaceAgent.ListAvailableModels(ctx, principal, session.WorkspaceID, workspaceagent.ConversationTypeAgentSession, session.RuntimeID)
	}
	// 新会话尚未冻结 Runtime；SubmitTurn 会按 codex、claude、pi 的顺序选择
	// 可运行的模型，因此候选目录也取同一顺序的并集，不依据模型名称猜协议。
	result := workspaceagent.AvailableModels{}
	seen := map[workspaceagent.ModelRef]struct{}{}
	for _, runtimeID := range []string{"codex", "claude", "pi"} {
		available, err := backend.WorkspaceAgent.ListAvailableModels(ctx, principal, session.WorkspaceID, workspaceagent.ConversationTypeAgentSession, runtimeID)
		if err != nil {
			return workspaceagent.AvailableModels{}, err
		}
		if result.DefaultModelRef == nil && available.DefaultModelRef != nil {
			selection := *available.DefaultModelRef
			result.DefaultModelRef = &selection
		}
		for _, model := range available.Models {
			if _, ok := seen[model.ModelRef]; ok {
				continue
			}
			seen[model.ModelRef] = struct{}{}
			result.Models = append(result.Models, model)
		}
	}
	return result, nil
}

func (backend *larkPlatformBackend) runtimeForSelectedModel(ctx context.Context, principal iam.Principal, session botchannel.Session) (string, error) {
	if session.ModelRef == nil {
		// 与 PrepareConversation 的领域默认一致；此处没有从模型名称推测运行时。
		return "codex", nil
	}
	for _, runtimeID := range []string{"codex", "claude", "pi"} {
		available, err := backend.WorkspaceAgent.ListAvailableModels(ctx, principal, session.WorkspaceID, workspaceagent.ConversationTypeAgentSession, runtimeID)
		if err != nil {
			return "", larkActionError(err)
		}
		for _, model := range available.Models {
			if model.ModelRef.GatewayID == session.ModelRef.GatewayID && model.ModelRef.Model == session.ModelRef.Model {
				return runtimeID, nil
			}
		}
	}
	return "", conversation.ErrConflict
}

// ProcessControl 对一次已核验的按钮意图重新读取当前身份与领域版本。控制卡
// 配置版本由 Engine 核验；成员和问题各使用自己的 Revision，避免配置变化误拒绝。
func (backend *larkPlatformBackend) ProcessControl(ctx context.Context, actor botchannel.Actor, session botchannel.Session, input botchannel.ControlInput) (botchannel.Result, error) {
	principal, err := backend.authorize(ctx, actor, session)
	if err != nil {
		return botchannel.Result{}, err
	}
	if strings.HasPrefix(input.Action, "assistant_") {
		return backend.processAssistantConfirmation(ctx, principal, session, input)
	}
	if process := backend.cardControlProcessor(input.Action); process != nil {
		return process(ctx, principal, session, input)
	}
	if input.Action != "question_answer" && input.Action != "question_decline" && session.Revision != input.ExpectedRevision {
		return botchannel.Result{}, conversation.ErrConflict
	}
	switch input.Action {
	case "control_refresh":
		return reply(session, "已刷新会话控制卡。"), nil
	case "control_model":
		return backend.selectControlModel(ctx, principal, session, input.Value)
	case "control_clear":
		return backend.clear(ctx, session, principal, input.IdempotencyKey)
	case "control_new":
		if session.Mode == larkModeFusionTask {
			return botchannel.Result{}, conversation.ErrForbidden
		}
		return backend.newConversation(session)
	case "control_agent_dispatch":
		return backend.dispatchControlAgent(ctx, principal, session, input)
	case "control_agent_leave", "control_agent_accept", "control_agent_reject":
		return backend.decideControlAgent(ctx, principal, session, input)
	case "question_answer", "question_decline":
		return backend.answerControlQuestion(ctx, principal, session, input)
	default:
		return botchannel.Result{}, conversation.ErrInvalid
	}
}

func (backend *larkPlatformBackend) selectControlModel(ctx context.Context, principal iam.Principal, session botchannel.Session, optionID string) (botchannel.Result, error) {
	if session.Mode != larkModeFusionBot || session.WorkspaceID == "" {
		return botchannel.Result{}, conversation.ErrForbidden
	}
	models, err := backend.availablePlatformModels(ctx, principal, session)
	if err != nil {
		return botchannel.Result{}, larkActionError(err)
	}
	for _, model := range models.Models {
		if platformControlOptionID(model.ModelRef.GatewayID, model.ModelRef.Model) == optionID {
			session.ModelRef = &imgateway.ModelRef{GatewayID: model.ModelRef.GatewayID, Model: model.ModelRef.Model}
			return reply(session, "下次新提交将使用模型："+model.DisplayName), nil
		}
	}
	return botchannel.Result{}, conversation.ErrConflict
}
