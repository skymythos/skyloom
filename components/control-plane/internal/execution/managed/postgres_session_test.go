package managed

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type mockSessionRows struct {
	idx  int
	rows [][]any
}

func (r *mockSessionRows) Close()                                       {}
func (r *mockSessionRows) Err() error                                   { return nil }
func (r *mockSessionRows) CommandTag() pgconn.CommandTag                { return pgconn.NewCommandTag("SELECT") }
func (r *mockSessionRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *mockSessionRows) Values() ([]any, error)                       { return nil, nil }
func (r *mockSessionRows) RawValues() [][]byte                          { return nil }
func (r *mockSessionRows) Conn() *pgx.Conn                              { return nil }
func (r *mockSessionRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}
func (r *mockSessionRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	for i := range dest {
		switch ptr := dest[i].(type) {
		case *string:
			*ptr = row[i].(string)
		case *int64:
			*ptr = row[i].(int64)
		case *[]byte:
			*ptr = row[i].([]byte)
		case *time.Time:
			*ptr = row[i].(time.Time)
		case **time.Time:
			if row[i] == nil {
				*ptr = nil
			} else {
				*ptr = row[i].(*time.Time)
			}
		}
	}
	return nil
}

func sessionRowValues(now time.Time, state RunState, waitKind WaitKind, pendingJSON []byte, specJSON []byte) []any {
	return []any{
		"ws", "sess-pg-1", string(DomainSession), "c1", string(state), "w1", &now,
		int64(2), "sbx-1", int64(1), "acp-1", int64(7), int64(5),
		[]byte(`{}`), specJSON, []byte(`{"turnCount":1}`), "",
		int64(120), &now, &now, int64(3), now, now, string(waitKind), pendingJSON, []byte(nil),
	}
}

func fillSessionMockRow(dest []any, vals []any) error {
	for i := range dest {
		switch ptr := dest[i].(type) {
		case *string:
			*ptr = vals[i].(string)
		case *int64:
			*ptr = vals[i].(int64)
		case *[]byte:
			*ptr = vals[i].([]byte)
		case *time.Time:
			*ptr = vals[i].(time.Time)
		case **time.Time:
			if vals[i] == nil {
				*ptr = nil
			} else {
				*ptr = vals[i].(*time.Time)
			}
		}
	}
	return nil
}

func TestPostgresStoreSessionOperationsAndJSONHelpers(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	specJSON, _ := json.Marshal(RunSpec{WorkspaceID: "ws", RunID: "sess-pg-1", Domain: DomainSession, ClusterID: "c1", Nodes: []NodeSpec{{ID: "n1"}}})
	approvalJSON, _ := json.Marshal(ToolApprovalRequest{ApprovalID: "apr-9", ToolName: "issue_refund", NodeID: "n1", Attempt: 1, RequestedAt: now})

	pg := &mockPG{rowsAffected: 1}
	store := NewPostgresStore(nil)
	store.query = pg

	// Test ParkSessionIdleWarm SQL & ErrLeaseLost branch.
	if err := store.ParkSessionIdleWarm(t.Context(), "ws", "sess-pg-1", 2, SuspendParams{
		SandboxID: "sbx-1", SuspendedAt: now, WaitExpiresAt: now.Add(time.Minute), ElapsedDeltaMs: 15,
	}); err != nil {
		t.Fatalf("ParkSessionIdleWarm: %v", err)
	}
	if !strings.Contains(pg.execCalls[len(pg.execCalls)-1], "wait_kind = 'idle_warm'") {
		t.Fatalf("unexpected ParkSessionIdleWarm SQL: %s", pg.execCalls[len(pg.execCalls)-1])
	}

	pg.rowsAffected = 0
	if err := store.ParkSessionIdleWarm(t.Context(), "ws", "sess-pg-1", 2, SuspendParams{SuspendedAt: now, WaitExpiresAt: now}); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("ParkSessionIdleWarm 0 rows = %v, want ErrLeaseLost", err)
	}
	pg.rowsAffected = 1

	// Test DemoteExpiredIdleWarm SQL and ExpireWaitingRuns exclusion.
	pg.rowHandler = func(_ string, _ []any) pgx.Row {
		return mockRow{scan: func(dest ...any) error {
			return fillSessionMockRow(dest, sessionRowValues(now, StateFailed, WaitKindNone, []byte(`{}`), specJSON))
		}}
	}
	var seenQueries []string
	pg.queryHandler = func(sql string, _ []any) pgx.Rows {
		seenQueries = append(seenQueries, sql)
		return &mockSessionRows{rows: [][]any{sessionRowValues(now, StateWaiting, WaitKindIdleWarm, []byte(`{}`), specJSON)}}
	}
	due, err := store.DemoteExpiredIdleWarm(t.Context(), now, 10)
	if err != nil || len(due) != 1 || due[0].WaitKind != WaitKindIdleWarm {
		t.Fatalf("DemoteExpiredIdleWarm = %#v err=%v", due, err)
	}
	if _, err := store.ExpireWaitingRuns(t.Context(), now, 10); err != nil {
		t.Fatalf("ExpireWaitingRuns: %v", err)
	}
	if !strings.Contains(seenQueries[1], "wait_kind NOT IN ('idle_warm', 'idle_cold')") {
		t.Fatalf("ExpireWaitingRuns must skip idle_warm/idle_cold: %s", seenQueries[1])
	}

	// Test MarkSessionIdleCold, AppendSessionTurn, and ResolveToolApproval.
	pg.rowHandler = func(sql string, _ []any) pgx.Row {
		if strings.Contains(sql, "wait_kind = 'idle_cold'") {
			return mockRow{scan: func(dest ...any) error {
				return fillSessionMockRow(dest, sessionRowValues(now, StateWaiting, WaitKindIdleCold, []byte(`{}`), specJSON))
			}}
		}
		if strings.Contains(sql, "lastApprovalDecision") {
			return mockRow{scan: func(dest ...any) error {
				return fillSessionMockRow(dest, sessionRowValues(now, StateQueued, WaitKindNone, []byte(`{}`), specJSON))
			}}
		}
		return mockRow{scan: func(dest ...any) error {
			return fillSessionMockRow(dest, sessionRowValues(now, StateQueued, WaitKindNone, approvalJSON, specJSON))
		}}
	}
	coldRec, ok, err := store.MarkSessionIdleCold(t.Context(), RunRecord{WorkspaceID: "ws", RunID: "sess-pg-1", WaitRevision: 3, Result: RunResult{TurnCount: 1}})
	if err != nil || !ok || coldRec.WaitKind != WaitKindIdleCold {
		t.Fatalf("MarkSessionIdleCold = %#v ok=%v err=%v", coldRec, ok, err)
	}
	turnRec, err := store.AppendSessionTurn(t.Context(), "ws", "sess-pg-1", "turn-next")
	if err != nil || turnRec.State != StateQueued {
		t.Fatalf("AppendSessionTurn = %#v err=%v", turnRec, err)
	}
	resRec, won, err := store.ResolveToolApproval(t.Context(), "ws", "sess-pg-1", "apr-9", 3, ToolApprovalDecision{Approved: true, ActorID: "u1"})
	if err != nil || !won || resRec.State != StateQueued {
		t.Fatalf("ResolveToolApproval = %#v won=%v err=%v", resRec, won, err)
	}

	// Test conflict branch on ResolveToolApproval & AppendSessionTurn fallback.
	pg.rowHandler = func(sql string, _ []any) pgx.Row {
		if strings.HasPrefix(strings.TrimSpace(sql), "SELECT") {
			return mockRow{scan: func(dest ...any) error {
				return fillSessionMockRow(dest, sessionRowValues(now, StateWaiting, WaitKindApproval, approvalJSON, specJSON))
			}}
		}
		return mockRow{scan: func(...any) error { return pgx.ErrNoRows }}
	}
	if _, won, err := store.ResolveToolApproval(t.Context(), "ws", "sess-pg-1", "apr-9", 99, ToolApprovalDecision{Approved: true}); won || !errors.Is(err, ErrApprovalConflict) {
		t.Fatalf("ResolveToolApproval mismatch = won=%v err=%v", won, err)
	}
	if _, err := store.AppendSessionTurn(t.Context(), "ws", "sess-pg-1", "hi"); !errors.Is(err, ErrApprovalPending) {
		t.Fatalf("AppendSessionTurn pending approval = %v, want ErrApprovalPending", err)
	}
	if recMiss, okMiss, errMiss := store.MarkSessionIdleCold(t.Context(), RunRecord{WorkspaceID: "ws", RunID: "sess-pg-1", WaitRevision: 99}); errMiss != nil || okMiss || recMiss.RunID != "sess-pg-1" {
		t.Fatalf("MarkSessionIdleCold CAS miss = %#v ok=%v err=%v", recMiss, okMiss, errMiss)
	}

	// Test JSON decode/marshal helpers and SessionSpec timeouts.
	if raw, err := marshalPendingApprovalJSON(&ToolApprovalRequest{ApprovalID: "apr-x", ToolName: "t"}); err != nil || !strings.Contains(string(raw), "apr-x") {
		t.Fatalf("marshalPendingApprovalJSON(non-nil) = %q err=%v", string(raw), err)
	}
	if req, err := decodePendingApprovalJSON([]byte(`{}`)); err != nil || req != nil {
		t.Fatalf("empty approval JSON = %#v err=%v", req, err)
	}
	if _, err := decodePendingApprovalJSON([]byte(`{bad`)); err == nil {
		t.Fatal("expected error for invalid pending_approval_json")
	}
	if raw, err := marshalPendingApprovalJSON(nil); err != nil || string(raw) != "{}" {
		t.Fatalf("marshalPendingApprovalJSON(nil) = %q err=%v", string(raw), err)
	}
}
