package botchannel

import (
	"context"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// ReplyActionStore 读取原回答的持久定位；外部卡片 value 从不携带授权事实。
type ReplyActionStore interface {
	FindReply(context.Context, string) (Reply, error)
}

type replyActions struct {
	store    Store
	backend  Backend
	fallback imgateway.CardActionHandler
}

// NewReplyActions 为平台回答安装独立回调边界，保留既有 Agent 执行卡片处理器。
// 成功回执仅表示操作已持久入队；Engine 执行前再次核对原消息、身份和会话版本。
func NewReplyActions(store Store, backend Backend, fallback imgateway.CardActionHandler) (imgateway.CardActionHandler, error) {
	if store == nil || backend == nil {
		return nil, imgateway.ErrInvalid
	}
	if _, ok := store.(ReplyActionStore); !ok {
		return nil, errors.New("platform reply action store unavailable")
	}
	return &replyActions{store: store, backend: backend, fallback: fallback}, nil
}

func (actions *replyActions) HandleCardAction(ctx context.Context, in imgateway.CardActionEvent) error {
	if in.Action.Control != nil {
		return actions.enqueueControl(ctx, in)
	}
	if in.Action.ReplyID == "" {
		if actions.fallback == nil {
			return imgateway.ErrInvalid
		}
		return actions.fallback.HandleCardAction(ctx, in)
	}
	if !imgateway.ValidCardAction(in) {
		return imgateway.ErrInvalid
	}
	event := Event{Provider: in.Provider, TenantID: in.TenantID, ChatID: in.ExternalChatID,
		SenderID: in.SenderExternalID, Text: strings.TrimSpace(in.Action.Answer),
		ReplyAction: &ReplyAction{ReplyID: in.Action.ReplyID, Action: in.Action.Action, ExternalMessageID: in.ExternalMessageID}}
	original, _, _, err := authorizeReplyAction(ctx, actions.store, actions.backend, event)
	if err != nil {
		return err
	}
	// 一个原回答上的相同操作只接受一次，外部重复回调或换 event ID 不会重跑模型。
	event.EventID = stableID("reply-action", original.ID+"\x00"+in.Action.Action+"\x00"+event.Text)
	event.MessageID = original.Event.MessageID
	event.ThreadID = original.Session.ScopeID
	event.Group = original.Event.Group
	if in.Action.Action == "reply_regenerate" {
		event.Text = original.Event.Text
	}
	return actions.store.Enqueue(ctx, event)
}

func authorizeReplyAction(ctx context.Context, store Store, backend Backend, event Event) (Reply, Actor, Session, error) {
	invalid := func(err error) (Reply, Actor, Session, error) { return Reply{}, Actor{}, Session{}, err }
	action := event.ReplyAction
	if action == nil {
		return invalid(imgateway.ErrInvalid)
	}
	answer := ""
	if action.Action == "reply_followup" {
		answer = event.Text
	}
	if !imgateway.ValidCardAction(imgateway.CardActionEvent{Provider: event.Provider, TenantID: event.TenantID,
		ExternalChatID: event.ChatID, ExternalMessageID: action.ExternalMessageID, SenderExternalID: event.SenderID,
		Action: imgateway.CardAction{Action: action.Action, ReplyID: action.ReplyID, Answer: answer}}) {
		return invalid(imgateway.ErrInvalid)
	}
	reader, ok := store.(ReplyActionStore)
	if !ok {
		return invalid(errors.New("platform reply action store unavailable"))
	}
	original, err := reader.FindReply(ctx, action.ReplyID)
	if errors.Is(err, ErrNotFound) {
		return invalid(imgateway.ErrNotFound)
	}
	if err != nil {
		return invalid(err)
	}
	if !replySupportsAnswerActions(original) || original.ExternalMessageID == "" || original.ExternalMessageID != action.ExternalMessageID ||
		original.Event.Provider != event.Provider || original.Event.TenantID != event.TenantID || original.Event.ChatID != event.ChatID || original.Event.SenderID != event.SenderID {
		return invalid(imgateway.ErrForbidden)
	}
	if action.Action == "reply_regenerate" && original.Session.Mode == "fusion-bot" && (original.View == nil || original.View.Answer == nil || !original.View.Answer.CanRegenerate) {
		return invalid(imgateway.ErrForbidden)
	}
	event.Group = original.Event.Group
	actor, err := backend.Resolve(ctx, event)
	if err != nil {
		return invalid(replyAuthorizationError(err))
	}
	if actor.UserID != original.Session.UserID {
		return invalid(imgateway.ErrForbidden)
	}
	if err = backend.CanDeliver(ctx, actor, *original.Session); err != nil {
		return invalid(replyAuthorizationError(err))
	}
	current, err := store.LoadSession(ctx, *original.Session)
	if errors.Is(err, ErrNotFound) {
		return invalid(imgateway.ErrConflict)
	}
	if err != nil {
		return invalid(err)
	}
	// 原回答保存的是提交前 CAS 版本。新消息、模式切换和清理上下文都会使旧操作失效。
	if !sameConversationBoundary(current, *original.Session) || current.AnswerEpoch != original.Session.AnswerEpoch || (original.Session.AnswerEpoch == 0 && current.Revision != original.Session.Revision+1) {
		return invalid(imgateway.ErrConflict)
	}
	return original, actor, current, nil
}

func replyAuthorizationError(err error) error {
	if errors.Is(err, ErrUnauthorized) {
		return errors.Join(imgateway.ErrForbidden, err)
	}
	return err
}

func replySupportsAnswerActions(reply Reply) bool {
	session := reply.Session
	if reply.Streaming || session == nil || session.Group != reply.Event.Group || session.ScopeID == "" || session.UserID == "" {
		return false
	}
	if reply.View != nil && reply.View.Assistant != nil {
		return session.Mode == "assistant" && reply.View.Assistant.State == "completed" && session.AssistantTurn != nil && session.AssistantTurn.ID == reply.View.Assistant.TurnID
	}
	if session.Mode == "fusion-bot" {
		return reply.View != nil && reply.View.Answer != nil && reply.View.Answer.TurnID != ""
	}
	if session.Mode != "assistant" || session.WorkspaceID != "" {
		return false
	}
	history := session.History
	n := len(history)
	return n >= 2 && history[n-2].Role == "user" && history[n-2].Text == strings.TrimSpace(reply.Event.Text) && history[n-1].Role == "assistant" && history[n-1].Text == reply.Text
}

func (engine *Engine) processReplyAction(ctx context.Context, job Job) error {
	original, actor, session, err := authorizeReplyAction(ctx, engine.store, engine.backend, job.Event)
	if err != nil {
		if errors.Is(err, imgateway.ErrNotFound) || errors.Is(err, imgateway.ErrConflict) || errors.Is(err, imgateway.ErrForbidden) || errors.Is(err, imgateway.ErrInvalid) {
			return engine.finishText(ctx, job, nil, nil, "这条回答已失效或会话已更新，请在最新回答下操作，或直接发送新问题。")
		}
		return err
	}
	job.ReplyTo, job.Threaded = original.ReplyTo, original.Threaded
	text := job.Event.Text
	if job.Event.ReplyAction.Action == "reply_regenerate" {
		text = original.Event.Text
		// 去掉上一版问答再请求原问题；保留旧卡片，不将旧答案重复塞进模型上下文。
		if session.Mode == "assistant" {
			session.History = append([]Message(nil), original.Session.History[:len(original.Session.History)-2]...)
		}
	}
	// 表单内容始终作为自然语言，不经斜杠指令解析，防止追问误触发管理命令。
	input := Input{Text: text, IdempotencyKey: stableID("input", job.ID)}
	return engine.processInput(ctx, job, actor, session, input)
}
