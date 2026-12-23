package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const OutboxKindTurnAccepted = imgateway.OutboxKindTurnAccepted
const OutboxKindAssistantReply = imgateway.OutboxKindAssistantReply
const OutboxKindTurnFailed = imgateway.OutboxKindTurnFailed
const OutboxKindTurnRejected = imgateway.OutboxKindTurnRejected
const OutboxKindProgress = imgateway.OutboxKindProgress

type OutboxPayload = outboxPayload

type outboxPayload = imgateway.OutboxPayload

// EnqueueAssistantReply is called by the Workspace Agent terminal-event bridge.
// It never picks a chat from a Workspace or AgentBot id: the pre-provisioned
// ThreadBinding remains the only delivery authority.
func (application *Application) EnqueueAssistantReply(ctx context.Context, locator ThreadLocator, conversationID, turnID, text string) (Outbox, error) {
	return application.enqueueThreadReply(ctx, locator, conversationID, turnID, text, OutboxKindAssistantReply, "assistant-reply:")
}

// EnqueueTurnFailure reports a failed or canceled Turn into its thread. The
// text must already be sanitized by the caller (see FailureReplyText).
func (application *Application) EnqueueTurnFailure(ctx context.Context, locator ThreadLocator, conversationID, turnID, text string) (Outbox, error) {
	return application.enqueueThreadReply(ctx, locator, conversationID, turnID, text, OutboxKindTurnFailed, "turn-failed:")
}

func (application *Application) enqueueThreadReply(ctx context.Context, locator ThreadLocator, conversationID, turnID, text, kind, dedupePrefix string) (Outbox, error) {
	if application == nil || !locator.valid() || strings.TrimSpace(turnID) == "" {
		return Outbox{}, ErrInvalid
	}
	return application.enqueueKeyedThreadReply(ctx, locator, conversationID, turnID, text, kind, dedupePrefix+locator.Provider+":"+locator.TenantID+":"+turnID, "")
}

func (application *Application) enqueueKeyedThreadReply(ctx context.Context, locator ThreadLocator, conversationID, turnID, text, kind, dedupe, runID string) (Outbox, error) {
	if application == nil || !locator.valid() || strings.TrimSpace(conversationID) == "" || strings.TrimSpace(turnID) == "" || strings.TrimSpace(text) == "" || strings.TrimSpace(dedupe) == "" {
		return Outbox{}, ErrInvalid
	}
	binding, err := application.repository.GetThreadBinding(ctx, locator)
	if err != nil {
		return Outbox{}, err
	}
	if binding.ConversationID != conversationID {
		return Outbox{}, ErrForbidden
	}
	payload, _ := json.Marshal(outboxPayload{Provider: locator.Provider, TenantID: locator.TenantID, ExternalChatID: locator.ExternalChatID, ExternalThreadID: locator.ExternalThreadID, ConversationID: conversationID, TurnID: turnID, Text: text, RunID: runID})
	now := application.now().UTC()
	return application.repository.EnqueueOutbox(ctx, Outbox{ID: dedupe, DedupeKey: dedupe, Kind: kind, Payload: payload, State: OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
}

const failureReplyLimit = 200

// FailureReplyText renders the user-facing failure line for a terminal Turn.
// Only the first line of the stored failure message is used and it is capped,
// so multi-line diagnostics (stack traces, request dumps) never reach the
// chat. Callers must not pass raw error chains that embed credentials.
func FailureReplyText(status, failureMessage string) string {
	if status == "canceled" {
		return "任务已取消。"
	}
	// A deferred-MCP startup teardown is not a member-visible failure, so it
	// is dropped here and the generic line is used instead (design §12.y).
	line := SanitizeFailureMessage(failureMessage)
	if index := strings.IndexAny(line, "\r\n"); index >= 0 {
		line = line[:index]
	}
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) > failureReplyLimit {
		runes := []rune(line)
		line = string(runes[:failureReplyLimit]) + "…"
	}
	if line == "" {
		return "任务执行失败。"
	}
	return "任务执行失败：" + line
}
