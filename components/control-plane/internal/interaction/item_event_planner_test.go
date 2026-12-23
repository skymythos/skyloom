package interaction

import (
	"context"
	"errors"
	"testing"
)

type plannerEvents struct {
	event               ItemEvent
	completed, deferred bool
}

func (s *plannerEvents) PendingItemEvents(context.Context, int) ([]ItemEvent, error) {
	return []ItemEvent{s.event}, nil
}
func (s *plannerEvents) CompleteItemEvent(context.Context, string) error {
	s.completed = true
	return nil
}
func (s *plannerEvents) DeferItemEvent(context.Context, string) error { s.deferred = true; return nil }

type plannerDeliveries struct {
	DeliveryStore
	event NotificationEvent
	err   error
}

func (s *plannerDeliveries) PlanDeliveries(_ context.Context, e NotificationEvent, _ []DeliveryTarget) error {
	s.event = e
	return s.err
}

type plannerPolicy struct{}

func (plannerPolicy) Targets(context.Context, NotificationEvent) ([]DeliveryTarget, error) {
	return nil, nil
}
func (plannerPolicy) AuthorizeDelivery(context.Context, NotificationDelivery) error { return nil }
func TestItemEventPlannerUsesStableSourceAndOnlyAcknowledgesDurablePlan(t *testing.T) {
	events := &plannerEvents{event: ItemEvent{EventID: "item:2", SourceKey: "item", WorkspaceID: "ws", ItemID: "item", RecipientUserID: "user", Revision: 2}}
	store := &plannerDeliveries{err: ErrUnavailable}
	// 没有选中目标也必须持久规划；无需调用发送器。
	service := &DeliveryService{store: store, policy: plannerPolicy{}}
	p := ItemEventPlanner{Events: events, Deliveries: service}
	worked, err := p.ProcessOne(context.Background())
	if !worked || !errors.Is(err, ErrUnavailable) || events.completed || !events.deferred {
		t.Fatalf("worked=%v events=%+v err=%v", worked, events, err)
	}
	store.err = nil
	_, err = p.ProcessOne(context.Background())
	if err != nil || !events.completed || store.event.SourceKey != "item" || store.event.Revision != 2 {
		t.Fatalf("event=%+v err=%v", store.event, err)
	}
}
