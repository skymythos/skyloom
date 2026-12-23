package workspaceagent

import (
	"context"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// SubscribeEvents 为 SSE 订阅方桥接个人沙箱唤醒等待期，在沙箱就绪投递完成后无缝接续 Runner 真实事件流。
func (a *Application) SubscribeEvents(ctx context.Context, userID, workspaceID, conversationID string, afterCursor uint64) (EventSubscription, error) {
	if a == nil || a.turns == nil {
		return EventSubscription{}, ErrCapabilityUnavailable
	}
	if a.wakeStore == nil || a.sandboxCoordinator == nil || shouldUsePGAuthorityEnv() {
		return a.turns.SubscribeEvents(ctx, userID, workspaceID, conversationID, afterCursor)
	}
	intakes, err := a.wakeStore.ListConversationIntakes(ctx, userID, workspaceID, conversationID)
	if err == nil && len(intakes) > 0 && hasNonHandedOffIntake(intakes) {
		return a.subscribeWakeBridge(ctx, userID, workspaceID, conversationID, afterCursor, intakes), nil
	}
	subscription, subErr := a.turns.SubscribeEvents(ctx, userID, workspaceID, conversationID, afterCursor)
	if !errors.Is(subErr, ErrAgentServerUnavailable) {
		return subscription, subErr
	}
	principal := identity.Principal{SubjectID: userID}
	if cold, _ := a.coldSandboxDirectoryAvailable(ctx, principal); cold {
		return a.subscribeWakeBridge(ctx, userID, workspaceID, conversationID, afterCursor, nil), nil
	}
	return EventSubscription{}, subErr
}

func (a *Application) subscribeWakeBridge(ctx context.Context, userID, workspaceID, conversationID string, afterCursor uint64, initial []wakeIntakeRecord) EventSubscription {
	var backlog []Event
	sentAccepted := make(map[string]struct{}, len(initial))
	if afterCursor == 0 {
		for _, item := range initial {
			_, _, evs := intakeProjection(item)
			for _, ev := range evs {
				backlog = append(backlog, ev)
				if ev.Type == EventTurnAccepted && ev.TurnID != "" {
					sentAccepted[ev.TurnID] = struct{}{}
				}
			}
		}
	}
	ch := make(chan Event, 8)
	go safego.Run("chat.pump_wake_bridge_events", func() {
		a.pumpWakeBridgeEvents(ctx, ch, userID, workspaceID, conversationID, afterCursor, backlog, sentAccepted)
	})
	return EventSubscription{ID: conversationID, Backlog: backlog, Events: ch}
}

func (a *Application) pumpWakeBridgeEvents(ctx context.Context, ch chan<- Event, userID, workspaceID, conversationID string, afterCursor uint64, backlog []Event, sentAccepted map[string]struct{}) {
	defer close(ch)
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()

	liveCursor := uint64(0)
	if afterCursor > uint64(len(backlog)) {
		liveCursor = afterCursor
	}
	deadline := time.Now().Add(wakeWorkerMaxWait + 15*time.Second)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		done := a.stepWakeBridge(ctx, ch, userID, workspaceID, conversationID, liveCursor, sentAccepted)
		if done || !waitWakeTick(ctx, ticker) {
			return
		}
	}
}

func (a *Application) stepWakeBridge(ctx context.Context, ch chan<- Event, userID, workspaceID, conversationID string, liveCursor uint64, sentAccepted map[string]struct{}) bool {
	intakes, err := a.wakeStore.ListConversationIntakes(ctx, userID, workspaceID, conversationID)
	if err == nil && len(intakes) > 0 {
		if event, terminal := terminalWakeEvent(intakes); terminal {
			sendWakeEvent(ctx, ch, event)
			return true
		}
		if hasNonHandedOffIntake(intakes) {
			return false
		}
	}
	sub, subErr := a.turns.SubscribeEvents(ctx, userID, workspaceID, conversationID, liveCursor)
	if subErr != nil {
		return false
	}
	forwardLiveSubscription(ctx, ch, sub, sentAccepted)
	return true
}

func sendWakeEvent(ctx context.Context, ch chan<- Event, event Event) bool {
	select {
	case ch <- event:
		return true
	case <-ctx.Done():
		return false
	}
}

func terminalWakeEvent(intakes []wakeIntakeRecord) (Event, bool) {
	latest := intakes[len(intakes)-1]
	if latest.Status != wakeIntakeFailed && latest.Status != wakeIntakeCanceled {
		return Event{}, false
	}
	_, _, evs := intakeProjection(latest)
	if len(evs) == 0 {
		return Event{}, false
	}
	return evs[len(evs)-1], true
}

func waitWakeTick(ctx context.Context, ticker *time.Ticker) bool {
	select {
	case <-ctx.Done():
		return false
	case <-ticker.C:
		return true
	}
}

func forwardLiveSubscription(ctx context.Context, dst chan<- Event, sub EventSubscription, sentAccepted map[string]struct{}) {
	for _, ev := range sub.Backlog {
		if _, seen := sentAccepted[ev.TurnID]; seen && ev.Type == EventTurnAccepted {
			continue
		}
		if !sendWakeEvent(ctx, dst, ev) {
			return
		}
	}
	for {
		select {
		case ev, ok := <-sub.Events:
			if !ok || !sendWakeEvent(ctx, dst, ev) {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}
