package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type CardActionContext = imgateway.CardActionContext

type CardPermissionOption = imgateway.CardPermissionOption

type CardPermission = imgateway.CardPermission

type CardQuestion = imgateway.CardQuestion

type CardAction = imgateway.CardAction

type CardActionEvent = imgateway.CardActionEvent

type CardActionHandler = imgateway.CardActionHandler

// CardTarget 来自已投递卡片及原始消息的持久记录，不采信客户端传入的执行用户。
type CardTarget struct {
	Locator                                                                   ThreadLocator
	ConversationID, TurnID, UserID, WorkspaceID, AgentBotID, SenderExternalID string
	Card                                                                      *ProgressCard
}

type CardActionJob struct {
	ID          string
	ActorUserID string
	Event       CardActionEvent
	Attempts    int
	LeaseToken  string
}

type CardActionStore interface {
	FindCardTarget(context.Context, CardActionEvent) (CardTarget, error)
	EnqueueCardAction(context.Context, CardActionJob, string, time.Time) error
	ClaimCardActions(context.Context, string, string, time.Time, int) ([]CardActionJob, error)
	FinishCardAction(context.Context, CardActionJob, string, time.Time) error
}

// CardActionExecutor 在已验证的执行身份下调用现有 Agent API；操作者另行记录供审计。
type CardActionExecutor interface {
	ExecuteCardAction(context.Context, CardTarget, AuthorizedActor, CardActionJob) error
}

// InteractionActions 接收独立事项token路由，旧卡继续使用原定位与执行器。
type InteractionActions interface {
	HandleCardAction(context.Context, CardActionEvent) error
	ExecuteQueued(context.Context, CardActionJob) error
}
type CardActions struct {
	interactions       InteractionActions
	application        *Application
	store              CardActionStore
	executor           CardActionExecutor
	provider, tenantID string
}

func NewCardActions(application *Application, store CardActionStore, executor CardActionExecutor, provider, tenantID string) (*CardActions, error) {
	if application == nil || store == nil || executor == nil || provider == "" || tenantID == "" {
		return nil, ErrInvalid
	}
	return &CardActions{application: application, store: store, executor: executor, provider: provider, tenantID: tenantID}, nil
}

func (actions *CardActions) SetInteractionActions(handler InteractionActions) {
	actions.interactions = handler
}

// HandleCardAction 校验原卡片、当前成员与操作权限后持久入队，快速应答平台回调。
// 同一审批相同答案重放收敛；换答案或跨群卡片返回冲突/拒绝，均不执行操作。
func (actions *CardActions) HandleCardAction(ctx context.Context, event CardActionEvent) error {
	if event.Action.ActionToken != "" || event.Action.Action == "interaction" {
		if actions.interactions == nil {
			return ErrInvalid
		}
		return actions.interactions.HandleCardAction(ctx, event)
	}
	if !imgateway.ValidCardAction(event) {
		return ErrInvalid
	}
	if event.Provider != actions.provider || event.TenantID != actions.tenantID {
		return ErrForbidden
	}
	target, actor, err := actions.authorize(ctx, event)
	if err != nil {
		return err
	}
	if err = validateActionOnCard(target.Card, event.Action); err != nil {
		return err
	}
	key := cardActionKey(event)
	raw, _ := json.Marshal(event.Action)
	digest := sha256.Sum256(raw)
	return actions.store.EnqueueCardAction(ctx, CardActionJob{ID: key, Event: event, ActorUserID: actor.UserID}, hex.EncodeToString(digest[:]), time.Now().UTC())
}

// validateActionOnCard 在持久入队前检查服务端卡片快照，错误输入不会占用一次性答案。
// 执行时仍由运行时检查最新请求；快照只负责及时反馈，不取代最终权限与状态检查。
func validateActionOnCard(card *ProgressCard, a CardAction) error {
	if card == nil {
		return ErrNotFound
	}
	switch a.Action {
	case "cancel":
		if card.TurnStatus != "queued" && card.TurnStatus != "running" {
			return ErrConflict
		}
	case "retry":
		if card.TurnStatus != "failed" && card.TurnStatus != "canceled" {
			return ErrConflict
		}
	case "permission":
		if card.Permission == nil || card.Permission.ID != a.RequestID {
			return ErrConflict
		}
		for _, option := range card.Permission.Options {
			if option.ID == a.OptionID {
				return nil
			}
		}
		return ErrInvalid
	case "answer", "decline":
		q := card.Question
		if q == nil || q.ID != a.QuestionID || q.Source != a.QuestionSource {
			return ErrConflict
		}
		if q.Source == "durable" {
			if q.Revision != a.ExpectedRevision {
				return ErrConflict
			}
			if a.Action == "answer" {
				_, err := NormalizeQuestionAnswers(q.Schema, a.Answers)
				return err
			}
		}
	}
	return nil
}

func cardActionKey(event CardActionEvent) string {
	a := event.Action
	kind := a.Action
	if kind == "answer" || kind == "decline" {
		kind = "question"
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{event.Provider, event.TenantID, a.TurnID, kind, a.RequestID, a.QuestionID}, "\x00")))
	return "lark-action-" + hex.EncodeToString(digest[:])
}

func (actions *CardActions) authorize(ctx context.Context, event CardActionEvent) (CardTarget, AuthorizedActor, error) {
	target, err := actions.store.FindCardTarget(ctx, event)
	if err != nil {
		return CardTarget{}, AuthorizedActor{}, err
	}
	a := event.Action
	if target.ConversationID != a.ConversationID || target.TurnID != a.TurnID || target.Locator.ExternalThreadID != a.ExternalThreadID || target.Locator.Provider != event.Provider || target.Locator.TenantID != event.TenantID || target.Locator.ExternalChatID != event.ExternalChatID {
		return CardTarget{}, AuthorizedActor{}, ErrForbidden
	}
	actor, err := actions.application.AuthorizeActor(ctx, InboundEvent{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ExternalChatID, SenderExternalID: event.SenderExternalID})
	if err != nil {
		return CardTarget{}, AuthorizedActor{}, err
	}
	if actor.Binding.WorkspaceID != target.WorkspaceID || actor.ExecutionUserID != target.UserID || actor.AgentBotID != target.AgentBotID {
		return CardTarget{}, AuthorizedActor{}, ErrThreadRebound
	}
	if event.SenderExternalID != target.SenderExternalID {
		return CardTarget{}, AuthorizedActor{}, ErrForbidden
	}
	return target, actor, nil
}

// Run 在执行前再次鉴权，避免排队期间被撤销的权限继续生效。重试沿用持久操作 ID。
func (actions *CardActions) Run(ctx context.Context, onError func(error)) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := actions.runOnce(ctx); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (actions *CardActions) runOnce(ctx context.Context) error {
	// 每次只租用一个操作，避免前一个慢请求耗尽同批后续操作的一分钟租约。
	jobs, err := actions.store.ClaimCardActions(ctx, actions.provider, actions.tenantID, time.Now().UTC(), 1)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if job.Event.Action.ActionToken != "" {
			if actions.interactions == nil {
				return ErrInvalid
			}
			operationCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			runErr := actions.interactions.ExecuteQueued(operationCtx, job)
			cancel()
			state := "completed"
			if runErr != nil {
				state = "retry"
				if errors.Is(runErr, ErrForbidden) || errors.Is(runErr, ErrConflict) || errors.Is(runErr, ErrInvalid) || errors.Is(runErr, ErrNotFound) {
					state = "rejected"
				}
			}
			if err = actions.store.FinishCardAction(ctx, job, state, time.Now().UTC()); err != nil {
				return err
			}
			continue
		}
		target, actor, runErr := actions.authorize(ctx, job.Event)
		if runErr == nil && actor.UserID != job.ActorUserID {
			runErr = ErrForbidden
		}
		if runErr == nil {
			operationCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			runErr = actions.executor.ExecuteCardAction(operationCtx, target, actor, job)
			cancel()
		}
		state := "completed"
		if runErr != nil {
			state = "retry"
			if job.Attempts >= 3 || errors.Is(runErr, ErrForbidden) || errors.Is(runErr, ErrConflict) || errors.Is(runErr, ErrInvalid) || errors.Is(runErr, ErrNotFound) || errors.Is(runErr, ErrThreadRebound) {
				state = "rejected"
			}
		}
		if err = actions.store.FinishCardAction(ctx, job, state, time.Now().UTC()); err != nil {
			return err
		}
		if state == "rejected" {
			event := job.Event
			// 回执只说明未执行，不能把运行时诊断或个人信息发到共享群。
			raw, _ := json.Marshal(outboxPayload{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ExternalChatID, ExternalThreadID: event.Action.ExternalThreadID, Text: "操作未完成：权限或任务状态已变化，请查看最新卡片。"})
			now := time.Now().UTC()
			_, err = actions.application.repository.EnqueueOutbox(ctx, Outbox{ID: job.ID + ":rejected", DedupeKey: job.ID + ":rejected", Kind: OutboxKindTurnRejected, Payload: raw, State: OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				return err
			}
		}
	}
	return nil
}
