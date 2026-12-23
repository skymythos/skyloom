package application

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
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

type selectedDispatchAgent struct{ option, assetID, version, name string }

func (backend *larkPlatformBackend) dispatchControlAgent(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput) (botchannel.Result, error) {
	selected, err := backend.resolveDispatchAgents(ctx, principal, session, input)
	if err != nil {
		return botchannel.Result{}, err
	}
	session, err = backend.ensureDispatchConversation(ctx, principal, session, input.IdempotencyKey)
	if err != nil {
		return botchannel.Result{}, err
	}
	accepted, failed, err := backend.dispatchSelectedAgents(ctx, principal, session, input, selected)
	if err != nil {
		return botchannel.Result{}, err
	}
	return backend.buildDispatchResult(session, input.IdempotencyKey, selected, accepted, failed), nil
}

func (backend *larkPlatformBackend) resolveDispatchAgents(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput) ([]selectedDispatchAgent, error) {
	options, err := backend.validateDispatchInput(session, input)
	if err != nil {
		return nil, err
	}
	agents, err := backend.RoleAgents.Discover(ctx, principal, session.WorkspaceID, "")
	if err != nil {
		return nil, larkRoleActionError(err)
	}
	return matchSelectedDispatchAgents(options, agents)
}

func (backend *larkPlatformBackend) validateDispatchInput(session botchannel.Session, input botchannel.ControlInput) ([]string, error) {
	if session.Mode != larkModeFusionBot || session.WorkspaceID == "" || backend.RoleAgents == nil || strings.TrimSpace(input.Text) == "" || input.IdempotencyKey == "" {
		return nil, conversation.ErrInvalid
	}
	options := input.Values
	if len(options) == 0 && input.Value != "" {
		options = []string{input.Value}
	}
	if len(options) == 0 || len(options) > 100 {
		return nil, conversation.ErrInvalid
	}
	return options, nil
}

func matchSelectedDispatchAgents(options []string, agents []collaboration.AgentSummary) ([]selectedDispatchAgent, error) {
	selected := make([]selectedDispatchAgent, 0, len(options))
	seen := make(map[string]bool, len(options))
	for _, option := range options {
		assetID, version, valid := parsePlatformControlOptionID(option)
		if !valid || seen[option] {
			return nil, conversation.ErrInvalid
		}
		seen[option] = true
		matched, ok := findManagedRoleAgent(agents, option, assetID, version)
		if !ok {
			return nil, conversation.ErrConflict
		}
		selected = append(selected, matched)
	}
	return selected, nil
}

func findManagedRoleAgent(agents []collaboration.AgentSummary, option, assetID, version string) (selectedDispatchAgent, bool) {
	for _, agent := range agents {
		if agent.AssetID != assetID || agent.LatestVersion != version || agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
			continue
		}
		return selectedDispatchAgent{option: option, assetID: assetID, version: version, name: agent.DisplayName}, true
	}
	return selectedDispatchAgent{}, false
}

func (backend *larkPlatformBackend) ensureDispatchConversation(ctx context.Context, principal iam.Principal, session botchannel.Session, idempotencyKey string) (botchannel.Session, error) {
	if session.ConversationID != "" {
		return session, nil
	}
	runtimeID := session.RuntimeID
	var err error
	if runtimeID == "" {
		runtimeID, err = backend.runtimeForSelectedModel(ctx, principal, session)
		if err != nil {
			return session, err
		}
	}
	prepared, err := backend.WorkspaceAgent.PrepareConversation(ctx, principal, workspaceagent.PrepareConversationRequest{WorkspaceID: session.WorkspaceID, ProjectID: session.ProjectID, RuntimeID: runtimeID, IdempotencyKey: idempotencyKey + ":prepare"})
	if err != nil {
		return session, larkActionError(err)
	}
	session.ConversationID, session.RuntimeID = prepared.Conversation.ID, prepared.Conversation.RuntimeID
	return session, nil
}

func (backend *larkPlatformBackend) dispatchSelectedAgents(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput, selected []selectedDispatchAgent) ([]botchannel.Execution, []string, error) {
	accepted := make([]botchannel.Execution, 0, len(selected))
	var failed []string
	var firstErr error
	for _, agent := range selected {
		key := dispatchAgentIdempotencyKey(input.IdempotencyKey, agent.option, len(selected))
		result, dispatchErr := backend.RoleAgents.DispatchDirect(ctx, principal, collaboration.DirectDispatchRequest{WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID, AgentAssetID: agent.assetID, ReleaseVersion: agent.version, Instruction: input.Text, IdempotencyKey: key})
		if isAcceptedDispatch(result, dispatchErr) {
			accepted = append(accepted, botchannel.Execution{Kind: "workspace-turn", ID: result.Acceptance.Turn.ID, WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID, StartedAt: backend.Now(), Name: agent.name})
			continue
		}
		if dispatchErr == nil {
			return nil, nil, conversation.ErrConflict
		}
		if !knownRoleDispatchRejection(dispatchErr) {
			return nil, nil, dispatchErr
		}
		if firstErr == nil {
			firstErr = dispatchErr
		}
		failed = append(failed, agent.name)
	}
	if len(accepted) == 0 {
		if firstErr != nil {
			return nil, nil, larkRoleActionError(firstErr)
		}
		return nil, nil, conversation.ErrConflict
	}
	return accepted, failed, nil
}

func dispatchAgentIdempotencyKey(baseKey, option string, count int) string {
	if count == 1 {
		return baseKey
	}
	return fmt.Sprintf("batch-%x", sha256.Sum256([]byte(baseKey+"\x00"+option)))
}

func isAcceptedDispatch(result collaboration.DirectDispatchResult, dispatchErr error) bool {
	if result.Acceptance.Turn.ID == "" {
		return false
	}
	return dispatchErr == nil || errors.Is(dispatchErr, collaboration.ErrExecutionUnavailable)
}

func (backend *larkPlatformBackend) buildDispatchResult(session botchannel.Session, key string, selected []selectedDispatchAgent, accepted []botchannel.Execution, failed []string) botchannel.Result {
	if len(selected) == 1 {
		execution := &accepted[0]
		session.LastExecution = execution
		return botchannel.Result{Session: session, Text: "已派发给 " + selected[0].name + "。", Execution: execution}
	}
	execution := &botchannel.Execution{Kind: "workspace-turn-group", ID: key, WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID, StartedAt: backend.Now(), Members: accepted}
	if len(failed) > 0 {
		execution.Notice = "未接纳：" + strings.Join(failed, "、") + "。请在当前控制卡重新选择这些成员。"
	}
	session.LastExecution = execution
	text := fmt.Sprintf("已派发给 %d 位协作成员。", len(accepted))
	if execution.Notice != "" {
		text += " " + execution.Notice
	}
	return botchannel.Result{Session: session, Text: text, Execution: execution}
}

func knownRoleDispatchRejection(err error) bool {
	return errors.Is(err, collaboration.ErrInvalid) || errors.Is(err, collaboration.ErrForbidden) || errors.Is(err, collaboration.ErrNotFound) || errors.Is(err, collaboration.ErrConflict) || errors.Is(err, collaboration.ErrAgentUnavailable) || errors.Is(err, collaboration.ErrExecutionBindingRequired) || errors.Is(err, collaboration.ErrUnsupportedBinding)
}

func (backend *larkPlatformBackend) decideControlAgent(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput) (botchannel.Result, error) {
	if session.Mode != larkModeFusionBot || session.WorkspaceID == "" || session.ConversationID == "" || backend.RoleAgents == nil || input.MemberRevision == 0 {
		return botchannel.Result{}, conversation.ErrInvalid
	}
	state, err := backend.RoleAgents.List(ctx, principal, session.WorkspaceID, session.ConversationID)
	if err != nil {
		return botchannel.Result{}, larkRoleActionError(err)
	}
	if input.Action == "control_agent_leave" {
		return backend.handleControlAgentLeave(ctx, principal, session, input, state.Sessions)
	}
	return backend.handleControlAgentRecommendation(ctx, principal, session, input, state.Recommendations)
}

func (backend *larkPlatformBackend) handleControlAgentLeave(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput, sessions []collaboration.Session) (botchannel.Result, error) {
	for _, member := range sessions {
		if member.ID != input.Value {
			continue
		}
		if member.Status == collaboration.SessionLeft && member.Revision == input.MemberRevision+1 {
			return reply(session, "已移除协作成员："+member.Agent.DisplayName), nil
		}
		if member.Revision != input.MemberRevision {
			continue
		}
		left, err := backend.RoleAgents.Leave(ctx, principal, collaboration.LeaveRequest{WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID, SessionID: member.ID, ExpectedRevision: input.MemberRevision})
		if err != nil {
			return botchannel.Result{}, larkRoleActionError(err)
		}
		return reply(session, "已移除协作成员："+left.Agent.DisplayName), nil
	}
	return botchannel.Result{}, conversation.ErrConflict
}

func (backend *larkPlatformBackend) handleControlAgentRecommendation(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput, recommendations []collaboration.Recommendation) (botchannel.Result, error) {
	decision := collaboration.RecommendationConfirmed
	if input.Action == "control_agent_reject" {
		decision = collaboration.RecommendationDismissed
	}
	for _, recommendation := range recommendations {
		if recommendation.ID != input.Value {
			continue
		}
		if recommendation.Status == decision && recommendation.Revision == input.MemberRevision+1 {
			return reply(session, "已处理协作建议："+recommendation.Agent.DisplayName), nil
		}
		if recommendation.Status != collaboration.RecommendationPending || recommendation.Revision != input.MemberRevision {
			continue
		}
		decided, _, err := backend.RoleAgents.Decide(ctx, principal, collaboration.DecisionRequest{WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID, RecommendationID: recommendation.ID, Decision: decision, ExpectedRevision: input.MemberRevision})
		if err != nil {
			return botchannel.Result{}, larkRoleActionError(err)
		}
		return reply(session, "已处理协作建议："+decided.Agent.DisplayName), nil
	}
	return botchannel.Result{}, conversation.ErrConflict
}

func (backend *larkPlatformBackend) answerControlQuestion(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput) (botchannel.Result, error) {
	if !nativePlatformSession(session) || input.QuestionRevision == 0 {
		return botchannel.Result{}, conversation.ErrInvalid
	}
	execution, ok := resolveControlQuestionExecution(session, input)
	if !ok {
		return botchannel.Result{}, conversation.ErrConflict
	}
	action := questions.ActionAccept
	if input.Action == "question_decline" {
		action = questions.ActionDecline
	}
	members, err := backend.loadQuestionMemberViews(ctx, principal, session)
	if err != nil {
		return botchannel.Result{}, err
	}
	question, err := respondPlatformUserQuestion(ctx, backend.WorkspaceAgent, principal, execution, input.QuestionID, input.QuestionRevision, action, input.Answers, input.IdempotencyKey)
	if err != nil {
		return botchannel.Result{}, err
	}
	update := projectPlatformQuestions([]questions.Question{question}, members, execution.ID)
	if question.DeliveryTurnID != "" {
		session.LastExecution = &botchannel.Execution{Kind: "workspace-turn", ID: question.DeliveryTurnID, WorkspaceID: execution.WorkspaceID, ConversationID: execution.ConversationID, StartedAt: backend.Now()}
		return botchannel.Result{Session: session, Text: "问题回答已受理；Agent 将继续执行。", Execution: session.LastExecution, QuestionUpdates: update}, nil
	}
	return botchannel.Result{Session: session, Text: "问题回答已受理；Agent 将继续执行。", QuestionUpdates: update}, nil
}

func resolveControlQuestionExecution(session botchannel.Session, input botchannel.ControlInput) (botchannel.Execution, bool) {
	var execution botchannel.Execution
	if input.Execution != nil {
		execution = *input.Execution
	} else if session.LastExecution != nil {
		execution = *session.LastExecution
	}
	valid := execution.Kind == "workspace-turn" && execution.ID != "" && execution.WorkspaceID == session.WorkspaceID && execution.ConversationID == session.ConversationID
	return execution, valid
}

func (backend *larkPlatformBackend) loadQuestionMemberViews(ctx context.Context, principal iam.Principal, session botchannel.Session) ([]imgateway.AgentMemberView, error) {
	if backend.RoleAgents == nil {
		return nil, nil
	}
	state, err := backend.RoleAgents.List(ctx, principal, session.WorkspaceID, session.ConversationID)
	if err != nil {
		return nil, larkRoleActionError(err)
	}
	members := make([]imgateway.AgentMemberView, 0, len(state.Sessions))
	for _, member := range state.Sessions {
		members = append(members, imgateway.AgentMemberView{ID: member.ID, Name: member.Agent.DisplayName})
	}
	return members, nil
}

func projectPlatformQuestions(items []questions.Question, members []imgateway.AgentMemberView, turnID string) []imgateway.UserQuestionView {
	result := make([]imgateway.UserQuestionView, 0, len(items))
	for _, item := range items {
		agent := "SkyBot"
		if item.MemberID != "" {
			agent = "协作成员"
		}
		for _, member := range members {
			if member.ID == item.MemberID {
				agent = member.Name
				break
			}
		}
		result = append(result, imgateway.UserQuestionView{ID: item.ID, TurnID: turnID, Revision: item.Revision, Agent: agent, Message: item.Message, Schema: item.Schema, State: item.State, WaitState: item.WaitState, DeliveryState: item.DeliveryState, CanDecline: item.State == questions.StatePending})
	}
	return result
}

// projectPendingPlatformQuestions 恢复会话时从持久 Question 自身的主 Turn
// 定位生成独立问题卡；新消息的 LastExecution 不得遮蔽较早成员的待答问题。
func projectPendingPlatformQuestions(items []questions.Question, members []imgateway.AgentMemberView) []imgateway.UserQuestionView {
	result := make([]imgateway.UserQuestionView, 0)
	for _, item := range items {
		if item.State != questions.StatePending {
			continue
		}
		turnID := item.ParentTurnID
		if turnID == "" {
			turnID = item.TurnID
		}
		if turnID == "" {
			continue
		}
		result = append(result, projectPlatformQuestions([]questions.Question{item}, members, turnID)...)
	}
	return result
}

func projectGroupPlatformQuestions(items []questions.Question, members []imgateway.AgentMemberView, turns []botchannel.Execution) []imgateway.UserQuestionView {
	result := make([]imgateway.UserQuestionView, 0)
	for _, turn := range turns {
		for _, item := range items {
			if platformQuestionForTurn(item, turn.ID) {
				result = append(result, projectPlatformQuestions([]questions.Question{item}, members, turn.ID)...)
			}
		}
	}
	return result
}

func platformControlAuthorizationError(err error) bool {
	return errors.Is(err, iam.ErrForbidden) || errors.Is(err, iam.ErrAuthenticationFailed) || errors.Is(err, workspaceagent.ErrForbidden) || errors.Is(err, collaboration.ErrForbidden) || errors.Is(err, conversation.ErrForbidden)
}

// advancePlatformRoleTurn 只推进由本次 direct Turn 指向的持久成员调用。
// 普通主 Agent Turn 不触发成员 Poll；暂时不可达时保留 running 供投递 worker 重试。
func (backend *larkPlatformBackend) advancePlatformRoleTurn(ctx context.Context, principal iam.Principal, execution botchannel.Execution, detail workspaceagent.ConversationDetail) (bool, error) {
	if backend.RoleAgents == nil {
		return false, nil
	}
	memberID := findRoleRecipientMemberID(detail.Messages, execution.ID)
	if memberID == "" {
		return false, nil
	}
	state, err := backend.RoleAgents.List(ctx, principal, execution.WorkspaceID, execution.ConversationID)
	if err != nil {
		return false, larkRoleActionError(err)
	}
	for _, member := range state.Sessions {
		if member.ID != memberID || member.LastInvocationTurnID != execution.ID {
			continue
		}
		if member.Status != collaboration.SessionWorking {
			return true, nil
		}
		_, err := backend.RoleAgents.Poll(ctx, principal, collaboration.InvocationRequest{InvocationID: member.LastInvocationID, SessionID: member.ID, WorkspaceID: execution.WorkspaceID, ConversationID: execution.ConversationID, TurnID: execution.ID})
		if errors.Is(err, collaboration.ErrExecutionUnavailable) {
			return false, nil
		}
		return err == nil, larkRoleActionError(err)
	}
	return false, conversation.ErrConflict
}

func findRoleRecipientMemberID(messages []workspaceagent.Message, executionID string) string {
	for _, message := range messages {
		if message.TurnID == executionID && message.Recipient != nil && message.Recipient.Kind == "role_agent" {
			return message.Recipient.SessionID
		}
	}
	return ""
}

func platformControlOptionID(first, second string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(first + "\x00" + second))
}

func parsePlatformControlOptionID(id string) (string, string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(string(raw), "\x00")
	returnPart := len(parts) == 2 && parts[0] != "" && parts[1] != ""
	if !returnPart {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func larkRoleActionError(err error) error {
	switch {
	case errors.Is(err, collaboration.ErrForbidden):
		return conversation.ErrForbidden
	case errors.Is(err, collaboration.ErrConflict):
		return conversation.ErrConflict
	case errors.Is(err, collaboration.ErrNotFound):
		return conversation.ErrNotFound
	case errors.Is(err, collaboration.ErrInvalid):
		return conversation.ErrInvalid
	default:
		return err
	}
}
