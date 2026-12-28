package workspaceagent

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ErrMessageReferenceInvalid 表示来源不可引用或不属于当前会话。
var ErrMessageReferenceInvalid = errors.New("message reference is unavailable")

const messageReferenceMaxBytes = 8192

// resolveMessageReference 从已授权会话读取快照；失败重试沿用原消息的快照。
// 来源不存在或跨会话时返回错误，调用方不得继续创建消息或执行。
func (a *Application) resolveMessageReference(ctx context.Context, user string, q SubmitTurnRequest) (*api.MessageReference, error) {
	if q.ConversationID == "" {
		return nil, ErrMessageReferenceInvalid
	}
	detail, err := a.turns.GetConversationState(ctx, user, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return nil, err
	}
	if q.RetryTurnID != "" {
		if status := turnStatusForRetry(detail.Turns, q.RetryTurnID); status != "" && status != TurnFailed {
			return nil, ErrConflict
		}
		return retryMessageReference(detail, q.RetryTurnID, q.ReferencedMessageID)
	}
	for _, m := range detail.Messages {
		if m.ID == q.ReferencedMessageID && m.ConversationID == q.ConversationID && (m.Role == "user" || m.Role == "assistant") && strings.TrimSpace(m.Text) != "" {
			return snapshotMessageReference(m), nil
		}
	}
	return nil, ErrMessageReferenceInvalid
}

func turnStatusForRetry(turns []Turn, turnID string) TurnStatus {
	for _, turn := range turns {
		if turn.ID == turnID {
			return turn.Status
		}
	}
	return ""
}

func retryMessageReference(detail ConversationDetail, turnID, requestedID string) (*api.MessageReference, error) {
	messageID := ""
	for _, turn := range detail.Turns {
		if turn.ID == turnID {
			messageID = turn.MessageID
			break
		}
	}
	for _, message := range detail.Messages {
		if message.ID != messageID || message.Role != "user" {
			continue
		}
		if !sameMessageReferenceID(message.MessageReference, requestedID, true) {
			return nil, ErrMessageReferenceInvalid
		}
		return message.MessageReference, nil
	}
	return nil, ErrMessageReferenceInvalid
}

func sameMessageReferenceID(ref *api.MessageReference, id string, retry bool) bool {
	if retry && id == "" {
		return true
	}
	return ref == nil && id == "" || ref != nil && ref.MessageID == id
}

func snapshotMessageReference(m Message) *api.MessageReference {
	text := strings.ToValidUTF8(m.Text, "�")
	truncated := len(text) > messageReferenceMaxBytes
	if truncated {
		text = text[:messageReferenceMaxBytes]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	created := m.CreatedAt
	return &api.MessageReference{ConversationID: m.ConversationID, MessageID: m.ID, Role: m.Role, Text: text, CreatedAt: &created, Truncated: truncated}
}
