package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

type fakeRow func(dest ...any) error

func (r fakeRow) Scan(dest ...any) error { return r(dest...) }

// fakeQuerier 按 SQL 片段返回行。没有匹配的查询返回错误。
type fakeQuerier map[string]fakeRow

func (f fakeQuerier) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	for fragment, row := range f {
		if strings.Contains(sql, fragment) {
			return row
		}
	}
	return fakeRow(func(...any) error { return errors.New("unexpected query: " + sql) })
}

func scanJSON(v any) fakeRow {
	return func(dest ...any) error {
		raw, err := json.Marshal(v)
		*dest[0].(*[]byte) = raw
		return err
	}
}
func scanBool(v bool) fakeRow {
	return func(dest ...any) error {
		*dest[0].(*bool) = v
		return nil
	}
}
func scanErr(err error) fakeRow { return func(...any) error { return err } }

// scanState 返回定义行的 paused 和已删除两列。
func scanState(paused, deleted bool) fakeRow {
	return func(dest ...any) error {
		*dest[0].(*bool), *dest[1].(*bool) = paused, deleted
		return nil
	}
}

const (
	definitionQuery   = "cowork_dag_definitions"
	subscriptionQuery = "cowork_event_subscriptions"
	lockQuery         = "pg_try_advisory_xact_lock"
	activeQuery       = "cowork_dag_runs"
	tokenQuery        = "platform_openapi_keys"
)

func TestAdmitRechecksRouteInOrder(t *testing.T) {
	target := automation.Subscription{ID: "sub", WorkspaceID: "w", DefinitionID: "def", CreatedBy: "member", Enabled: true, Generation: 2}
	raw, _ := json.Marshal(target)
	disabled, moved := target, target
	disabled.Enabled = false
	moved.Generation = 3
	dbDown := errors.New("database down")
	member := func(context.Context, string) (iam.Principal, error) { return principal(iam.WorkspaceMember), nil }
	cases := []struct {
		name       string
		source     string
		created    time.Duration
		target     []byte
		rows       fakeQuerier
		principal  func(context.Context, string) (iam.Principal, error)
		noIdentity bool
		want       routeOutcome
		wantErr    bool
	}{
		{name: "admitted", want: routeOutcome{}},
		{name: "expired", created: 25 * time.Hour, want: routeOutcome{"expired", "admission_deadline_exceeded"}},
		{name: "corrupt target", target: []byte("{"), wantErr: true},
		{name: "legacy route without definition row", rows: fakeQuerier{definitionQuery: scanErr(pgx.ErrNoRows)}, want: routeOutcome{}},
		{name: "definition read fails", rows: fakeQuerier{definitionQuery: scanErr(dbDown)}, wantErr: true},
		{name: "definition deleted", source: "manual:member", rows: fakeQuerier{definitionQuery: scanState(false, true)}, want: routeOutcome{"rejected", "definition_deleted"}},
		{name: "definition paused", rows: fakeQuerier{definitionQuery: scanState(true, false)}, want: routeOutcome{"canceled", "definition_paused"}},
		{name: "paused definition admits a manual run", source: "manual:member", rows: fakeQuerier{definitionQuery: scanState(true, false)}, want: routeOutcome{}},
		{name: "subscription removed", rows: fakeQuerier{subscriptionQuery: scanErr(pgx.ErrNoRows)}, want: routeOutcome{"canceled", "subscription_removed"}},
		{name: "subscription read fails", rows: fakeQuerier{subscriptionQuery: scanErr(dbDown)}, wantErr: true},
		{name: "subscription disabled", rows: fakeQuerier{subscriptionQuery: scanJSON(disabled)}, want: routeOutcome{"canceled", "subscription_disabled"}},
		{name: "subscription generation changed", rows: fakeQuerier{subscriptionQuery: scanJSON(moved)}, want: routeOutcome{"canceled", "subscription_disabled"}},
		{name: "manual run has no subscription", source: "manual:member", rows: fakeQuerier{subscriptionQuery: scanErr(pgx.ErrNoRows)}, want: routeOutcome{}},
		{name: "api run has no subscription", source: "api:token", rows: fakeQuerier{subscriptionQuery: scanErr(pgx.ErrNoRows), tokenQuery: scanBool(false)}, want: routeOutcome{}},
		{name: "api token revoked", source: "api:token", rows: fakeQuerier{tokenQuery: scanBool(true)}, want: routeOutcome{"canceled", "token_revoked"}},
		{name: "api token removed", source: "api:token", rows: fakeQuerier{tokenQuery: scanErr(pgx.ErrNoRows)}, want: routeOutcome{"canceled", "token_revoked"}},
		{name: "api token read fails", source: "api:token", rows: fakeQuerier{tokenQuery: scanErr(dbDown)}, wantErr: true},
		{name: "no identity resolver", noIdentity: true, want: routeOutcome{"pending", "identity_resolver_unavailable"}},
		{name: "identity service down", principal: func(context.Context, string) (iam.Principal, error) { return iam.Principal{}, dbDown }, want: routeOutcome{"pending", "identity_service_unavailable"}},
		{name: "identity revoked", principal: func(context.Context, string) (iam.Principal, error) {
			return iam.Principal{}, iam.ErrAuthenticationFailed
		}, want: routeOutcome{"rejected", "execution_identity_unauthorized"}},
		{name: "identity read only", principal: func(context.Context, string) (iam.Principal, error) { return principal(iam.WorkspaceViewer), nil }, want: routeOutcome{"rejected", "execution_identity_unauthorized"}},
		{name: "lock read fails", rows: fakeQuerier{lockQuery: scanErr(dbDown)}, wantErr: true},
		{name: "lock held", rows: fakeQuerier{lockQuery: scanBool(false)}, want: routeOutcome{"pending", "awaiting_admission"}},
		{name: "active read fails", rows: fakeQuerier{activeQuery: scanErr(dbDown)}, wantErr: true},
		{name: "previous run active", rows: fakeQuerier{activeQuery: scanBool(true), revisionQuery: scanString("")}, want: routeOutcome{"pending", "awaiting_previous_run"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows := fakeQuerier{"automation_concurrency_settings": scanConcurrencyDefaults(), revisionQuery: scanString(""), definitionQuery: scanState(false, false), subscriptionQuery: scanJSON(target), lockQuery: scanBool(true), activeQuery: scanBool(false)}
			maps.Copy(rows, tc.rows)
			route := eventRoute{workspace: "w", id: "route", source: "github", target: raw, created: time.Now().Add(-tc.created)}
			if tc.source != "" {
				route.source = tc.source
			}
			if tc.target != nil {
				route.target = tc.target
			}
			q := &EventQueue{Principal: member}
			if tc.principal != nil || tc.noIdentity {
				q.Principal = tc.principal
			}
			a, out, err := q.admit(t.Context(), rows, route)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("outcome = %#v, want an error", out)
				}
				return
			}
			if err != nil || out != tc.want || out.done() != (tc.want.status != "") {
				t.Fatalf("outcome = %#v %v, want %#v", out, err, tc.want)
			}
			if !out.done() && (a.target.ID != "sub" || a.principal.SubjectID != "member") {
				t.Fatalf("admission = %#v", a)
			}
		})
	}
}

func TestReplayRefusalExplainsTheStoredReason(t *testing.T) {
	cases := []struct {
		reason, text string
	}{
		{reason: "not_found", text: "尚未发布"},
		{reason: "workspace_credential_required", text: "平台 Key"},
		{reason: "definition_deleted", text: "准入已被拒绝"},
	}
	for _, tc := range cases {
		err := replayRefusal(tc.reason)
		if !errors.Is(err, ErrIdempotencyRejected) || errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.text) || !strings.Contains(err.Error(), "Idempotency-Key") {
			t.Fatalf("reason %s: %v", tc.reason, err)
		}
	}
}

func TestInvocationOutcomeClassifiesRefusals(t *testing.T) {
	route := eventRoute{workspace: "w", id: "route"}
	target := automation.Subscription{ID: "sub", DefinitionID: "def", Revision: 1}
	cases := []struct {
		name string
		err  error
		want routeOutcome
	}{
		{name: "structured refusal", err: &AdmissionError{Code: "environment_unavailable"}, want: routeOutcome{"rejected", "environment_unavailable"}},
		{name: "refusal without code", err: &AdmissionError{Code: " "}, want: routeOutcome{"rejected", "admission_rejected"}},
		{name: "invalid", err: ErrInvalid, want: routeOutcome{"rejected", "admission_rejected"}},
		{name: "forbidden", err: ErrForbidden, want: routeOutcome{"rejected", "admission_rejected"}},
		{name: "conflict", err: ErrConflict, want: routeOutcome{"rejected", "admission_rejected"}},
		{name: "not found", err: ErrNotFound, want: routeOutcome{"rejected", "not_found"}},
		{name: "missing credential", err: ErrModelCredential, want: routeOutcome{"rejected", "workspace_credential_required"}},
		{name: "flow memory outage", err: ErrFlowMemoryUnavailable, want: routeOutcome{"pending", "flow_memory_unavailable"}},
		{name: "outage", err: ErrUnavailable, want: routeOutcome{"pending", "execution_service_unavailable"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := invocationOutcome(tc.err, route, target); got != tc.want {
				t.Fatalf("outcome = %#v, want %#v", got, tc.want)
			}
		})
	}
	if err := receiptPendingUnavailable(automation.EventReceipt{Routes: []automation.EventRoute{{Status: "pending", Attempts: 1, Failure: "flow_memory_unavailable"}}}); !errors.Is(err, ErrFlowMemoryUnavailable) {
		t.Fatalf("expected ErrFlowMemoryUnavailable, got %v", err)
	}
	if err := receiptPendingUnavailable(automation.EventReceipt{Routes: []automation.EventRoute{{Status: "pending", Attempts: 1, Failure: "awaiting_previous_run"}}}); err != nil {
		t.Fatalf("expected nil for awaiting_previous_run, got %v", err)
	}
}
