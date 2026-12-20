package lark

import "github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

// replyDelivery 是飞书 CardKit 的私有检查点。JSON 字段保持已有数据库记录兼容；
// 平台只持久化这些字节，恢复时由同一提供方解释，不将序号或卡片 ID 暴露到 Bot 领域。
type replyDelivery struct {
	CardID           string         `json:"cardId,omitempty"`
	MessageID        string         `json:"messageId,omitempty"`
	Sequence         int            `json:"sequence"`
	Pending          *cardOperation `json:"pending,omitempty"`
	Closed           bool           `json:"closed,omitempty"`
	Mutable          bool           `json:"mutable,omitempty"`
	StreamExpired    bool           `json:"streamExpired,omitempty"`
	StaticCard       bool           `json:"staticCard,omitempty"`
	CardHash         string         `json:"cardHash,omitempty"`
	MetaHash         string         `json:"metaHash,omitempty"`
	AssistantTurnID  string         `json:"assistantTurnId,omitempty"`
	AssistantState   string         `json:"assistantState,omitempty"`
	AssistantVersion uint64         `json:"assistantVersion,omitempty"`
	AssistantText    string         `json:"assistantText,omitempty"`
}
type cardOperation struct {
	Sequence         int    `json:"sequence"`
	UUID             string `json:"uuid"`
	Kind             string `json:"kind"`
	Text             string `json:"text,omitempty"`
	ContinueStream   bool   `json:"continueStream,omitempty"`
	MetaHash         string `json:"metaHash,omitempty"`
	AssistantTurnID  string `json:"assistantTurnId,omitempty"`
	AssistantState   string `json:"assistantState,omitempty"`
	AssistantVersion uint64 `json:"assistantVersion,omitempty"`
}

// advanceDelivery 应用一次 CardKit 检查点转换。
// 原因：平台只保存不解释渠道 JSON；插件必须在发起下一次远程操作前保护卡片定位、
// 单调 sequence 和不可重写的 pending 操作，避免超时恢复把较旧状态写回卡片。
// 输入 → 输出：current 是本次操作前已持久化检查点，requested 是发送器期望保存
// 的后继状态；成功时返回补全原有 CardID/MessageID 的后继状态，非法倒序、改定位、
// 改 pending 或重开终态卡片返回 imgateway.ErrConflict；助手暂停仅允许已持久化的
// reopen 操作重新开启，且不得改变回合定位或倒退版本。
func advanceDelivery(current, requested replyDelivery) (replyDelivery, error) {
	next, err := advanceAssistantDelivery(current, requested)
	if err != nil {
		return replyDelivery{}, err
	}
	if current.StaticCard && !next.StaticCard {
		return replyDelivery{}, imgateway.ErrConflict
	}
	if next.StaticCard {
		if next.CardID != "" || next.Pending != nil || !next.Closed || next.Sequence != current.Sequence {
			return replyDelivery{}, imgateway.ErrConflict
		}
		if !current.StaticCard && (current.CardID != "" || current.MessageID != "" || current.Pending != nil && current.Pending.Kind != "create") {
			return replyDelivery{}, imgateway.ErrConflict
		}
	}
	if current.CardID != "" {
		if next.CardID != "" && next.CardID != current.CardID {
			return replyDelivery{}, imgateway.ErrConflict
		}
		next.CardID = current.CardID
	}
	if current.MessageID != "" {
		if next.MessageID != "" && next.MessageID != current.MessageID {
			return replyDelivery{}, imgateway.ErrConflict
		}
		next.MessageID = current.MessageID
	}
	// 静态卡创建时流已关闭但消息尚未发送，只允许首个 send 补足消息定位。
	closedSend := current.CardID != "" && current.MessageID == "" && next.Pending != nil && next.Pending.Kind == "send"
	reopening := assistantReopenTransition(current, next)
	if next.Sequence < current.Sequence || current.Closed && !reopening && (!next.Closed || !current.Mutable && !current.StreamExpired && (next.Pending != nil && !closedSend || next.Sequence != current.Sequence)) {
		return replyDelivery{}, imgateway.ErrConflict
	}
	if current.Closed && next.Pending != nil && next.Pending.Kind != "update" && !reopening && !closedSend && (current.Mutable || current.StreamExpired) {
		return replyDelivery{}, imgateway.ErrConflict
	}
	if current.Pending != nil {
		if !knownCardOperationKind(current.Pending.Kind) {
			return replyDelivery{}, imgateway.ErrConflict
		}
		if next.Pending != nil {
			if !knownCardOperationKind(next.Pending.Kind) || next.Sequence != current.Sequence {
				return replyDelivery{}, imgateway.ErrConflict
			}
			if *next.Pending == *current.Pending {
				return next, nil
			}
			if current.Pending.Kind == "content" && next.Pending.Kind == "update" && current.Pending.Sequence == next.Pending.Sequence && current.Pending.UUID != next.Pending.UUID && next.Pending.UUID != "" {
				return next, nil
			}
			if assistantContentReopen(current.Pending, next.Pending) {
				return next, nil
			}
			if current.Pending.Kind == "update" && next.Pending.Kind == "update" && current.Pending.Sequence == next.Pending.Sequence && current.Pending.UUID != next.Pending.UUID && next.Pending.UUID != "" {
				// Only an explicitly rejected streaming update may switch to a
				// non-streaming card at the same sequence. Unknown results keep UUID.
				wasStreaming, oldErr := cardStreamingMode(current.Pending.Text)
				isStreaming, newErr := cardStreamingMode(next.Pending.Text)
				if oldErr == nil && newErr == nil && wasStreaming && !isStreaming {
					return next, nil
				}
			}
			return replyDelivery{}, imgateway.ErrConflict
		}
		if cardOperationConsumesSequence(current.Pending.Kind) && next.Sequence != current.Pending.Sequence {
			return replyDelivery{}, imgateway.ErrConflict
		}
		if !cardOperationConsumesSequence(current.Pending.Kind) && next.Sequence != current.Sequence {
			return replyDelivery{}, imgateway.ErrConflict
		}
		return next, nil
	}
	if next.Pending != nil {
		if next.Sequence != current.Sequence || next.Pending.UUID == "" || !knownCardOperationKind(next.Pending.Kind) {
			return replyDelivery{}, imgateway.ErrConflict
		}
		wantSequence := current.Sequence
		if cardOperationConsumesSequence(next.Pending.Kind) {
			wantSequence++
		}
		if next.Pending.Sequence != wantSequence {
			return replyDelivery{}, imgateway.ErrConflict
		}
		return next, nil
	}
	if next.Sequence != current.Sequence {
		return replyDelivery{}, imgateway.ErrConflict
	}
	return next, nil
}

func cardOperationConsumesSequence(kind string) bool {
	switch kind {
	case "content", "settings", "reopen", "update":
		return true
	}
	return false
}

func knownCardOperationKind(kind string) bool {
	switch kind {
	case "create", "send", "content", "settings", "reopen", "update":
		return true
	}
	return false
}
