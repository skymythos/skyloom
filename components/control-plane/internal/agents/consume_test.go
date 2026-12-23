package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// fakeTx 只实现 consume 用到的方法。其他方法调用嵌入的 nil 接口，会直接 panic。
type fakeTx struct {
	pgx.Tx
	rows      fakeQuerier
	execErr   error
	execs     []string
	committed bool
}

func (f *fakeTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return f.rows.QueryRow(ctx, sql, args...)
}

func (f *fakeTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	f.execs = append(f.execs, sql)
	return pgconn.CommandTag{}, f.execErr
}

func (f *fakeTx) Commit(context.Context) error {
	f.committed = true
	return nil
}

const (
	claimQuery = "cowork_event_routes"
	eventQuery = "FROM cowork_events WHERE"
)

func scanRoute(source string, created time.Time) fakeRow {
	target, _ := json.Marshal(automation.Subscription{ID: "sub", WorkspaceID: "w", DefinitionID: "def", CreatedBy: "member", Enabled: true, Mapping: map[string]string{"value": "missing.field"}})
	return func(dest ...any) error {
		*dest[0].(*string), *dest[1].(*string), *dest[2].(*string), *dest[3].(*string) = "w", "route", source, "event"
		*dest[4].(*[]byte) = target
		*dest[5].(*time.Time) = created
		return nil
	}
}

func TestConsumeClaimsAdmitsAndFinishesRoutes(t *testing.T) {
	now := time.Now()
	dbDown := errors.New("database down")
	admitted := func(event fakeRow) fakeQuerier {
		return fakeQuerier{claimQuery: scanRoute("manual:member", now), definitionQuery: scanState(false, false), lockQuery: scanBool(true), activeQuery: scanBool(false), eventQuery: event}
	}
	cases := []struct {
		name       string
		rows       fakeQuerier
		execErr    error
		want       bool
		wantErr    bool
		wantStatus bool
	}{
		{name: "no pending route", rows: fakeQuerier{claimQuery: scanErr(pgx.ErrNoRows)}},
		{name: "claim fails", rows: fakeQuerier{claimQuery: scanErr(dbDown)}, wantErr: true},
		{name: "expired route finishes", rows: fakeQuerier{claimQuery: scanRoute("manual:member", now.Add(-25*time.Hour))}, want: true, wantStatus: true},
		{name: "finish write fails", rows: fakeQuerier{claimQuery: scanRoute("manual:member", now.Add(-25*time.Hour))}, execErr: dbDown, wantErr: true},
		{name: "admission check fails", rows: fakeQuerier{claimQuery: scanRoute("manual:member", now), definitionQuery: scanState(false, false), lockQuery: scanErr(dbDown)}, wantErr: true},
		{name: "event read fails", rows: admitted(scanErr(dbDown)), wantErr: true},
		{name: "unmapped event input rejects route", rows: admitted(scanJSON(automation.Event{ID: "event", Data: map[string]any{}})), want: true, wantStatus: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx := &fakeTx{rows: tc.rows, execErr: tc.execErr}
			q := &EventQueue{Principal: func(context.Context, string) (iam.Principal, error) { return principal(iam.WorkspaceMember), nil }}
			got, err := q.consume(t.Context(), tx)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("consume() = %v, %v; want %v, error %v", got, err, tc.want, tc.wantErr)
			}
			if tc.wantStatus && (len(tx.execs) != 1 || !tx.committed) {
				t.Fatalf("finishRoute did not write and commit: execs=%v committed=%v", tx.execs, tx.committed)
			}
		})
	}
}
