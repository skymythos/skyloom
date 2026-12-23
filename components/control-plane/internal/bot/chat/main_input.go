package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var (
	// ErrMainInputUnsupported 拒绝不具备持续输入能力的旧执行，保留当前工作。
	ErrMainInputUnsupported = errors.New("active main conversation does not support live input")
	// ErrMainInputConfiguration 要求忙中输入沿用原冻结配置。
	ErrMainInputConfiguration = errors.New("main input cannot change active execution configuration")
)

type mainInputContextKey struct{}
type mainTurnStopContextKey struct{}

// SubmitMainInput 复用完整发送授权链；Runner 原子决定新建空闲 Turn 或只登记忙中输入。
// 同幂等键重试沿原消息和执行配置返回；received/accepted 回执都不证明要求已执行。
func (a *Application) SubmitMainInput(ctx context.Context, p identity.Principal, q SubmitTurnRequest) (Acceptance, error) {
	q.WorkspaceID, q.ConversationID = strings.TrimSpace(q.WorkspaceID), strings.TrimSpace(q.ConversationID)
	q.IdempotencyKey = strings.TrimSpace(q.IdempotencyKey)
	if q.IdempotencyKey == "" {
		return Acceptance{}, ErrInvalid
	}
	ctx = identity.WithPrincipal(ctx, p)
	conversation, err := a.mainInputConversation(ctx, p, q)
	if err != nil {
		return Acceptance{}, err
	}
	if q.ProjectRole != "" && q.ProjectRole != "main" {
		return Acceptance{}, ErrConflict
	}
	// 已用项目权威主会话 ID 核验身份；legacy 空 role 不因客户端的 main 标记被误拒。
	q.ProjectRole = conversation.ProjectRole
	ctx = context.WithValue(ctx, mainInputContextKey{}, true)
	existing, err := a.turns.FindAcceptance(ctx, p.SubjectID, q.WorkspaceID, q.IdempotencyKey, ConversationTypeAgentSession)
	if err == nil {
		return a.replayMainInput(ctx, p, q, existing, conversation)
	}
	if handled, accepted, coldErr := a.handleColdSandboxSubmission(ctx, p, q, q.WorkMode != "", true, err); handled {
		return accepted, coldErr
	}
	detail, err := a.turns.GetConversation(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return a.retryMainInputColdFallback(ctx, p, q, err)
	}
	if err = bindMainInputToActive(&q, detail, conversation); err != nil {
		return Acceptance{}, err
	}
	return a.SubmitTurn(ctx, p, q)
}

func (a *Application) replayMainInput(ctx context.Context, p identity.Principal, q SubmitTurnRequest, existing Acceptance, c Conversation) (Acceptance, error) {
	existing.Turn.SkillReferences = cloneSkillReferences(existing.Message.SkillReferences)
	if err := bindMainInputConfiguration(&q, existing.Turn, c); err != nil {
		return Acceptance{}, err
	}
	return a.SubmitTurn(ctx, p, q)
}

func (a *Application) mainInputConversation(ctx context.Context, p identity.Principal, q SubmitTurnRequest) (Conversation, error) {
	if !mainInputPrincipalAllowed(a, p, q.WorkspaceID) {
		return Conversation{}, ErrForbidden
	}
	if !validMainInputRequest(q) {
		return Conversation{}, ErrInvalid
	}
	c, err := a.turns.GetConversationBinding(ctx, p.SubjectID, q.ConversationID)
	if err != nil {
		if errors.Is(err, ErrAgentServerUnavailable) {
			return a.coldMainInputConversation(ctx, p, q, err)
		}
		return c, err
	}
	if !ownedMainInputConversation(c, p.SubjectID, q.WorkspaceID) {
		return Conversation{}, ErrForbidden
	}
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.get", WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID})
	if err != nil {
		if errors.Is(err, ErrAgentServerUnavailable) {
			return a.coldMainInputConversation(ctx, p, q, err)
		}
		return c, err
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil {
		return c, ErrAgentServerUnavailable
	}
	if !authorizedMainInputProject(project, c, p.SubjectID) {
		return Conversation{}, ErrForbidden
	}
	return c, nil
}

func (a *Application) retryMainInputColdFallback(ctx context.Context, p identity.Principal, q SubmitTurnRequest, cause error) (Acceptance, error) {
	if !errors.Is(cause, ErrAgentServerUnavailable) || !a.coldSandboxEligible(ctx, p, q) {
		return Acceptance{}, cause
	}
	deferTurn, _, wakeErr := a.shouldDeferForColdSandbox(ctx, p, q)
	if wakeErr != nil {
		return Acceptance{}, wakeErr
	}
	if !deferTurn {
		return Acceptance{}, cause
	}
	return a.deferTurnForColdSandbox(ctx, p, q, true)
}

func (a *Application) coldMainInputConversation(ctx context.Context, p identity.Principal, q SubmitTurnRequest, originErr error) (Conversation, error) {
	if cold, _ := a.coldSandboxDirectoryAvailable(ctx, p); !cold {
		return Conversation{}, originErr
	}
	c, found, _, err := a.wakeStore.HasCachedOrIntakeConversation(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return Conversation{}, err
	}
	if !found {
		return Conversation{}, ErrNotFound
	}
	if !ownedMainInputConversation(c, p.SubjectID, q.WorkspaceID) {
		return Conversation{}, ErrForbidden
	}
	if err = a.verifyCachedMainInputProject(ctx, p.SubjectID, q.WorkspaceID, c); err != nil {
		return Conversation{}, err
	}
	return c, nil
}

func (a *Application) verifyCachedMainInputProject(ctx context.Context, userID, workspaceID string, c Conversation) error {
	raw, ok, err := a.wakeStore.LoadCachedProjects(ctx, userID, workspaceID)
	if err != nil || !ok {
		return err
	}
	var projects []api.Project
	if decodeErr := json.Unmarshal(raw, &projects); decodeErr != nil {
		return decodeErr
	}
	if len(projects) == 0 {
		return nil
	}
	for _, project := range projects {
		if project.ID != c.ProjectID {
			continue
		}
		if !authorizedMainInputProject(project, c, userID) {
			return ErrForbidden
		}
		return nil
	}
	return ErrNotFound
}

func mainInputPrincipalAllowed(a *Application, p identity.Principal, workspace string) bool {
	return a != nil && a.turns != nil && !p.IsService() && p.SubjectID != "" && p.CanAccessWorkspace(workspace)
}

func validMainInputRequest(q SubmitTurnRequest) bool {
	if q.ConversationID == "" || q.EmployeeID != "" || q.QuestionResponse != nil || q.RetryTurnID != "" {
		return false
	}
	return !q.UserThreadContinuation && q.ThreadSourceTurnID == "" && (q.ConversationType == "" || q.ConversationType == ConversationTypeAgentSession)
}

func ownedMainInputConversation(c Conversation, user, workspace string) bool {
	return c.UserID == user && c.WorkspaceID == workspace && c.Type == ConversationTypeAgentSession && c.ProjectID != "" && c.ThreadID == "" && c.ProjectRole != "discussion" && (c.AgentBotID == "" || c.AgentBotID == FusionBotAgentID)
}

func authorizedMainInputProject(project api.Project, c Conversation, user string) bool {
	return project.ID == c.ProjectID && project.UserID == user && project.WorkspaceID == c.WorkspaceID && project.MainConversationID == c.ID && !project.Archived
}

// CancelMainTurn 只停止本轮协调，保留项目 Root 与执行 Thread；普通 CancelTurn 语义不变。
func (a *Application) CancelMainTurn(ctx context.Context, p identity.Principal, q CancelTurnRequest) (Turn, Event, error) {
	q.WorkspaceID, q.ConversationID = strings.TrimSpace(q.WorkspaceID), strings.TrimSpace(q.ConversationID)
	ctx = identity.WithPrincipal(ctx, p)
	if _, err := a.mainInputConversation(ctx, p, SubmitTurnRequest{WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID}); err != nil {
		return Turn{}, Event{}, err
	}
	return a.CancelTurn(context.WithValue(ctx, mainTurnStopContextKey{}, true), p, q)
}
