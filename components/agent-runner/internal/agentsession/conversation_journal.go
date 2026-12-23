package agentsession

import (
	"context"
	"errors"
	"time"
)

type conversationJournalContextKey struct{}

// WithConversationJournal 标记由 Conversation 服务提交原生事件的执行，避免 Manager 重复同步正文。
// 调用方必须等待持久化队列收尾，且配置 NativeEventHistory 提供恢复来源。
func WithConversationJournal(ctx context.Context) context.Context {
	return context.WithValue(ctx, conversationJournalContextKey{}, true)
}

func conversationJournalEnabled(ctx context.Context) bool {
	enabled, _ := ctx.Value(conversationJournalContextKey{}).(bool)
	return enabled
}

func (m *Manager) loadExternalTurnEvents(parent context.Context, t *turn) error {
	if m.cfg.NativeEventHistory == nil {
		return errors.New("conversation event history unavailable")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	events, err := m.cfg.NativeEventHistory(ctx, t.WorkspaceID, t.ConversationID, t.TurnID)
	if err != nil {
		return err
	}
	for i, event := range events {
		if event.Sequence != uint64(i+1) {
			return errors.New("invalid conversation event sequence")
		}
	}
	t.Events = events
	return nil
}
