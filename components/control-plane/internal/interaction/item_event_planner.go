package interaction

import (
	"context"
	"errors"
)

type ItemEventStore interface {
	PendingItemEvents(context.Context, int) ([]ItemEvent, error)
	CompleteItemEvent(context.Context, string) error
	DeferItemEvent(context.Context, string) error
}

// ItemEventPlanner 在投递目标持久化成功后才确认来源事件；崩溃重读仍固定原事件身份。
type ItemEventPlanner struct {
	Events     ItemEventStore
	Deliveries *DeliveryService
}

func (p ItemEventPlanner) ProcessOne(ctx context.Context) (bool, error) {
	if p.Events == nil || p.Deliveries == nil {
		return false, ErrInvalid
	}
	events, err := p.Events.PendingItemEvents(ctx, 1)
	if err != nil {
		return false, err
	}
	if len(events) == 0 {
		return false, nil
	}
	event := events[0]
	err = p.Deliveries.Plan(ctx, NotificationEvent{WorkspaceID: event.WorkspaceID, RecipientUserID: event.RecipientUserID, SourceKey: event.SourceKey, ItemID: event.ItemID, Revision: event.Revision, Title: "任务审核有更新", Detail: event.Title})
	if err != nil {
		return true, errors.Join(err, p.Events.DeferItemEvent(ctx, event.EventID))
	}
	return true, p.Events.CompleteItemEvent(ctx, event.EventID)
}
