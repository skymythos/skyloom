package botchannel

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// prepareProgress 先保存占位，再暴露回调；进度和终态始终复用同一持久回复。
func (engine *Engine) prepareProgress(ctx context.Context, job Job, session Session, input *Input) error {
	if err := engine.seedAssistantVersion(ctx, input); err != nil {
		return err
	}
	progress := engine.reply(job, &session, "正在思考…")
	progress.ID, progress.Streaming = input.ReplyID, true
	progress.View = assistantProgressView(session, input)
	// 流程选择完成前不发布助手占位，避免自然语言启动额外产生受理文字。
	if input.PlatformBotID == "" {
		if err := engine.store.PublishProgress(ctx, job, *progress); err != nil {
			return err
		}
	}
	throttle := assistantProgressThrottle{}
	input.ProgressSnapshot = func(ctx context.Context, text string, authority PlatformAuthority, view *imgateway.AssistantTurnView) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !throttle.accepts(text, view) {
			return nil
		}
		if err := engine.publishAssistantProgress(ctx, job, session, input.ReplyID, text, authority, view); err != nil {
			return err
		}
		throttle.record(text, view)
		return nil
	}
	input.ProgressWithAuthority = func(ctx context.Context, text string, authority PlatformAuthority) error {
		return input.ProgressSnapshot(ctx, text, authority, nil)
	}
	input.Progress = func(ctx context.Context, text string) error {
		return input.ProgressWithAuthority(ctx, text, PlatformAuthority{})
	}
	return nil
}

func assistantProgressView(session Session, input *Input) *imgateway.ConversationView {
	if session.Mode != "assistant" && session.Mode != "" {
		return nil
	}
	view := &imgateway.AssistantTurnView{TurnID: input.IdempotencyKey, Version: max(1, input.AssistantVersion), State: "running"}
	if turn := session.AssistantTurn; turn != nil && turn.ID == input.IdempotencyKey {
		view = turn.View()
		view.Version++
		view.Version = max(view.Version, input.AssistantVersion)
		view.State = "running"
	}
	return &imgateway.ConversationView{Assistant: view}
}

// seedAssistantVersion 从已发布快照恢复版本；崩溃前的进度可能领先尚未提交的会话。
func (engine *Engine) seedAssistantVersion(ctx context.Context, input *Input) error {
	reader, ok := engine.store.(ReplyActionStore)
	if !ok {
		return nil
	}
	previous, err := reader.FindReply(ctx, input.ReplyID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if previous.View != nil && previous.View.Assistant != nil && previous.View.Assistant.TurnID == input.IdempotencyKey {
		input.AssistantVersion = previous.View.Assistant.Version + 1
	}
	return nil
}
func (engine *Engine) publishAssistantProgress(ctx context.Context, job Job, session Session, replyID, text string, authority PlatformAuthority, view *imgateway.AssistantTurnView) error {
	value := engine.reply(job, &session, text)
	value.ID, value.Streaming = replyID, true
	if view != nil {
		value.View = &imgateway.ConversationView{Assistant: view}
	}
	if authority.Fingerprint != "" {
		session.PlatformAuthority = &authority
		value.Session = &session
	}
	return engine.store.PublishProgress(ctx, job, *value)
}
