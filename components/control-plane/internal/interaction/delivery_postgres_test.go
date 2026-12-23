package interaction

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func deliveryStore(t *testing.T) (context.Context, *PostgresStore) {
	ctx, s := operationStore(t)
	for range 2 {
		if err := s.MigrateDeliveries(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, s
}
func webTarget(t *testing.T, user string) DeliveryTarget {
	v, err := CanonicalDeliveryTarget(DeliveryTarget{Channel: "web", DestinationKind: "user_inbox", UserID: user})
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func notificationEvent() NotificationEvent {
	return NotificationEvent{WorkspaceID: "ws", RecipientUserID: "owner", SourceKey: "approval-1", ItemID: "item-1", Revision: 1, Title: "审核交付"}
}
func TestDeliveryTargetsFreezeAndRevisionCAS(t *testing.T) {
	ctx, s := deliveryStore(t)
	event := notificationEvent()
	a := webTarget(t, "a")
	b := webTarget(t, "b")
	if err := s.PlanDeliveries(ctx, event, []DeliveryTarget{a, b}); err != nil {
		t.Fatal(err)
	}
	first, err := s.ClaimDelivery(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	event.Revision = 2
	event.Detail = "new"
	if err = s.PlanDeliveries(ctx, event, []DeliveryTarget{a, b, webTarget(t, "new")}); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishDelivery(ctx, first, "delivered", json.RawMessage(`{"id":"receipt"}`), "", 0); err != nil {
		t.Fatal(err)
	}
	var state string
	var desired, sent, count int
	if err = s.pool.QueryRow(ctx, `SELECT state,desired_revision,sent_revision FROM interaction_notification_deliveries WHERE id=$1`, first.ID).Scan(&state, &desired, &sent); err != nil {
		t.Fatal(err)
	}
	if state != "pending" || desired != 2 || sent != 1 {
		t.Fatalf("old worker acknowledged new revision %s %d %d", state, desired, sent)
	}
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM interaction_notification_deliveries`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("history expanded %d %v", count, err)
	}
	if err = s.FinishDelivery(ctx, first, "delivered", json.RawMessage(`{"id":"receipt"}`), "", 0); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("old lease accepted", err)
	}
}

type testDeliveryPolicy struct {
	targets []DeliveryTarget
	denied  string
}

func (p testDeliveryPolicy) Targets(context.Context, NotificationEvent) ([]DeliveryTarget, error) {
	return p.targets, nil
}
func (p testDeliveryPolicy) AuthorizeDelivery(_ context.Context, d NotificationDelivery) error {
	if d.Target.UserID == p.denied {
		return ErrForbidden
	}
	return nil
}

type testNotificationSender struct {
	safe  bool
	calls int
	err   error
}

func (s *testNotificationSender) ReplaySafe() bool { return s.safe }
func (s *testNotificationSender) SendNotification(context.Context, NotificationDelivery) (json.RawMessage, error) {
	s.calls++
	return json.RawMessage(`{"id":"receipt"}`), s.err
}
func TestDeliveryIndependentSuppressionAndUnknownRecovery(t *testing.T) {
	ctx, s := deliveryStore(t)
	a, b := webTarget(t, "a"), webTarget(t, "b")
	sender := &testNotificationSender{safe: true}
	service, _ := NewDeliveryService(s, testDeliveryPolicy{targets: []DeliveryTarget{a, b}, denied: "a"}, map[string]DeliverySender{"web": sender})
	if err := service.Plan(ctx, notificationEvent()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := service.ProcessOne(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if sender.calls != 1 {
		t.Fatal("denied target was sent", sender.calls)
	}
	event := notificationEvent()
	event.SourceKey = "unknown"
	if err := service.Plan(ctx, event); err != nil {
		t.Fatal(err)
	}
	d, err := s.ClaimDelivery(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `UPDATE interaction_notification_deliveries SET lease_until=now()-interval '1 second' WHERE id=$1`, d.ID); err != nil {
		t.Fatal(err)
	}
	sender.safe = false
	service.policy = testDeliveryPolicy{}
	before := sender.calls
	// Force recovered row ahead of the remaining independent target.
	if _, err = s.pool.Exec(ctx, `UPDATE interaction_notification_deliveries SET available_at=now()-interval '1 day' WHERE id=$1`, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	if sender.calls != before {
		t.Fatal("unknown external send replayed")
	}
	var state string
	if err = s.pool.QueryRow(ctx, `SELECT state FROM interaction_notification_deliveries WHERE id=$1`, d.ID).Scan(&state); err != nil || state != "unknown" {
		t.Fatal(state, err)
	}
}

func TestDeliveryRecoveryKeepsActuallyAttemptedRevision(t *testing.T) {
	ctx, s := deliveryStore(t)
	event := notificationEvent()
	target := webTarget(t, "owner")
	if err := s.PlanDeliveries(ctx, event, []DeliveryTarget{target}); err != nil {
		t.Fatal(err)
	}
	first, err := s.ClaimDelivery(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	event.Revision = 2
	event.Title = "已处理"
	if err = s.PlanDeliveries(ctx, event, []DeliveryTarget{target}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `UPDATE interaction_notification_deliveries SET lease_until=now()-interval '1 second' WHERE id=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.ClaimDelivery(ctx, time.Minute)
	if err != nil || !recovered.Recovered || recovered.Event.Revision != 1 {
		t.Fatalf("recovery used unsent revision %+v %v", recovered, err)
	}
	if err = s.FinishDelivery(ctx, recovered, "delivered", json.RawMessage(`{"messageId":"old"}`), "", time.Minute); err != nil {
		t.Fatal(err)
	}
	latest, err := s.ClaimDelivery(ctx, time.Minute)
	if err != nil || latest.Event.Revision != 2 || latest.Recovered {
		t.Fatalf("latest was acknowledged unsent %+v %v", latest, err)
	}
}
func TestDeliveryCanonicalTargetRejectsInjectedIdentity(t *testing.T) {
	a := webTarget(t, "owner")
	a.UserID = "other"
	if _, err := CanonicalDeliveryTarget(a); !errors.Is(err, ErrInvalid) {
		t.Fatal("arbitrary target key accepted", err)
	}
	if _, err := CanonicalDeliveryTarget(DeliveryTarget{Channel: "user_inbox", DestinationKind: "user_inbox", UserID: "owner"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("target kind used as channel", err)
	}
}

func TestDeliveryEmptyPlanDoesNotBroadcastAfterPreferenceChange(t *testing.T) {
	ctx, s := deliveryStore(t)
	event := notificationEvent()
	if err := s.PlanDeliveries(ctx, event, nil); err != nil {
		t.Fatal(err)
	}
	event.Revision = 2
	if err := s.PlanDeliveries(ctx, event, []DeliveryTarget{webTarget(t, "owner")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimDelivery(ctx, time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatal("new preference backfilled historical plan", err)
	}
}
