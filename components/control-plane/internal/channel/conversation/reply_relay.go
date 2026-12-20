package conversation

import (
	"context"
	"strings"
	"time"
)

// ReplyCandidate is a terminal Turn that has not been relayed yet. Status is
// the Workspace Agent Turn status (succeeded, failed or canceled).
type ReplyCandidate struct {
	Locator        ThreadLocator
	ConversationID string
	TurnID         string
	Status         string
	Text           string
	FailureMessage string
	// FailureCode is the Workspace Agent failure code of a failed Turn. It
	// selects the member-facing text for governance refusals and is never shown
	// to the member itself.
	FailureCode string
}

type ReplyCandidateSource interface {
	ListReplyCandidates(context.Context, int) ([]ReplyCandidate, error)
}

type ReplyRelay struct {
	source      ReplyCandidateSource
	application *Application
}

func NewReplyRelay(source ReplyCandidateSource, application *Application) (*ReplyRelay, error) {
	if source == nil || application == nil {
		return nil, ErrInvalid
	}
	return &ReplyRelay{source: source, application: application}, nil
}

// Relay enqueues the outbox row for one candidate. A Turn that produced
// assistant text is relayed as assistant.reply even when it ended failed or
// canceled afterwards: the answer exists and is what the member asked for,
// so it is delivered with the terminal status noted on a trailing line. Only
// a terminal Turn without text becomes turn.failed, so the thread never
// stays silent.
func (relay *ReplyRelay) Relay(ctx context.Context, candidate ReplyCandidate) (Outbox, error) {
	text := strings.TrimSpace(candidate.Text)
	switch candidate.Status {
	case "failed", "canceled":
		if text == "" {
			return relay.application.EnqueueTurnFailure(ctx, candidate.Locator, candidate.ConversationID, candidate.TurnID, FailureReplyText(candidate.Status, candidate.FailureMessage))
		}
		return relay.application.EnqueueAssistantReply(ctx, candidate.Locator, candidate.ConversationID, candidate.TurnID, text+"\n"+TerminalStatusNote(candidate.Status, candidate.FailureMessage))
	}
	if text == "" {
		return relay.application.EnqueueTurnFailure(ctx, candidate.Locator, candidate.ConversationID, candidate.TurnID, FailureReplyText("failed", "没有生成回复。"))
	}
	return relay.application.EnqueueAssistantReply(ctx, candidate.Locator, candidate.ConversationID, candidate.TurnID, text)
}

// TerminalStatusNote is the parenthesised line appended to an answer whose
// Turn ended failed or canceled after the answer was produced. It reuses the
// sanitized single-line failure text so diagnostics never reach the chat.
func TerminalStatusNote(status, failureMessage string) string {
	if status == "canceled" {
		return "（本轮随后被取消）"
	}
	return "（本轮随后" + strings.TrimSuffix(strings.TrimPrefix(FailureReplyText(status, failureMessage), "任务"), "。") + "）"
}

func (relay *ReplyRelay) Run(ctx context.Context, interval time.Duration, limit int, onError func(error)) {
	if interval <= 0 || limit <= 0 {
		if onError != nil {
			onError(ErrInvalid)
		}
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		candidates, err := relay.source.ListReplyCandidates(ctx, limit)
		if err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		for _, candidate := range candidates {
			if _, err = relay.Relay(ctx, candidate); err != nil && ctx.Err() == nil && onError != nil {
				onError(err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
