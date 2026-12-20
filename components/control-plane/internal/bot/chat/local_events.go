package workspaceagent

import (
	"context"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type localEventFetcher func(uint64, bool) ([]Event, error)

// subscribeLocalEvents 每次会话流建连重新探测能力，不把旧 runtime 的结果带到新代次。
// 合法 state.snapshot 已通过 transport 的当前 generation 校验 → 使用 events.watch；
// 只有明确 invalid/unsupported 才保留旧 events 轮询。不可用、撤权、NotFound 直接返回错误。
func (r *LocalConversationRepository) subscribeLocalEvents(ctx context.Context, user, workspace, conversation string, after uint64) (EventSubscription, error) {
	_, probeErr := r.WatchLocalStateChanges(ctx, user, workspace, nil)
	if probeErr != nil && !errors.Is(probeErr, ErrInvalid) {
		return EventSubscription{}, probeErr
	}
	watch := probeErr == nil
	fetch := func(cursor uint64, wait bool) ([]Event, error) {
		operation := "events"
		if wait {
			operation = api.OperationEventsWatch
		}
		var batch []Event
		err := r.call(ctx, user, api.Request{Operation: operation, WorkspaceID: workspace, ConversationID: conversation, AfterCursor: cursor, Limit: 256}, &batch)
		return batch, err
	}
	backlog, err := fetch(after, false)
	if err != nil {
		return EventSubscription{}, err
	}
	if len(backlog) > 0 {
		after = backlog[len(backlog)-1].Cursor
	}
	channel := make(chan Event)
	go safego.Run("chat.stream_local_events", func() { streamLocalEvents(ctx, channel, after, watch, fetch) })
	return EventSubscription{ID: conversation, Backlog: backlog, Events: channel}, nil
}

func streamLocalEvents(ctx context.Context, channel chan<- Event, cursor uint64, watch bool, fetch localEventFetcher) {
	defer close(channel)
	for ctx.Err() == nil {
		batch, err := fetch(cursor, watch)
		if err != nil {
			return
		}
		cursor, err = publishLocalEventPage(ctx, channel, cursor, batch)
		if err != nil {
			return
		}
		if !watch && len(batch) < 256 && !waitLegacyLocalEvents(ctx) {
			return
		}
	}
}

func publishLocalEventPage(ctx context.Context, channel chan<- Event, cursor uint64, batch []Event) (uint64, error) {
	for _, event := range batch {
		select {
		case channel <- event:
			cursor = event.Cursor
		case <-ctx.Done():
			return cursor, ctx.Err()
		}
	}
	return cursor, nil
}

// 只有明确缺少新协议的旧 runtime 使用原有300ms兼容节奏；新 runtime 不调用此方法。
func waitLegacyLocalEvents(ctx context.Context) bool {
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
