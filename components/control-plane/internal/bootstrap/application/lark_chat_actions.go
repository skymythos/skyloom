package application

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	questions "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type larkActionIdentity interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}
type larkActionRuntime interface {
	GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error)
	CancelTurn(context.Context, iam.Principal, workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error)
	SubmitTurn(context.Context, iam.Principal, workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error)
	RespondAgentSessionPermission(context.Context, iam.Principal, native.PermissionResponse) error
}

// larkChatActions 复用平台执行合同；渠道只决定谁可操作，不把卡片字段变成权限。
type larkChatActions struct {
	identity       larkActionIdentity
	agent          larkActionRuntime
	repository     conversation.Repository
	ownerQuestions larkQuestionRuntime
	resolveBotName func(context.Context) string
}

func (handler larkChatActions) ExecuteCardAction(ctx context.Context, target conversation.CardTarget, actor conversation.AuthorizedActor, job conversation.CardActionJob) error {
	principal, err := handler.identity.ResolveActivePrincipal(ctx, target.UserID)
	if err != nil {
		return conversation.ErrForbidden
	}
	detail, err := handler.agent.GetConversation(ctx, principal, target.WorkspaceID, target.ConversationID)
	if err != nil {
		return larkActionError(err)
	}
	var turn workspaceagent.Turn
	for _, value := range detail.Turns {
		if value.ID == target.TurnID {
			turn = value
			break
		}
	}
	if turn.ID == "" {
		return conversation.ErrNotFound
	}
	switch job.Event.Action.Action {
	case "cancel":
		if turn.Status == workspaceagent.TurnCanceled {
			return nil
		}
		if turn.Status != workspaceagent.TurnRunning && turn.Status != workspaceagent.TurnQueued {
			return conversation.ErrConflict
		}
		_, _, err = handler.agent.CancelTurn(ctx, principal, workspaceagent.CancelTurnRequest{WorkspaceID: target.WorkspaceID, ConversationID: target.ConversationID, TurnID: turn.ID, ExpectedRevision: turn.Revision})
		return larkActionError(err)
	case "permission":
		return larkActionError(handler.agent.RespondAgentSessionPermission(ctx, principal, native.PermissionResponse{WorkspaceID: target.WorkspaceID, ConversationID: target.ConversationID, TurnID: turn.ID, RequestID: job.Event.Action.RequestID, OptionID: job.Event.Action.OptionID}))
	case "retry", "answer", "decline":
		if job.Event.Action.QuestionSource == "durable" {
			return handler.answerDurableQuestion(ctx, principal, target, job)
		}
		return handler.continueTurn(ctx, principal, target, actor, job, turn)
	default:
		return conversation.ErrInvalid
	}
}

func (handler larkChatActions) continueTurn(ctx context.Context, principal iam.Principal, target conversation.CardTarget, actor conversation.AuthorizedActor, job conversation.CardActionJob, turn workspaceagent.Turn) error {
	action := job.Event.Action
	if action.Action == "retry" && turn.Status != workspaceagent.TurnFailed && turn.Status != workspaceagent.TurnCanceled {
		return conversation.ErrConflict
	}
	request := larkSubmitTurnRequest(conversation.WorkspaceAgentSubmission{Origin: conversation.SubmissionOriginDirect, WorkspaceID: target.WorkspaceID, ConversationID: target.ConversationID, AgentBotID: target.AgentBotID, Text: turn.Text, IdempotencyKey: job.ID, Provider: target.Locator.Provider, ExternalChatID: target.Locator.ExternalChatID})
	if action.Action == "retry" {
		request.RetryTurnID = turn.ID
	} else {
		responseAction := workspaceagent.QuestionResponseAccept
		if action.Action == "decline" {
			responseAction = workspaceagent.QuestionResponseDecline
		}
		request.Text = ""
		request.QuestionResponse = &workspaceagent.QuestionResponse{TurnID: turn.ID, QuestionID: action.QuestionID, Action: responseAction, Answer: action.Answer}
	}
	now := time.Now().UTC()
	message, err := handler.repository.BeginMessage(ctx, conversation.MessageBinding{Provider: target.Locator.Provider, TenantID: target.Locator.TenantID, ExternalMessageID: job.ID, EventID: job.ID, ExternalChatID: target.Locator.ExternalChatID, ExternalThreadID: target.Locator.ExternalThreadID, SenderExternalID: job.Event.SenderExternalID, UserID: target.UserID, WorkspaceID: target.WorkspaceID, AgentBotID: target.AgentBotID, ConversationID: target.ConversationID, SubmitKey: job.ID, State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		return err
	}
	if message.State == conversation.MessageSubmitted {
		return nil
	}
	ctx = chatbridge.WithIMTurnContext(ctx, handler.resolveBotName)
	accepted, err := handler.agent.SubmitTurn(ctx, principal, request)
	if err != nil {
		return larkActionError(err)
	}
	if accepted.Conversation.ID != target.ConversationID || accepted.Turn.ID == "" {
		return conversation.ErrInvalid
	}
	_, err = handler.repository.CompleteMessage(ctx, target.Locator.Provider, target.Locator.TenantID, job.ID, accepted.Conversation.ID, accepted.Turn.ID, now)
	return err
}

func larkActionError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, workspaceagent.ErrForbidden):
		return conversation.ErrForbidden
	case errors.Is(err, workspaceagent.ErrConflict):
		return conversation.ErrConflict
	case errors.Is(err, workspaceagent.ErrNotFound):
		return conversation.ErrNotFound
	case errors.Is(err, workspaceagent.ErrInvalid), errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		return conversation.ErrInvalid
	default:
		return err
	}
}

type larkQuestionRuntime interface {
	ListUserQuestions(context.Context, iam.Principal, string, string) ([]questions.Question, error)
	RespondUserQuestion(context.Context, iam.Principal, string, string, questions.RespondRequest) (questions.Question, error)
	DeliverUserQuestion(context.Context, iam.Principal, workspaceagent.DeliverUserQuestionRequest) (questions.Question, error)
}

func (h larkChatActions) questionRuntime() (larkQuestionRuntime, error) {
	if h.ownerQuestions != nil {
		return h.ownerQuestions, nil
	}
	agent, ok := h.agent.(larkQuestionRuntime)
	if !ok {
		return nil, conversation.ErrInvalid
	}
	return agent, nil
}

func (h larkChatActions) answerDurableQuestion(ctx context.Context, principal iam.Principal, target conversation.CardTarget, job conversation.CardActionJob) error {
	runtime, err := h.questionRuntime()
	if err != nil {
		return err
	}
	q, err := findDurableQuestion(ctx, runtime, principal, target, job.Event.Action.QuestionID)
	if err != nil {
		return err
	}
	a := job.Event.Action
	answers, responseAction := json.RawMessage(nil), questions.ActionDecline
	if a.Action == "answer" {
		responseAction = questions.ActionAccept
		if answers, err = normalizeLarkQuestionAnswers(q.Schema, a.Answers); err != nil {
			return err
		}
	}
	// 重放仍调用持久问答合同，以相同幂等键确认原响应；不同答案不能覆盖既有结果。
	q, err = runtime.RespondUserQuestion(ctx, principal, target.WorkspaceID, target.ConversationID, questions.RespondRequest{QuestionID: q.ID, Action: responseAction, Answers: answers, ExpectedRevision: a.ExpectedRevision, IdempotencyKey: job.ID})
	if err != nil {
		return larkActionError(err)
	}
	if q.WaitState != questions.WaitInterrupted {
		return nil
	}
	return h.deliverAndCompleteDurableQuestion(ctx, runtime, principal, target, job, q)
}

func findDurableQuestion(ctx context.Context, runtime larkQuestionRuntime, principal iam.Principal, target conversation.CardTarget, questionID string) (questions.Question, error) {
	items, err := runtime.ListUserQuestions(ctx, principal, target.WorkspaceID, target.ConversationID)
	if err != nil {
		return questions.Question{}, larkActionError(err)
	}
	for _, item := range items {
		if item.ID == questionID && (item.TurnID == target.TurnID || item.ParentTurnID == target.TurnID) {
			return item, nil
		}
	}
	return questions.Question{}, conversation.ErrNotFound
}

func (h larkChatActions) deliverAndCompleteDurableQuestion(ctx context.Context, runtime larkQuestionRuntime, principal iam.Principal, target conversation.CardTarget, job conversation.CardActionJob, q questions.Question) error {
	q, err := runtime.DeliverUserQuestion(ctx, principal, workspaceagent.DeliverUserQuestionRequest{WorkspaceID: target.WorkspaceID, ConversationID: target.ConversationID, QuestionID: q.ID, ExpectedRevision: q.Revision, IdempotencyKey: job.ID + ":deliver"})
	if err != nil {
		return larkActionError(err)
	}
	if q.DeliveryTurnID == "" {
		return conversation.ErrInvalid
	}
	now := time.Now().UTC()
	_, err = h.repository.BeginMessage(ctx, conversation.MessageBinding{Provider: target.Locator.Provider, TenantID: target.Locator.TenantID, ExternalMessageID: job.ID, EventID: job.ID, ExternalChatID: target.Locator.ExternalChatID, ExternalThreadID: target.Locator.ExternalThreadID, SenderExternalID: job.Event.SenderExternalID, UserID: target.UserID, WorkspaceID: target.WorkspaceID, AgentBotID: target.AgentBotID, ConversationID: target.ConversationID, SubmitKey: job.ID, State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		return err
	}
	_, err = h.repository.CompleteMessage(ctx, target.Locator.Provider, target.Locator.TenantID, job.ID, target.ConversationID, q.DeliveryTurnID, now)
	return err
}

func normalizeLarkQuestionAnswers(schema, raw json.RawMessage) (json.RawMessage, error) {
	return conversation.NormalizeQuestionAnswers(schema, raw)
}
