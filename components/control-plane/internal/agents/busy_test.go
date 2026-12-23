package agentsservice

import (
	"errors"
	"maps"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

const revisionQuery = "cowork_dag_revisions"

func scanString(v string) fakeRow {
	return func(dest ...any) error {
		*dest[0].(*string) = v
		if len(dest) > 1 {
			*dest[1].(*int) = 0
		}
		return nil
	}
}

func TestBusyOutcomeAppliesPolicyToTriggeredRunsOnly(t *testing.T) {
	target := automation.Subscription{ID: "sub", DefinitionID: "def", Revision: 1}
	dbDown := errors.New("database down")
	busy := fakeQuerier{"automation_concurrency_settings": scanConcurrencyDefaults(), revisionQuery: scanString(""), lockQuery: scanBool(true), activeQuery: scanBool(true)}
	cases := []struct {
		name    string
		source  string
		rows    fakeQuerier
		want    routeOutcome
		wantErr bool
	}{
		{name: "manual run skips the busy check", source: "manual:member", rows: fakeQuerier{}, want: routeOutcome{}},
		{name: "api run applies skip policy", source: "api:token", rows: fakeQuerier{lockQuery: scanBool(true), activeQuery: scanBool(true), revisionQuery: scanString("skip")}, want: routeOutcome{"skipped", "skipped_busy"}},
		{name: "idle definition admits", rows: fakeQuerier{lockQuery: scanBool(true), activeQuery: scanBool(false)}, want: routeOutcome{}},
		{name: "skip policy ends the route", rows: fakeQuerier{revisionQuery: scanString("skip")}, want: routeOutcome{"skipped", "skipped_busy"}},
		{name: "queue policy waits", rows: fakeQuerier{revisionQuery: scanString("queue")}, want: awaitingPreviousRun},
		{name: "default policy waits", rows: fakeQuerier{revisionQuery: scanString("")}, want: awaitingPreviousRun},
		{name: "missing revision waits", rows: fakeQuerier{revisionQuery: scanErr(pgx.ErrNoRows)}, want: awaitingPreviousRun},
		{name: "revision read fails", rows: fakeQuerier{revisionQuery: scanErr(dbDown)}, wantErr: true},
		{name: "active read fails", rows: fakeQuerier{activeQuery: scanErr(dbDown)}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows := maps.Clone(tc.rows)
			rows["automation_concurrency_settings"] = scanConcurrencyDefaults()
			if rows[revisionQuery] == nil {
				rows[revisionQuery] = scanString("")
			}
			if tc.source == "" {
				rows = maps.Clone(busy)
				maps.Copy(rows, tc.rows)
			}
			route := eventRoute{workspace: "w", source: "github"}
			if tc.source != "" {
				route.source = tc.source
			}
			out, err := busyOutcome(t.Context(), rows, route, target)
			if (err != nil) != tc.wantErr || out != tc.want {
				t.Fatalf("outcome = %#v %v, want %#v (error %v)", out, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestRouteErrorMapsTerminalRoutes(t *testing.T) {
	if !errors.Is(routeError("rejected", "admission_rejected"), ErrInvalid) || !errors.Is(routeError("rejected", ""), ErrInvalid) {
		t.Fatal("rejected route without a specific reason must be ErrInvalid")
	}
	if !errors.Is(routeError("rejected", "not_found"), ErrRevisionUnpublished) {
		t.Fatal("unpublished revision must stay a not-found error")
	}
	if !errors.Is(routeError("rejected", "workspace_credential_required"), ErrModelCredential) {
		t.Fatal("missing workspace key must stay a credential error")
	}
	if err := routeError("skipped", ""); !errors.Is(err, ErrConflict) || !strings.HasSuffix(err.Error(), "flow_busy") {
		t.Fatalf("skipped route error = %v", err)
	}
	for _, status := range []string{"pending", "admitted"} {
		if err := routeError(status, ""); err != nil {
			t.Fatalf("%s route error = %v", status, err)
		}
	}
}

// publishWithPolicy 发布一个带运行策略的定义。
func publishWithPolicy(t *testing.T, q *EventQueue, id string, policy *automation.Policy) {
	t.Helper()
	def := definition()
	def.ID, def.Revision, def.Policy = id, 1, policy
	if _, err := q.Store.SaveDefinition(t.Context(), def, 0); err != nil {
		t.Fatal(err)
	}
	rev, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Store.Publish(t.Context(), rev); err != nil {
		t.Fatal(err)
	}
}

// manualRun 手动运行一次定义，并返回立即得到的 Run。
func manualRun(t *testing.T, q *EventQueue, id, key string) automation.Run {
	t.Helper()
	run, err := q.Invoke(t.Context(), principal(iam.WorkspaceMember), "w", id, 1, map[string]any{"value": key}, key)
	if err != nil || run.ID == "" {
		t.Fatalf("manual run = %#v, %v", run, err)
	}
	return run
}

// webhookRoute 投递一个外部事件，消费一次，并返回它的路由。
func webhookRoute(t *testing.T, q *EventQueue, id string) automation.EventRoute {
	t.Helper()
	if _, err := q.Accept(t.Context(), automation.Event{ID: id, WorkspaceID: "w", Source: "external", Type: "request", Data: map[string]any{"value": id}}); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	if _, err := q.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	receipt, err := q.Receipt(t.Context(), "w", "external", id)
	if err != nil || len(receipt.Routes) != 1 {
		t.Fatalf("receipt = %#v, %v", receipt, err)
	}
	return receipt.Routes[0]
}

func runCount(t *testing.T, q *EventQueue) int {
	t.Helper()
	runs, err := recentRuns(t.Context(), q.Store, "w")
	if err != nil {
		t.Fatal(err)
	}
	return len(runs)
}

func TestSkipPolicySkipsWebhookWhileARunIsActive(t *testing.T) {
	q := eventQueueFixture(t)
	publishWithPolicy(t, q, "busy", &automation.Policy{MaxConcurrentRuns: 1, WhenBusy: "skip"})
	subscribe(t, q, "a", "external", "request", "busy")
	manualRun(t, q, "busy", "manual1")
	route := webhookRoute(t, q, "e1")
	if route.Status != "skipped" || route.Failure != "skipped_busy" || route.RunID != "" {
		t.Fatalf("route = %#v", route)
	}
	if _, err := q.Store.Pool.Exec(t.Context(), `UPDATE cowork_event_routes SET next_at=now()`); err != nil {
		t.Fatal(err)
	}
	if _, err := q.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	receipt, _ := q.Receipt(t.Context(), "w", "external", "e1")
	if receipt.Routes[0].Status != "skipped" || runCount(t, q) != 1 {
		t.Fatalf("skipped route was delivered again: %#v", receipt.Routes)
	}
}

func TestWaitingRunDoesNotBlockTriggers(t *testing.T) {
	for _, whenBusy := range []string{"skip", "queue"} {
		t.Run(whenBusy, func(t *testing.T) {
			q := eventQueueFixture(t)
			publishWithPolicy(t, q, "busy", &automation.Policy{MaxConcurrentRuns: 1, WhenBusy: whenBusy})
			subscribe(t, q, "a", "external", "request", "busy")
			run := manualRun(t, q, "busy", "manual1")
			run.Status = automation.StatusWaiting
			if err := q.Store.UpdateRun(t.Context(), run, "queued", 1); err != nil {
				t.Fatal(err)
			}
			route := webhookRoute(t, q, "e1")
			if route.Status != "admitted" || route.RunID == "" {
				t.Fatalf("route = %#v", route)
			}
		})
	}
}

func TestManualRunStartsWhileARunIsActive(t *testing.T) {
	q := eventQueueFixture(t)
	publishWithPolicy(t, q, "busy", &automation.Policy{MaxConcurrentRuns: 1, WhenBusy: "skip"})
	first := manualRun(t, q, "busy", "manual1")
	second := manualRun(t, q, "busy", "manual2")
	if first.ID == second.ID || runCount(t, q) != 2 {
		t.Fatalf("runs = %s, %s; count %d", first.ID, second.ID, runCount(t, q))
	}
}

func scanConcurrencyDefaults() fakeRow {
	return func(dest ...any) error {
		*dest[0].(*int) = 0
		*dest[1].(*int) = 4
		*dest[2].(*int) = 4
		*dest[3].(*uint64) = 0
		return nil
	}
}
