package managed

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMemoryStoreLeaseFencingInvocationsAndSegments(t *testing.T) {
	t.Parallel()

	store := NewMemoryStore()
	spec := RunSpec{
		WorkspaceID: "ws-1",
		RunID:       "run-1",
		Domain:      DomainAutomation,
		ClusterID:   "e2b-auto",
		Nodes:       []NodeSpec{{ID: "step-1", Prompt: "hello", Model: ModelSpec{APIKey: "secret-should-strip"}}},
		Git:         &GitSpec{RepositoryURL: "https://git.example/repo.git", AuthHeader: "Bearer secret-token"},
	}
	rec, created, err := store.CreateOrGetRun(t.Context(), spec)
	if err != nil || !created || rec.State != StateQueued || rec.Spec.Git.AuthHeader != "" || rec.Spec.Nodes[0].Model.APIKey != "" {
		t.Fatalf("CreateOrGetRun = %#v created=%v err=%v", rec, created, err)
	}
	_, created2, err := store.CreateOrGetRun(t.Context(), spec)
	if err != nil || created2 {
		t.Fatalf("duplicate CreateOrGetRun = created=%v err=%v", created2, err)
	}

	now := time.Now().UTC()
	claimed, ok, err := store.ClaimNextRun(t.Context(), "worker-a", 30*time.Second, now)
	if err != nil || !ok || claimed.WriterEpoch != 2 || claimed.State != StateRunning {
		t.Fatalf("ClaimNextRun = %#v ok=%v err=%v", claimed, ok, err)
	}
	if err := store.RenewLease(t.Context(), "ws-1", "run-1", "worker-a", claimed.WriterEpoch, now.Add(time.Minute)); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	// Simulate lease expiry + takeover by worker-b advancing writer_epoch to 3.
	claimed2, ok, err := store.ClaimNextRun(t.Context(), "worker-b", 30*time.Second, now.Add(2*time.Minute))
	if err != nil || !ok || claimed2.WriterEpoch != 3 {
		t.Fatalf("lease takeover ClaimNextRun = %#v ok=%v err=%v", claimed2, ok, err)
	}
	if err := store.RenewLease(t.Context(), "ws-1", "run-1", "worker-a", 2, now.Add(3*time.Minute)); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("expected ErrLeaseLost on stale epoch, got %v", err)
	}
	err = store.CommitSegment(t.Context(), transcriptstore.SegmentMeta{
		Key: transcriptstore.CorrelationKey{WorkspaceID: "ws-1", RunID: "run-1", NodeID: "step-1", Attempt: 1, WriterEpoch: 2},
	})
	if !errors.Is(err, transcriptstore.ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch for zombie writer commit, got %v", err)
	}
	err = store.CommitSegment(t.Context(), transcriptstore.SegmentMeta{
		Key:       transcriptstore.CorrelationKey{WorkspaceID: "ws-1", RunID: "run-1", NodeID: "step-1", Attempt: 1, WriterEpoch: 3},
		SegIndex:  0,
		SeqStart:  1,
		SeqEnd:    5,
		ObjectKey: "seg0.journal.zst",
	})
	if err != nil {
		t.Fatalf("CommitSegment epoch 3: %v", err)
	}
	segs, err := store.ListSegments(t.Context(), "ws-1", "run-1", "step-1", 1)
	if err != nil || len(segs) != 1 || segs[0].ObjectKey != "seg0.journal.zst" {
		t.Fatalf("ListSegments = %#v err=%v", segs, err)
	}
	err = store.CommitSegment(t.Context(), transcriptstore.SegmentMeta{
		Key:       transcriptstore.CorrelationKey{WorkspaceID: "ws-1", RunID: "run-1", NodeID: "step-1", Attempt: 1, WriterEpoch: 3},
		SegIndex:  0,
		SeqStart:  1,
		SeqEnd:    6,
		ObjectKey: "seg0-updated.journal.zst",
	})
	if err != nil {
		t.Fatalf("CommitSegment upsert epoch 3: %v", err)
	}
	segs, err = store.ListSegments(t.Context(), "ws-1", "run-1", "step-1", 1)
	if err != nil || len(segs) != 1 || segs[0].ObjectKey != "seg0-updated.journal.zst" {
		t.Fatalf("ListSegments after upsert = %#v err=%v", segs, err)
	}

	if err := store.ParkWaitingRun(t.Context(), "ws-1", "run-1", 3, "", map[string]dagengine.State{"step-1": dagengine.Running}); err != nil {
		t.Fatalf("ParkWaitingRun: %v", err)
	}
	inv, err := store.RecordInvocation(t.Context(), InvocationRecord{
		WorkspaceID: "ws-1", ParentRunID: "run-1", NodeID: "step-1", Attempt: 1,
		IdempotencyKey: "idem-1", ChildTaskID: "task-child-1", State: InvocationPending,
	})
	if err != nil || inv.ChildTaskID != "task-child-1" {
		t.Fatalf("RecordInvocation = %#v err=%v", inv, err)
	}
	wokeInv, woke, err := store.CompleteInvocationByChildTask(t.Context(), "task-child-1", InvocationCompleted, []byte(`{"ok":true}`))
	if err != nil || !woke || wokeInv.State != InvocationCompleted {
		t.Fatalf("CompleteInvocationByChildTask = %#v woke=%v err=%v", wokeInv, woke, err)
	}
	parentAfterWake, err := store.GetRun(t.Context(), "ws-1", "run-1")
	if err != nil || parentAfterWake.State != StateQueued {
		t.Fatalf("expected waiting parent re-queued, got %#v err=%v", parentAfterWake, err)
	}
	invs, err := store.ListInvocations(t.Context(), "ws-1", "run-1")
	if err != nil || len(invs) != 1 {
		t.Fatalf("ListInvocations = %#v err=%v", invs, err)
	}
	canceled, err := store.CancelRun(t.Context(), "ws-1", "run-1", "user stopped")
	if err != nil || canceled.State != StateCanceled || canceled.WriterEpoch != 4 {
		t.Fatalf("CancelRun = %#v err=%v", canceled, err)
	}
}

type mockRow struct {
	scan func(...any) error
}

func (r mockRow) Scan(dest ...any) error { return r.scan(dest...) }

type mockRows struct {
	idx  int
	rows [][]any
	err  error
}

func (r *mockRows) Close()                                       {}
func (r *mockRows) Err() error                                   { return r.err }
func (r *mockRows) CommandTag() pgconn.CommandTag                { return pgconn.NewCommandTag("SELECT") }
func (r *mockRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *mockRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}
func (r *mockRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	for i := range dest {
		switch ptr := dest[i].(type) {
		case *string:
			*ptr = row[i].(string)
		case *int:
			*ptr = row[i].(int)
		case *int64:
			*ptr = row[i].(int64)
		case *[]byte:
			*ptr = row[i].([]byte)
		case *time.Time:
			*ptr = row[i].(time.Time)
		}
	}
	return nil
}
func (r *mockRows) Values() ([]any, error) { return nil, nil }
func (r *mockRows) RawValues() [][]byte    { return nil }
func (r *mockRows) Conn() *pgx.Conn        { return nil }

type mockPG struct {
	execCalls    []string
	rowsAffected int64
	rowHandler   func(sql string, args []any) pgx.Row
	queryHandler func(sql string, args []any) pgx.Rows
}

func (m *mockPG) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	m.execCalls = append(m.execCalls, sql)
	return pgconn.NewCommandTag("UPDATE " + string(rune('0'+m.rowsAffected))), nil
}

func (m *mockPG) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	if m.queryHandler != nil {
		return m.queryHandler(sql, args), nil
	}
	return &mockRows{}, nil
}

func (m *mockPG) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	if m.rowHandler != nil {
		return m.rowHandler(sql, args)
	}
	return mockRow{scan: func(...any) error { return pgx.ErrNoRows }}
}

func TestPostgresStoreQueriesAndFencing(t *testing.T) {
	t.Parallel()

	pg := &mockPG{rowsAffected: 1}
	store := NewPostgresStore(nil)
	store.query = pg

	if err := store.Migrate(t.Context()); err != nil || len(pg.execCalls) != 9 ||
		!strings.Contains(pg.execCalls[0], "managed_runs") ||
		!strings.Contains(pg.execCalls[1], "sandbox_incarnation") ||
		!strings.Contains(pg.execCalls[2], "managed_run_invocations_parent_idx") ||
		!strings.Contains(pg.execCalls[3], "managed_run_secrets") ||
		!strings.Contains(pg.execCalls[4], "active_elapsed_ms") ||
		!strings.Contains(pg.execCalls[5], "wait_kind") || !strings.Contains(pg.execCalls[6], "managed_sandbox_retirements_due_idx") ||
		!strings.Contains(pg.execCalls[7], "managed_runs_child_wait_reconciliation_idx") ||
		!strings.Contains(pg.execCalls[8], "approval_grant_json") {
		t.Fatalf("Migrate failed: calls=%d err=%v", len(pg.execCalls), err)
	}

	now := time.Now().UTC()
	var seenClaimSQL string
	specJSON, _ := json.Marshal(RunSpec{WorkspaceID: "ws", RunID: "r1", Domain: DomainTask, ClusterID: "c1", Nodes: []NodeSpec{{ID: "n1"}}})
	pg.rowHandler = func(sql string, _ []any) pgx.Row {
		if strings.Contains(sql, "queued_candidate") {
			seenClaimSQL = sql
		}
		if strings.Contains(sql, "INSERT INTO managed_run_invocations") {
			return mockRow{scan: func(dest ...any) error {
				*(dest[0].(*string)) = "ws"
				*(dest[1].(*string)) = "r1"
				*(dest[2].(*string)) = "n1"
				*(dest[3].(*int)) = 1
				*(dest[4].(*string)) = "idem"
				*(dest[5].(*string)) = "child-1"
				*(dest[6].(*string)) = string(InvocationCompleted)
				*(dest[7].(*[]byte)) = []byte(`{}`)
				*(dest[8].(*time.Time)) = now
				*(dest[9].(*time.Time)) = now
				return nil
			}}
		}
		if strings.Contains(sql, "WITH updated_inv") {
			return mockRow{scan: func(dest ...any) error {
				*(dest[0].(*string)) = "ws"
				*(dest[1].(*string)) = "r1"
				*(dest[2].(*string)) = "n1"
				*(dest[3].(*int)) = 1
				*(dest[4].(*string)) = "idem"
				*(dest[5].(*string)) = "child-1"
				*(dest[6].(*string)) = string(InvocationCompleted)
				*(dest[7].(*[]byte)) = []byte(`{}`)
				*(dest[8].(*time.Time)) = now
				*(dest[9].(*time.Time)) = now
				*(dest[10].(*bool)) = true
				return nil
			}}
		}
		return mockRow{scan: func(dest ...any) error {
			*(dest[0].(*string)) = "ws"
			*(dest[1].(*string)) = "r1"
			*(dest[2].(*string)) = string(DomainTask)
			*(dest[3].(*string)) = "c1"
			*(dest[4].(*string)) = string(StateRunning)
			*(dest[5].(*string)) = "w1"
			*(dest[6].(**time.Time)) = &now
			*(dest[7].(*int64)) = 2
			*(dest[8].(*string)) = "sbx-1"
			*(dest[9].(*int64)) = 3
			*(dest[10].(*string)) = "sess-1"
			*(dest[11].(*int64)) = 42
			*(dest[12].(*int64)) = 10
			*(dest[13].(*[]byte)) = []byte(`{"n1":1}`)
			*(dest[14].(*[]byte)) = specJSON
			*(dest[15].(*[]byte)) = []byte(`{}`)
			*(dest[16].(*string)) = ""
			*(dest[17].(*int64)) = 0
			*(dest[18].(**time.Time)) = nil
			*(dest[19].(**time.Time)) = nil
			*(dest[20].(*int64)) = 0
			*(dest[21].(*time.Time)) = now
			*(dest[22].(*time.Time)) = now
			*(dest[23].(*string)) = ""
			*(dest[24].(*[]byte)) = []byte(`{}`)
			*(dest[25].(*[]byte)) = nil
			return nil
		}}
	}
	pg.queryHandler = func(sql string, _ []any) pgx.Rows {
		if strings.Contains(sql, "run_transcript_segments") {
			return &mockRows{rows: [][]any{{"ws", "r1", "n1", 1, 0, int64(1), int64(5), "key", int64(10), int64(100), "abc", int64(2)}}}
		}
		return &mockRows{rows: [][]any{{"ws", "r1", "n1", 1, "idem", "child-1", "pending", []byte(`{}`), now, now}}}
	}

	rec, created, err := store.CreateOrGetRun(t.Context(), RunSpec{WorkspaceID: "ws", RunID: "r1", Domain: DomainTask, ClusterID: "c1", Nodes: []NodeSpec{{ID: "n1"}}})
	if err != nil || !created || rec.ShimPID != 42 || rec.SandboxIncarnation != 3 {
		t.Fatalf("PostgresStore.CreateOrGetRun = %#v created=%v err=%v", rec, created, err)
	}
	if _, _, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, now); err != nil {
		t.Fatalf("ClaimNextRun: %v", err)
	}
	if !strings.Contains(seenClaimSQL, "queued_candidate") || !strings.Contains(seenClaimSQL, "expired_candidate") || !strings.Contains(seenClaimSQL, "UNION ALL") {
		t.Fatalf("expected UNION ALL two-CTE ClaimNextRun SQL, got: %s", seenClaimSQL)
	}
	if err := store.RenewLease(t.Context(), "ws", "r1", "w1", 2, now.Add(time.Minute)); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if err := store.SaveCheckpoint(t.Context(), "ws", "r1", 2, Checkpoint{SandboxID: "sbx-1", SandboxIncarnation: 3, ACPSessionID: "sess-1", ShimPID: 42, CursorSeq: 10}); err != nil {
		t.Fatalf("SaveCheckpoint: %v", err)
	}
	if err := store.CompleteRun(t.Context(), "ws", "r1", 2, RunResult{}); err != nil {
		t.Fatalf("CompleteRun: %v", err)
	}
	if err := store.FailRun(t.Context(), "ws", "r1", 2, "boom", RunResult{}); err != nil {
		t.Fatalf("FailRun: %v", err)
	}
	if err := store.ParkWaitingRun(t.Context(), "ws", "r1", 2, "", map[string]dagengine.State{"n1": dagengine.Running}); err != nil {
		t.Fatalf("ParkWaitingRun: %v", err)
	}
	if _, err := store.CancelRun(t.Context(), "ws", "r1", "abort"); err != nil {
		t.Fatalf("CancelRun: %v", err)
	}
	if invs, err := store.ListInvocations(t.Context(), "ws", "r1"); err != nil || len(invs) != 1 {
		t.Fatalf("ListInvocations = %#v err=%v", invs, err)
	}
	if _, err := store.RecordInvocation(t.Context(), InvocationRecord{WorkspaceID: "ws", ParentRunID: "r1", NodeID: "n1", Attempt: 1, IdempotencyKey: "idem", ChildTaskID: "child-1"}); err != nil {
		t.Fatalf("RecordInvocation: %v", err)
	}
	if _, woke, err := store.CompleteInvocationByChildTask(t.Context(), "child-1", InvocationCompleted, nil); err != nil || !woke {
		t.Fatalf("CompleteInvocationByChildTask: woke=%v err=%v", woke, err)
	}
	if segs, err := store.ListSegments(t.Context(), "ws", "r1", "n1", 1); err != nil || len(segs) != 1 || segs[0].RecordCount != 5 {
		t.Fatalf("ListSegments = %#v err=%v", segs, err)
	}
	if runSegs, err := store.ListRunSegments(t.Context(), "ws", "r1"); err != nil || len(runSegs) != 1 || runSegs[0].RecordCount != 5 {
		t.Fatalf("ListRunSegments = %#v err=%v", runSegs, err)
	}
	if err := store.CommitSegment(t.Context(), transcriptstore.SegmentMeta{Key: transcriptstore.CorrelationKey{WorkspaceID: "ws", RunID: "r1", NodeID: "n1", Attempt: 1, WriterEpoch: 2}}); err != nil {
		t.Fatalf("CommitSegment: %v", err)
	}

	pg.rowsAffected = 0
	if err := store.CommitSegment(t.Context(), transcriptstore.SegmentMeta{Key: transcriptstore.CorrelationKey{WorkspaceID: "ws", RunID: "r1", NodeID: "n1", Attempt: 1, WriterEpoch: 2}}); !errors.Is(err, transcriptstore.ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch when 0 rows updated, got %v", err)
	}
}

func assertRunCheckpointPG(t *testing.T, rec RunRecord, wantSandbox string, wantInc int, wantSession string, wantPID uint32, wantCursor uint64) {
	t.Helper()
	if rec.SandboxID != wantSandbox || rec.SandboxIncarnation != wantInc || rec.ACPSessionID != wantSession || rec.ShimPID != wantPID || rec.CursorSeq != wantCursor {
		t.Fatalf("unexpected run checkpoint: got (sandbox=%q inc=%d session=%q pid=%d cursor=%d) want (sandbox=%q inc=%d session=%q pid=%d cursor=%d)",
			rec.SandboxID, rec.SandboxIncarnation, rec.ACPSessionID, rec.ShimPID, rec.CursorSeq,
			wantSandbox, wantInc, wantSession, wantPID, wantCursor)
	}
}

func mustPGNoErr(t *testing.T, err error, step string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", step, err)
	}
}

func openIsolatedPGStore(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("FUSION_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("FUSION_TEST_DATABASE_URL not set")
	}
	basePool, err := pgxpool.New(t.Context(), dsn)
	mustPGNoErr(t, err, "pgxpool.New base")
	schema := "managed_live_" + strings.ToLower(rand.Text())
	_, err = basePool.Exec(t.Context(), "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize())
	mustPGNoErr(t, err, "CREATE SCHEMA")

	cfg, err := pgxpool.ParseConfig(dsn)
	mustPGNoErr(t, err, "pgxpool.ParseConfig")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	mustPGNoErr(t, err, "pgxpool.NewWithConfig")

	t.Cleanup(func() {
		pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = basePool.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		basePool.Close()
	})

	store := NewPostgresStore(pool)
	mustPGNoErr(t, store.Migrate(t.Context()), "Migrate")
	return store
}

func claimExpectedRunPG(t *testing.T, store *PostgresStore, wantRunID string) RunRecord {
	t.Helper()
	rec, ok, err := store.ClaimNextRun(t.Context(), "test-worker", time.Minute, time.Now().UTC())
	if err != nil || !ok || rec.RunID != wantRunID {
		t.Fatalf("ClaimNextRun: ok=%v rec=%#v err=%v", ok, rec, err)
	}
	return rec
}

func verifyLiveSegmentEpochUpsertPG(t *testing.T, store *PostgresStore, wsID, runID string, epoch1, epoch2 uint64) {
	t.Helper()
	if err := store.CommitSegment(t.Context(), transcriptstore.SegmentMeta{
		Key:       transcriptstore.CorrelationKey{WorkspaceID: wsID, RunID: runID, NodeID: "plan", Attempt: 1, WriterEpoch: epoch1},
		SegIndex:  0,
		SeqStart:  1,
		SeqEnd:    2,
		ObjectKey: "epoch-2-seg0.zst",
	}); !errors.Is(err, transcriptstore.ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch for stale epoch %d under active %d, got %v", epoch1, epoch2, err)
	}
	mustPGNoErr(t, store.CommitSegment(t.Context(), transcriptstore.SegmentMeta{
		Key:       transcriptstore.CorrelationKey{WorkspaceID: wsID, RunID: runID, NodeID: "plan", Attempt: 1, WriterEpoch: epoch2},
		SegIndex:  0,
		SeqStart:  1,
		SeqEnd:    4,
		ObjectKey: "epoch-3-seg0.zst",
	}), "CommitSegment active higher-epoch upsert")
	segs, err := store.ListSegments(t.Context(), wsID, runID, "plan", 1)
	if err != nil || len(segs) != 1 || segs[0].ObjectKey != "epoch-3-seg0.zst" || segs[0].Key.WriterEpoch != epoch2 {
		t.Fatalf("ListSegments after upsert = %#v err=%v", segs, err)
	}
}

func TestPostgresStoreLiveRoundTrip(t *testing.T) {
	store := openIsolatedPGStore(t)
	wsID := "ws-pg-live-" + rand.Text()

	spec := RunSpec{WorkspaceID: wsID, RunID: "r-live-1", Domain: DomainAutomation, ClusterID: "e2b-auto", Nodes: []NodeSpec{{ID: "plan", Prompt: "hello"}}}
	_, created, err := store.CreateOrGetRun(t.Context(), spec)
	if err != nil || !created {
		t.Fatalf("CreateOrGetRun: created=%v err=%v", created, err)
	}

	claimed := claimExpectedRunPG(t, store, "r-live-1")
	mustPGNoErr(t, store.SaveCheckpoint(t.Context(), wsID, "r-live-1", claimed.WriterEpoch, Checkpoint{
		SandboxID: "sbx-1", SandboxIncarnation: 1, ACPSessionID: "sess-1", ShimPID: 48, CursorSeq: 12,
		DAGState: map[string]dagengine.State{"plan": dagengine.Running},
	}), "SaveCheckpoint inc 1")
	// Same incarnation with empty session/zero PID must preserve existing session/PID.
	mustPGNoErr(t, store.SaveCheckpoint(t.Context(), wsID, "r-live-1", claimed.WriterEpoch, Checkpoint{
		SandboxID: "sbx-1", SandboxIncarnation: 1, CursorSeq: 15,
		DAGState: map[string]dagengine.State{"plan": dagengine.Running},
	}), "SaveCheckpoint inc 1 preserve")
	rec, err := store.GetRun(t.Context(), wsID, "r-live-1")
	mustPGNoErr(t, err, "GetRun inc 1")
	assertRunCheckpointPG(t, rec, "sbx-1", 1, "sess-1", 48, 15)
	mustPGNoErr(t, store.CommitSegment(t.Context(), transcriptstore.SegmentMeta{
		Key:       transcriptstore.CorrelationKey{WorkspaceID: wsID, RunID: "r-live-1", NodeID: "plan", Attempt: 1, WriterEpoch: claimed.WriterEpoch},
		SegIndex:  0,
		SeqStart:  1,
		SeqEnd:    2,
		ObjectKey: "epoch-2-seg0.zst",
	}), "CommitSegment pre-park")

	mustPGNoErr(t, store.ParkWaitingRun(t.Context(), wsID, "r-live-1", claimed.WriterEpoch, "", map[string]dagengine.State{"plan": dagengine.Succeeded}), "ParkWaitingRun")
	parked, err := store.GetRun(t.Context(), wsID, "r-live-1")
	if err != nil || parked.State != StateWaiting {
		t.Fatalf("GetRun parked: rec=%#v err=%v", parked, err)
	}
	assertRunCheckpointPG(t, parked, "", 1, "", 0, 15)

	resumed, ok, err := store.ResumeWaitingRun(t.Context(), wsID, "r-live-1", "APPROVED")
	if err != nil || !ok || resumed.State != StateQueued {
		t.Fatalf("ResumeWaitingRun: ok=%v rec=%#v err=%v", ok, resumed, err)
	}
	claimed2 := claimExpectedRunPG(t, store, "r-live-1")
	verifyLiveSegmentEpochUpsertPG(t, store, wsID, "r-live-1", claimed.WriterEpoch, claimed2.WriterEpoch)
	mustPGNoErr(t, store.SaveCheckpoint(t.Context(), wsID, "r-live-1", claimed2.WriterEpoch, Checkpoint{
		SandboxID: "sbx-2", SandboxIncarnation: 2, CursorSeq: 15,
	}), "SaveCheckpoint inc 2 reset")
	rec2, err := store.GetRun(t.Context(), wsID, "r-live-1")
	mustPGNoErr(t, err, "GetRun inc 2 reset")
	assertRunCheckpointPG(t, rec2, "sbx-2", 2, "", 0, 15)

	mustPGNoErr(t, store.SaveCheckpoint(t.Context(), wsID, "r-live-1", claimed2.WriterEpoch, Checkpoint{
		SandboxID: "sbx-2", SandboxIncarnation: 2, ACPSessionID: "sess-2", ShimPID: 99, CursorSeq: 22,
	}), "SaveCheckpoint inc 2 bind")
	rec3, err := store.GetRun(t.Context(), wsID, "r-live-1")
	mustPGNoErr(t, err, "GetRun inc 2 bind")
	assertRunCheckpointPG(t, rec3, "sbx-2", 2, "sess-2", 99, 22)

	mustPGNoErr(t, store.CompleteRun(t.Context(), wsID, "r-live-1", claimed2.WriterEpoch, RunResult{Nodes: map[string]NodeResult{"plan": {NodeID: "plan", State: string(dagengine.Succeeded)}}}), "CompleteRun")
}

func TestMemoryStoreClaimOrderByEligibility(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	now := t0
	store := NewMemoryStore()
	store.now = func() time.Time { return now }

	makeSpec := func(id string) RunSpec {
		return RunSpec{WorkspaceID: "ws-q", RunID: id, Domain: DomainTask, ClusterID: "c1", Nodes: []NodeSpec{{ID: "n1"}}}
	}
	_, _, _ = store.CreateOrGetRun(t.Context(), makeSpec("exp-later-created-earlier"))
	now = t0.Add(1 * time.Second)
	_, _, _ = store.CreateOrGetRun(t.Context(), makeSpec("exp-sooner-created-later"))
	// Claim both running runs with different lease_until durations so one expires before the other.
	if _, ok, _ := store.ClaimNextRun(t.Context(), "w1", 20*time.Second, now); !ok {
		t.Fatal("claim 1 failed")
	}
	if _, ok, _ := store.ClaimNextRun(t.Context(), "w1", 5*time.Second, now); !ok {
		t.Fatal("claim 2 failed")
	}

	now = t0.Add(10 * time.Second)
	_, _, _ = store.CreateOrGetRun(t.Context(), makeSpec("fresh-queued"))

	now = t0.Add(30 * time.Second)
	got1, ok, err := store.ClaimNextRun(t.Context(), "w2", time.Minute, now)
	if err != nil || !ok || got1.RunID != "exp-sooner-created-later" {
		t.Fatalf("expected expired run due before fresh submission, got %+v ok=%v err=%v", got1, ok, err)
	}
	got2, ok, err := store.ClaimNextRun(t.Context(), "w2", time.Minute, now)
	if err != nil || !ok || got2.RunID != "fresh-queued" {
		t.Fatalf("expected fresh submission before later expiry, got %+v ok=%v err=%v", got2, ok, err)
	}
	got3, ok, err := store.ClaimNextRun(t.Context(), "w2", time.Minute, now)
	if err != nil || !ok || got3.RunID != "exp-later-created-earlier" {
		t.Fatalf("expected remaining expired run last, got %+v ok=%v err=%v", got3, ok, err)
	}
}
