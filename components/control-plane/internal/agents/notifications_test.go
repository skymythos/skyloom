package agentsservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	notifications "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func installNotificationConnection(t *testing.T, q *EventQueue, fields map[string]string) automation.NotificationSnapshot {
	t.Helper()
	store := notifications.PostgresStore{Pool: q.Store.Pool}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	cipher, err := llmgateway.NewAESKeyProvider("test", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	q.Connections = &notifications.Service{Store: store, Cipher: cipher}
	q.Service.Notifications = q.Connections
	admin := principal(iam.WorkspaceAdmin)
	secret := strings.Repeat("s", 32)
	c, err := q.Connections.Save(t.Context(), admin, notifications.SaveRequest{Connection: notifications.Connection{Name: "notify", Scope: "workspace", WorkspaceID: "w", URL: "https://hooks.example/first", Enabled: true, AllowedFields: []string{"runId", "status", "conclusion", "outputs"}}, Secret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	return automation.NotificationSnapshot{Notification: automation.Notification{ConnectionID: c.ID, Events: []string{"succeeded", "failed", "canceled"}, Export: fields}, ConnectionRevision: c.Revision}
}

func notificationFixtureEvent(id string, binding automation.NotificationSnapshot) automation.Event {
	return automation.Event{ID: id, WorkspaceID: "w", Source: "cowork", Type: "cowork.run.succeeded", Data: map[string]any{"runId": "run", "createdBy": "member", "status": "succeeded", "sensitive": "not exported", "notifications": []automation.NotificationSnapshot{binding}, "conclusion": "done"}}
}

func TestNotificationRotationFreezesTargetAndSecretAndRevocationStopsRetry(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, map[string]string{"result": "conclusion"})
	event := notificationFixtureEvent("rotation", binding)
	if _, err := q.Accept(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	c, err := q.Connections.Resolve(t.Context(), principal(iam.WorkspaceMember), "w", binding.ConnectionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	secret := strings.Repeat("new-", 10)
	c.URL = "https://hooks.example/second"
	c, err = q.Connections.Save(t.Context(), principal(iam.WorkspaceAdmin), notifications.SaveRequest{Connection: c, ExpectedRevision: 1, Secret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://hooks.example/first" {
			t.Fatal(r.URL)
		}
		raw := make([]byte, r.ContentLength)
		if _, err := r.Body.Read(raw); err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, []byte(strings.Repeat("s", 32)))
		mac.Write([]byte(r.Header.Get("X-Cowork-Timestamp") + "."))
		mac.Write(raw)
		if r.Header.Get("X-Cowork-Signature") != hex.EncodeToString(mac.Sum(nil)) {
			t.Fatal("signature did not use frozen credential")
		}
		var out automation.Event
		if json.Unmarshal(raw, &out) != nil || len(out.Data) != 1 || out.Data["result"] != "done" {
			t.Fatal(string(raw))
		}
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})}
	if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	c.Enabled = false
	if _, err = q.Connections.Save(t.Context(), principal(iam.WorkspaceAdmin), notifications.SaveRequest{Connection: c, ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Store.Pool.Exec(t.Context(), `UPDATE cowork_event_deliveries SET next_at=now()`); err != nil {
		t.Fatal(err)
	}
	if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || len(rows) != 1 || rows[0]["status"] != "dead" || calls != 1 {
		t.Fatal(rows, calls, err)
	}
}

func TestNotificationRetryBudgetAndLostReceiptKeepIdentity(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, nil)
	if _, err := q.Accept(t.Context(), notificationFixtureEvent("lost-ack", binding)); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	calls := 0
	identity := ""
	q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		id := r.Header.Get("X-Cowork-Event-ID")
		if identity != "" && identity != id {
			t.Fatal("retry changed identity")
		}
		identity = id
		return nil, errors.New("receiver accepted but receipt lost")
	})}
	for range 9 {
		if _, err := q.Store.Pool.Exec(t.Context(), `UPDATE cowork_event_deliveries SET next_at=now()`); err != nil {
			t.Fatal(err)
		}
		if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || rows[0]["status"] != "dead" || calls != 9 {
		t.Fatal(rows, calls, err)
	}
	if err = q.RetryDeliveryAuthorized(t.Context(), principal(iam.WorkspaceViewer), "w", identity); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if err = q.RetryDeliveryAuthorized(t.Context(), principal(iam.WorkspaceMember), "other", identity); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if err = q.RetryDeliveryAuthorized(t.Context(), principal(iam.WorkspaceMember), "w", identity); err != nil {
		t.Fatal(err)
	}
	if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err = q.Deliveries(t.Context(), "w")
	if err != nil || rows[0]["status"] != "pending" || calls != 10 {
		t.Fatal(rows, calls, err)
	}
}

func TestOversizedNotificationBecomesDeadAndDoesNotBlockOtherEvents(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, map[string]string{"first": "conclusion", "second": "conclusion", "third": "conclusion"})
	event := notificationFixtureEvent("oversized", binding)
	event.Data["conclusion"] = strings.Repeat("x", 100<<10)
	if _, err := q.Accept(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || len(rows) != 1 || rows[0]["status"] != "dead" || rows[0]["lastError"] != "payload_too_large" {
		t.Fatal(rows, err)
	}
	if err = q.RetryDelivery(t.Context(), "w", rows[0]["id"].(string)); !errors.Is(err, ErrConflict) {
		t.Fatal("retry would transmit the placeholder instead of the oversized message", err)
	}
	if _, err = q.Accept(t.Context(), notificationFixtureEvent("next", binding)); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	rows, err = q.Deliveries(t.Context(), "w")
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
}

func TestTerminalEventAndNotificationProjectionRollbackAtomically(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, nil)
	run := automation.Run{ID: "automation-11111111111111111111111111111111", WorkspaceID: "w", DefinitionID: "first", Revision: 1, Digest: "frozen", Status: "running", CreatedBy: "member", RunAs: "member", ExecutionGeneration: 1, Notifications: []automation.NotificationSnapshot{binding}}
	if _, err := q.Store.CreateRun(t.Context(), run, "atomic", "request"); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Store.Pool.Exec(t.Context(), `ALTER TABLE cowork_events ADD CONSTRAINT reject_success CHECK(body->>'type'<>'cowork.run.succeeded')`); err != nil {
		t.Fatal(err)
	}
	terminal := run
	terminal.Status = "succeeded"
	if err := q.Store.UpdateRun(t.Context(), terminal, "running", 1); err == nil {
		t.Fatal("event failure committed Run terminal state")
	}
	persisted, err := q.Store.GetRun(t.Context(), "w", run.ID)
	if err != nil || persisted.Status != "running" {
		t.Fatal(persisted, err)
	}
	if _, err = q.Store.Pool.Exec(t.Context(), `ALTER TABLE cowork_events DROP CONSTRAINT reject_success`); err != nil {
		t.Fatal(err)
	}
	if err = q.Store.UpdateRun(t.Context(), terminal, "running", 1); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Store.Pool.Exec(t.Context(), `ALTER TABLE cowork_event_deliveries ADD CONSTRAINT reject_delivery CHECK(false)`); err != nil {
		t.Fatal(err)
	}
	// 创建事件先出队；随后终态事件的投递投影失败，事件必须仍可重试。
	failed := false
	for range 5 {
		ok, err := q.RouteOne(t.Context())
		if err != nil {
			failed = true
			break
		}
		if !ok {
			break
		}
	}
	if !failed {
		t.Fatal("outbox write failure was ignored")
	}
	if _, err = q.Store.Pool.Exec(t.Context(), `ALTER TABLE cowork_event_deliveries DROP CONSTRAINT reject_delivery`); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	var terminals int
	if err = q.Store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM cowork_events WHERE body->>'type'='cowork.run.succeeded'`).Scan(&terminals); err != nil || terminals != 1 {
		t.Fatal(terminals, err)
	}
}

func TestNotificationProjectionAndDeliveryWorkWithOneDatabaseConnection(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, nil)
	config := q.Store.Pool.Config()
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	q.Store = PostgresStore{Pool: pool}
	q.Connections.Store = notifications.PostgresStore{Pool: pool}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err = q.Accept(ctx, notificationFixtureEvent("single-connection", binding)); err != nil {
		t.Fatal(err)
	}
	if ok, err := q.RouteOne(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})}
	if ok, err := q.DeliverOne(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err := q.Deliveries(ctx, "w")
	if err != nil || len(rows) != 1 || rows[0]["status"] != "delivered" {
		t.Fatal(rows, err)
	}
}
