package agentsservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func eventQueueFixture(t *testing.T) *EventQueue {
	t.Helper()
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("events_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = pool.Exec(t.Context(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	config, _ := pgxpool.ParseConfig(dsn)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	scoped, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		scoped.Close()
		pool.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
		pool.Close()
	})
	store := PostgresStore{Pool: scoped}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{}, Credentials: newFakeCredentials(), Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}}
	q := &EventQueue{Store: store, Service: svc, Principal: func(context.Context, string) (iam.Principal, error) { return principal(iam.WorkspaceMember), nil }}
	svc.Events = q
	for _, id := range []string{"first", "second"} {
		def := definition()
		def.ID = id
		def.Revision = 1
		if _, err = store.SaveDefinition(t.Context(), def, 0); err != nil {
			t.Fatal(err)
		}
		rev, err := automation.Freeze(def, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.Publish(t.Context(), rev); err != nil {
			t.Fatal(err)
		}
	}
	return q
}
func subscribe(t *testing.T, q *EventQueue, id, source, kind, target string) automation.Subscription {
	t.Helper()
	s, err := q.SaveSubscription(t.Context(), principal(iam.WorkspaceMember), automation.Subscription{ID: id, WorkspaceID: "w", Enabled: true, Source: source, Type: kind, DefinitionID: target, Revision: 1, Mapping: map[string]string{"value": "value"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// routeAll drains the routing queue. A Run emits cowork.run.created into the
// same queue, so one RouteOne is not guaranteed to reach the event under test.
func routeAll(t *testing.T, q *EventQueue) {
	t.Helper()
	for range 32 {
		claimed, err := q.RouteOne(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !claimed {
			return
		}
	}
	t.Fatal("the routing queue did not drain")
}

func TestRunTriggerClassifiesOnlyConsoleRunRequestsAsManual(t *testing.T) {
	for name, event := range map[string]automation.Event{
		"console request":    {ID: "manual-1", Source: "manual:member-1", Type: "cowork.run.requested"},
		"api request":        {ID: "api-1", Source: "api:token-1", Type: "cowork.run.requested"},
		"manual-like source": {ID: "event-1", Source: "manual:member-1", Type: "routine.fired"},
		"routine":            {ID: "routine-1", Source: "routine:acr-1", Type: "routine.fired"},
		"external":           {ID: "event-2", Source: "webhook", Type: "report.requested"},
	} {
		t.Run(name, func(t *testing.T) {
			trigger := runTrigger(event)
			want := "event"
			if name == "console request" {
				want = "manual"
			} else if name == "api request" {
				want = "api"
			}
			if trigger.Kind != want || trigger.EventID != event.ID || trigger.Source != event.Source || trigger.Type != event.Type {
				t.Fatalf("trigger=%#v event=%#v", trigger, event)
			}
		})
	}
}

func TestRunJSONWithoutTriggerRemainsCompatible(t *testing.T) {
	var run automation.Run
	if err := json.Unmarshal([]byte(`{"id":"historic-run","workspaceId":"w","definitionId":"d"}`), &run); err != nil {
		t.Fatal(err)
	}
	if run.Trigger != nil {
		t.Fatalf("historic Run trigger=%#v", run.Trigger)
	}
	encoded, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"trigger"`) {
		t.Fatalf("historic Run was backfilled: %s", encoded)
	}
}

func TestEventQueueFanoutConcurrencyAndAtomicCompletion(t *testing.T) {
	q := eventQueueFixture(t)
	subscribe(t, q, "a", "external", "report.requested", "first")
	subscribe(t, q, "b", "external", "report.requested", "second")
	e := automation.Event{ID: "e1", WorkspaceID: "w", Source: "external", Type: "report.requested", Data: map[string]any{"value": "hello"}}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := q.Accept(t.Context(), e); err != nil {
				t.Error(err)
			}
			if _, err := q.RouteOne(t.Context()); err != nil {
				t.Error(err)
			}
			if _, err := q.ConsumeOne(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for range 4 {
		q.RouteOne(t.Context())
		q.ConsumeOne(t.Context())
	}
	r, err := q.Receipt(t.Context(), "w", "external", "e1")
	if err != nil || len(r.Routes) != 2 {
		t.Fatal(r, err)
	}
	runs, err := recentRuns(t.Context(), q.Store, "w")
	if err != nil || len(runs) != 2 {
		t.Fatal(runs, err)
	}
	for _, run := range runs {
		if run.EventID != "e1" || run.CorrelationID == "" {
			t.Fatal(run)
		}
		if run.Trigger == nil || run.Trigger.Kind != "event" || run.Trigger.EventID != "e1" || run.Trigger.Source != "external" || run.Trigger.Type != "report.requested" {
			t.Fatalf("event trigger=%#v", run.Trigger)
		}
		run.Status = "succeeded"
		run.UpdatedAt = time.Now().UTC()
		if err = q.Store.UpdateRun(t.Context(), run, "queued", 1); err != nil {
			t.Fatal(err)
		}
		if err = q.Store.UpdateRun(t.Context(), run, "queued", 1); err != nil {
			t.Fatal(err)
		}
	}
	// The atomic-completion claim is about the terminal event: the repeated
	// UpdateRun above must not emit a second cowork.run.succeeded. The Run also
	// emits cowork.run.created at insert time, so the whole cowork source is not
	// the right thing to count.
	var count int
	if err = q.Store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM cowork_events WHERE source='cowork' AND body->>'type'='cowork.run.succeeded'`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	if err = q.Store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM cowork_events WHERE source='cowork' AND body->>'type'='cowork.run.created'`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	e.Data["value"] = "changed"
	if _, err = q.Accept(t.Context(), e); err != ErrConflict {
		t.Fatal("conflicting event accepted", err)
	}
	if _, err = q.Receipt(t.Context(), "other", "external", "e1"); err != ErrNotFound {
		t.Fatal(err)
	}
}
func TestManualAndExternalShareAdmissionQueue(t *testing.T) {
	q := eventQueueFixture(t)
	if _, err := q.Store.SaveConcurrency(t.Context(), ConcurrencySettings{WorkspaceID: "w", WorkspaceLimit: 1, AutomationLimit: 1}); err != nil {
		t.Fatal(err)
	}
	subscribe(t, q, "a", "external", "request", "first")
	receipt, err := q.RequestRun(t.Context(), principal(iam.WorkspaceMember), "w", "first", 1, map[string]any{"value": "manual"}, "manual1")
	if err != nil {
		t.Fatal(err)
	}
	runs, _ := recentRuns(t.Context(), q.Store, "w")
	if len(runs) != 0 {
		t.Fatal("ingress created Run before consumption")
	}
	q.RouteOne(t.Context())
	q.ConsumeOne(t.Context())
	receipt, _ = q.Receipt(t.Context(), "w", receipt.Event.Source, receipt.Event.ID)
	if len(receipt.Routes) != 1 || receipt.Routes[0].Status != "admitted" {
		t.Fatal(receipt)
	}
	q.Accept(t.Context(), automation.Event{ID: "e2", WorkspaceID: "w", Source: "external", Type: "request", Data: map[string]any{"value": "external"}})
	routeAll(t, q)
	q.ConsumeOne(t.Context())
	external, _ := q.Receipt(t.Context(), "w", "external", "e2")
	if external.Routes[0].Status != "pending" || external.Routes[0].RunID != "" {
		t.Fatal(external)
	}
	run, _ := q.Store.GetRun(t.Context(), "w", receipt.Routes[0].RunID)
	if run.Trigger == nil || run.Trigger.Kind != "manual" || run.Trigger.EventID != "manual1" || run.Trigger.Type != "cowork.run.requested" || !strings.HasPrefix(run.Trigger.Source, "manual:") {
		t.Fatalf("manual trigger=%#v", run.Trigger)
	}
	run.Status = "failed"
	q.Store.UpdateRun(t.Context(), run, "queued", 1)
	run, _ = q.Store.GetRun(t.Context(), "w", receipt.Routes[0].RunID)
	if run.Trigger == nil || run.Trigger.Kind != "manual" {
		t.Fatalf("trigger was lost after Run update: %#v", run.Trigger)
	}
	q.Store.Pool.Exec(t.Context(), `UPDATE cowork_event_routes SET next_at=now()`)
	q.ConsumeOne(t.Context())
	external, _ = q.Receipt(t.Context(), "w", "external", "e2")
	if external.Routes[0].Status != "admitted" {
		t.Fatal(external)
	}
	externalRun, err := q.Store.GetRun(t.Context(), "w", external.Routes[0].RunID)
	if err != nil {
		t.Fatal(err)
	}
	if externalRun.Trigger == nil || externalRun.Trigger.Kind != "event" || externalRun.Trigger.EventID != "e2" || externalRun.Trigger.Source != "external" || externalRun.Trigger.Type != "request" {
		t.Fatalf("external trigger=%#v", externalRun.Trigger)
	}
}
func TestSubscriptionRevocationAndCycleBound(t *testing.T) {
	q := eventQueueFixture(t)
	s := subscribe(t, q, "a", "external", "request", "first")
	q.Accept(t.Context(), automation.Event{ID: "e", WorkspaceID: "w", Source: "external", Type: "request", Data: map[string]any{"value": "x"}})
	q.RouteOne(t.Context())
	s.Enabled = false
	if _, err := q.SaveSubscription(t.Context(), principal(iam.WorkspaceMember), s, s.Generation); err != nil {
		t.Fatal(err)
	}
	q.ConsumeOne(t.Context())
	r, _ := q.Receipt(t.Context(), "w", "external", "e")
	if r.Routes[0].Status != "canceled" {
		t.Fatal(r)
	}
	q.Accept(t.Context(), automation.Event{ID: "cycle", WorkspaceID: "w", Source: "cowork", Type: "cowork.run.succeeded", Depth: maxEventDepth})
	q.RouteOne(t.Context())
	r, _ = q.Receipt(t.Context(), "w", "cowork", "cycle")
	if r.Status != "depth_limited" || len(r.Routes) != 0 {
		t.Fatal(r)
	}
	if _, err := q.RequestRun(t.Context(), principal(iam.WorkspaceViewer), "w", "first", 1, nil, "bad"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}
func TestSignedIngressAndDurableRetry(t *testing.T) {
	q := eventQueueFixture(t)
	secret := strings.Repeat("a", 32)
	h := EventIngress{Queue: q, Sources: map[string]IngressSource{"test": {WorkspaceID: "w", Source: "schedule:test", Type: "schedule.fired", Secret: secret}}}
	raw := `{"id":"2026-09-09T09:00:00Z","occurredAt":"2026-09-09T09:00:00Z","data":{"value":"a"}}`
	send := func(body string, valid bool) int {
		req := httptest.NewRequest("POST", "/hooks/cowork/test", strings.NewReader(body))
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		req.Header.Set("X-Cowork-Timestamp", ts)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(ts + "." + body))
		if valid {
			req.Header.Set("X-Cowork-Signature", hex.EncodeToString(mac.Sum(nil)))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	if send(raw, false) != 401 || send(raw, true) != 202 || send(raw, true) != 202 {
		t.Fatal("signature or retry failed")
	}
	if send(strings.Replace(raw, `"value":"a"`, `"value":"b"`, 1), true) != 409 {
		t.Fatal("conflict accepted")
	}
	if send(`{"id":"spoof","workspaceId":"other","data":{}}`, true) != 400 {
		t.Fatal("tenant spoof accepted")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDeliveryRetryDoesNotRerunDAG(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, nil)
	calls := 0
	q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var e automation.Event
		if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
			t.Fatal(err)
		}
		if len(e.Data) != 0 {
			t.Fatal("unconfigured outputs exported")
		}
		code := 503
		if calls > 1 {
			code = 204
		}
		return &http.Response{StatusCode: code, Body: http.NoBody}, nil
	})}
	if _, err := q.Accept(t.Context(), notificationFixtureEvent("done", binding)); err != nil {
		t.Fatal(err)
	}
	q.RouteOne(t.Context())
	if _, err := q.DeliverOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	q.Store.Pool.Exec(t.Context(), `UPDATE cowork_event_deliveries SET next_at=now()`)
	if _, err := q.DeliverOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || len(rows) != 1 || rows[0]["status"] != "delivered" || calls != 2 {
		t.Fatal(rows, err)
	}
	runs, _ := recentRuns(t.Context(), q.Store, "w")
	if len(runs) != 0 {
		t.Fatal("delivery created Run")
	}
}
func TestEventMappingAndDestinationPolicy(t *testing.T) {
	_, err := eventInputs(automation.Event{Data: map[string]any{"a": map[string]any{"b": 1}}}, automation.Subscription{Mapping: map[string]string{"x": "a.missing"}})
	if err != ErrInvalid {
		t.Fatal(err)
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "fd00::1", "100.64.0.1", "100.100.100.200", "198.18.0.1", "2001:db8::1", "64:ff9b::a00:1"} {
		if publicAddress(net.ParseIP(ip)) {
			t.Fatal(ip)
		}
	}
	if !publicAddress(net.ParseIP("8.8.8.8")) || !sinkAddressAllowed(net.ParseIP("10.0.0.2"), EventSink{AllowedIPs: []string{"10.0.0.2"}}) {
		t.Fatal("public destinations or explicit private deployment policy were broken")
	}
}
func TestRevokedExecutionIdentityCannotConsumeAndDisabledCanSave(t *testing.T) {
	q := eventQueueFixture(t)
	s := subscribe(t, q, "a", "external", "request", "first")
	q.Accept(t.Context(), automation.Event{ID: "e", WorkspaceID: "w", Source: "external", Type: "request", Data: map[string]any{"value": "x"}})
	q.RouteOne(t.Context())
	q.Principal = func(context.Context, string) (iam.Principal, error) {
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}
	q.ConsumeOne(t.Context())
	r, _ := q.Receipt(t.Context(), "w", "external", "e")
	if r.Routes[0].Status != "rejected" {
		t.Fatal(r)
	}
	q.Service.Resolve = func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, ErrForbidden
	}
	s.Enabled = false
	if _, err := q.SaveSubscription(t.Context(), principal(iam.WorkspaceMember), s, s.Generation); err != nil {
		t.Fatal("cannot disable after model access revoked", err)
	}
}
func TestInvalidSinkMappingDoesNotBlockOtherEvents(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, map[string]string{"missing": "outputs.missing"})
	if _, err := q.Accept(t.Context(), notificationFixtureEvent("e", binding)); err != nil {
		t.Fatal(err)
	}
	if ok, err := q.RouteOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || rows[0]["status"] != "dead" {
		t.Fatal(rows, err)
	}
}

func TestPrivateSinkRequiresExactDeploymentAllowlist(t *testing.T) {
	sink := EventSink{AllowedIPs: []string{"10.96.0.8"}}
	if !sinkAddressAllowed(net.ParseIP("10.96.0.8"), sink) || sinkAddressAllowed(net.ParseIP("10.96.0.9"), sink) || sinkAddressAllowed(net.ParseIP("169.254.169.254"), sink) || sinkAddressAllowed(net.ParseIP("127.0.0.1"), sink) {
		t.Fatal("destination allowlist boundary failed")
	}
}

// 迁移删除已退役助手派生的触发器：routine: 来源的触发器和服务用户创建的触发器。
// 成员创建的触发器保留，迁移重复执行时结果不变。
func TestPostgresMigrateRetiresAssistantSubscriptions(t *testing.T) {
	store := coworkTestStore(t)
	if _, err := store.Pool.Exec(t.Context(), `CREATE TABLE users(id uuid PRIMARY KEY, kind text NOT NULL DEFAULT 'human');
 INSERT INTO users VALUES('00000000-0000-4000-8000-000000000001','service'),('00000000-0000-4000-8000-000000000002','human')`); err != nil {
		t.Fatal(err)
	}
	for id, body := range map[string]string{
		"routine": `{"id":"routine","source":"routine:acr-1","createdBy":"00000000-0000-4000-8000-000000000002"}`,
		"service": `{"id":"service","source":"github","createdBy":"00000000-0000-4000-8000-000000000001","agentCoworkId":"acw-1"}`,
		"member":  `{"id":"member","source":"github","createdBy":"00000000-0000-4000-8000-000000000002","agentCoworkId":"acw-1"}`,
	} {
		if _, err := store.Pool.Exec(t.Context(), `INSERT INTO cowork_event_subscriptions VALUES('w',$1,1,$2::jsonb)`, id, body); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := store.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	rows, err := store.Pool.Query(t.Context(), `SELECT id FROM cowork_event_subscriptions ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "member" {
		t.Fatalf("subscriptions = %v", ids)
	}
}

func TestInvokeKeepsAdmissionReasonsOnReplay(t *testing.T) {
	q := eventQueueFixture(t)
	member := principal(iam.WorkspaceMember)
	draft := definition()
	draft.ID = "draft"
	if _, err := q.Store.SaveDefinition(t.Context(), draft, 0); err != nil {
		t.Fatal(err)
	}
	_, err := q.Invoke(t.Context(), member, "w", "draft", 1, map[string]any{"value": "a"}, "unpublished")
	if !errors.Is(err, ErrRevisionUnpublished) || errors.Is(err, ErrInvalid) {
		t.Fatalf("unpublished = %v", err)
	}
	_, err = q.Invoke(t.Context(), member, "w", "draft", 1, map[string]any{"value": "a"}, "unpublished")
	if !errors.Is(err, ErrIdempotencyRejected) || !strings.Contains(err.Error(), "尚未发布") || errors.Is(err, ErrInvalid) {
		t.Fatalf("unpublished replay = %v", err)
	}
	credentials := q.Service.Credentials.(*fakeCredentials)
	credentials.bindErr = ErrModelCredential
	_, err = q.Invoke(t.Context(), member, "w", "first", 1, map[string]any{"value": "a"}, "same-key")
	if !errors.Is(err, ErrModelCredential) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing key = %v", err)
	}
	credentials.bindErr = nil
	_, err = q.Invoke(t.Context(), member, "w", "first", 1, map[string]any{"value": "a"}, "same-key")
	if !errors.Is(err, ErrIdempotencyRejected) || !strings.Contains(err.Error(), "平台 Key") || errors.Is(err, ErrInvalid) {
		t.Fatalf("credential replay = %v", err)
	}
	run, err := q.Invoke(t.Context(), member, "w", "first", 1, map[string]any{"value": "a"}, "fresh-key")
	if err != nil || run.ID == "" {
		t.Fatalf("fresh key = %#v %v", run, err)
	}
}
