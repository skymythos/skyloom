package application

import (
	"context"
	"strings"

	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func newAssistantTurn(input botchannel.Input, session botchannel.Session, principal iam.Principal) *botchannel.AssistantTurn {
	return &botchannel.AssistantTurn{ID: input.IdempotencyKey, Version: max(1, input.AssistantVersion), State: "running", ReplyID: input.ReplyID, RequestID: input.IdempotencyKey, OriginalText: input.Text, ContextEpoch: session.ContextEpoch, Fingerprint: platformPrincipalFingerprint(principal)}
}

func (backend *larkPlatformBackend) submitAssistant(ctx context.Context, actor botchannel.Actor, session botchannel.Session, principal iam.Principal, input botchannel.Input) (botchannel.Result, error) {
	if turn := session.AssistantTurn; legacyAssistantInFlight(turn) {
		// 旧 running 回合只接受原持久消息恢复，其他输入不能覆盖待确认或执行中的任务。
		if turn.State != "running" || turn.ID != input.IdempotencyKey || turn.ID == "" {
			return assistantTurnResult(session), nil
		}
		input.Text = turn.OriginalText
	}
	session.AssistantTurn = newAssistantTurn(input, session, principal)
	text, err := backend.respondAssistant(ctx, actor, &session, principal, input)
	if err != nil {
		return botchannel.Result{}, err
	}
	turn := session.AssistantTurn
	turn.Version++
	turn.Text = text
	if turn.State == "running" {
		turn.State = "completed"
	}
	if turn.State == "completed" {
		appendAssistantHistory(&session, input.Text, text)
	}
	return assistantTurnResult(session), nil
}

func (backend *larkPlatformBackend) respondAssistant(ctx context.Context, actor botchannel.Actor, session *botchannel.Session, principal iam.Principal, input botchannel.Input) (string, error) {
	ctx = backend.withChannelBotName(ctx)
	if assistant, ok := backend.Assistant.(larkPlatformTurnAssistant); ok {
		previous := session.PlatformAuthority
		if validator, validates := backend.Assistant.(platformAssistantDeliveryValidator); validates && validator.ValidateDelivery(ctx, actor, *session) != nil {
			session.History, previous = nil, nil
		}
		session.PlatformAuthority = &botchannel.PlatformAuthority{Fingerprint: platformPrincipalFingerprint(principal)}
		if previous != nil && len(previous.Reads) < 12 {
			session.PlatformAuthority.Reads = append([]botchannel.PlatformReadCheck(nil), previous.Reads...)
		} else if previous != nil {
			session.History = nil
		}
		return assistant.RespondTurn(ctx, actor, *session, input)
	}
	if streaming, ok := backend.Assistant.(larkPlatformStreamingAssistant); ok && input.Progress != nil {
		return streaming.RespondStreaming(ctx, actor, *session, input.Text, input.Progress)
	}
	return backend.Assistant.Respond(ctx, actor, *session, input.Text)
}

func (a *larkPlatformAssistant) confirmationRequired(session botchannel.Session, input botchannel.Input, authority *assistantAuthorityRecorder, pending *botchannel.AssistantPreparedOperation) string {
	turn := session.AssistantTurn
	turn.Version++
	turn.State, turn.Pending = "confirmation_required", pending
	markAssistantAwaitingConfirmation(turn)
	// 确认卡与此前查询共享读取依据；撤权后不得通过清除证明继续投递旧资料。
	*session.PlatformAuthority = authority.snapshot()
	turn.Text = "请确认以下操作，确认前不会执行。\n\n" + pending.Summary
	return turn.Text
}

func assistantTurnResult(session botchannel.Session) botchannel.Result {
	turn := session.AssistantTurn
	return botchannel.Result{Session: session, Text: turn.Text, Assistant: turn.View(), ReplyID: turn.ReplyID}
}

func appendAssistantHistory(session *botchannel.Session, user, text string) {
	if session.PlatformAuthority != nil && session.PlatformAuthority.ResetHistory {
		session.History = nil
		session.PlatformAuthority.ResetHistory = false
	}
	session.History = append(session.History, botchannel.Message{Role: "user", Text: strings.TrimSpace(user)}, botchannel.Message{Role: "assistant", Text: text})
	if len(session.History) > platformAssistantHistoryLimit {
		session.History = append([]botchannel.Message(nil), session.History[len(session.History)-platformAssistantHistoryLimit:]...)
	}
}
