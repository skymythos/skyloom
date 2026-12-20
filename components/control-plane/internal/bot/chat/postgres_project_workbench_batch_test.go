package workspaceagent_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestProjectWorkbenchPostgresBatchKeepsFirstOrderAndRollsBackInvalidInput(t *testing.T) {
	r, _, workspace, user := newPostgresFixture(t, "workbench-batch-order")
	target := testWorkbenchTarget(workspace, user)
	if err := r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _ := readBatchedWorkbench(t, r, target, 0)
	now := time.Now().UTC()
	summary := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, ObservedAt: now}
	retained := api.ProjectSourceEvent{SchemaVersion: 1, EventID: "retained", Type: "thread.created", OccurredAt: now, Sequence: 10}
	first, err := r.CommitWorkbenchForTest(t.Context(), old, summary, []api.ProjectSourceEvent{retained}, 0)
	if err != nil || first.Watermark != 2 {
		t.Fatalf("first=%+v, err=%v", first, err)
	}
	old, _ = readBatchedWorkbench(t, r, target, first.Watermark)
	summary.SourceCursor = 90
	later := api.ProjectSourceEvent{SchemaVersion: 1, EventID: "later", Type: "thread.updated", OccurredAt: now, Sequence: 90, ThreadRevision: 4}
	earlier := api.ProjectSourceEvent{SchemaVersion: 1, EventID: "earlier", Type: "thread.created", OccurredAt: now, Sequence: 33}
	duplicate := later
	duplicate.ThreadRevision = 5
	legacyUsage := api.ProjectSourceEvent{Type: "runtime.usage"}
	latest, err := r.CommitWorkbenchForTest(t.Context(), old, summary, []api.ProjectSourceEvent{legacyUsage, later, retained, earlier, duplicate}, 7)
	if err != nil || latest.Watermark != 4 {
		t.Fatalf("latest=%+v, err=%v", latest, err)
	}
	current, page := readBatchedWorkbench(t, r, target, first.Watermark)
	if len(page.Events) != 2 || page.Events[0].EventID != later.EventID || page.Events[0].ThreadRevision != later.ThreadRevision || page.Events[1].EventID != earlier.EventID {
		t.Fatalf("first occurrence order was lost: %+v", page.Events)
	}
	if page.Events[0].ProjectSequence != 3 || page.Events[1].ProjectSequence != 4 || page.Events[0].Snapshot != nil || page.Events[1].Snapshot == nil || page.Events[1].Snapshot.SourceCursor != 90 || current.DispatchCursor != 7 {
		t.Fatalf("invalid replay cursors or snapshot: %+v, dispatch=%d", page, current.DispatchCursor)
	}

	invalidDuplicate := earlier
	invalidDuplicate.SchemaVersion = 2
	summary.SourceCursor++
	newEvent := earlier
	newEvent.EventID = "clear-on-invalid"
	if _, err = r.CommitWorkbenchForTest(t.Context(), current, summary, []api.ProjectSourceEvent{newEvent, invalidDuplicate}, 8); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("expected invalid replay error, got %v", err)
	}
	afterFailure, page := readBatchedWorkbench(t, r, target, latest.Watermark)
	if afterFailure.Version != current.Version || afterFailure.DispatchCursor != current.DispatchCursor || afterFailure.Snapshot.SourceCursor != 90 || len(page.Events) != 0 || page.Watermark != 4 {
		t.Fatalf("invalid batch changed durable state: %+v, %+v", afterFailure, page)
	}
}

func TestProjectWorkbenchPostgresBatchFailureRollsBackGenerationReset(t *testing.T) {
	r, pool, workspace, user := newPostgresFixture(t, "workbench-batch-reset")
	target := testWorkbenchTarget(workspace, user)
	if err := r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _ := readBatchedWorkbench(t, r, target, 0)
	now := time.Now().UTC()
	summary := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, ObservedAt: now, SourceCursor: 17}
	shared := api.ProjectSourceEvent{SchemaVersion: 1, EventID: "reused-after-generation-change", Type: "thread.created", OccurredAt: now}
	first, err := r.CommitWorkbenchForTest(t.Context(), old, summary, []api.ProjectSourceEvent{shared}, 8)
	if err != nil || first.Watermark != 2 {
		t.Fatalf("first=%+v, err=%v", first, err)
	}
	oldKey := target.Scope.Key
	target.Scope.RuntimeGeneration++
	target.Scope.Key = workspaceagent.DispatchHashForTest([]any{target.ID, target.Scope.RuntimeGeneration})
	if err = r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	current, _ := readBatchedWorkbench(t, r, target, 0)
	summary.Scope, summary.SourceCursor = target.Scope, 1
	unserializable := api.ProjectSourceEvent{SchemaVersion: 1, EventID: "invalid-time", Type: "thread.updated", OccurredAt: time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC)}
	if _, err = r.CommitWorkbenchForTest(t.Context(), current, summary, []api.ProjectSourceEvent{shared, unserializable}, 9); err == nil {
		t.Fatal("invalid event timestamp unexpectedly committed")
	}
	failed, _ := readBatchedWorkbench(t, r, target, 0)
	if failed.Version != current.Version || failed.RetainedAfter != current.RetainedAfter || failed.DispatchCursor != 8 || failed.Snapshot.Scope.Key != oldKey || failed.Snapshot.Watermark != first.Watermark {
		t.Fatalf("generation reset leaked after COPY error: %+v", failed)
	}
	var causes []string
	if err = pool.QueryRow(t.Context(), `SELECT array_agg(cause ORDER BY sequence) FROM workspace_agent_project_workbench_events WHERE scope_id=$1`, target.ID).Scan(&causes); err != nil {
		t.Fatal(err)
	}
	if len(causes) != 2 || causes[0] != oldKey+":"+shared.EventID || !strings.HasPrefix(causes[1], oldKey+":") {
		t.Fatalf("old generation journal changed: %v", causes)
	}
	latest, err := r.CommitWorkbenchForTest(t.Context(), current, summary, []api.ProjectSourceEvent{shared}, 9)
	if err != nil || latest.Watermark != 4 {
		t.Fatalf("new generation retry=%+v, err=%v", latest, err)
	}
	recovered, page := readBatchedWorkbench(t, r, target, 3)
	if recovered.RetainedAfter != first.Watermark || page.ResetRequired || len(page.Events) != 1 || page.Events[0].Snapshot == nil || page.Events[0].ScopeKey != target.Scope.Key {
		t.Fatalf("new generation commit did not restore replay: %+v, %+v", recovered, page)
	}
}

func TestProjectWorkbenchPostgresBatchBoundsLookupsAndRetainsJournal(t *testing.T) {
	r, pool, workspace, user := newPostgresFixture(t, "workbench-batch-bounds")
	target := testWorkbenchTarget(workspace, user)
	if err := r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _ := readBatchedWorkbench(t, r, target, 0)
	tracer := &workbenchBatchTracer{}
	config := pool.Config()
	config.ConnConfig.Tracer = tracer
	traced, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	writer, err := workspaceagent.NewPostgresRepository(traced)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sources := make([]api.ProjectSourceEvent, 1025, 1026)
	for i := range sources {
		sources[i] = api.ProjectSourceEvent{SchemaVersion: 1, EventID: fmt.Sprintf("chunk-%d", i), Type: "thread.updated", OccurredAt: now}
	}
	sources = append(sources, sources[0])
	summary := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, ObservedAt: now, SourceCursor: 1025}
	latest, err := writer.CommitWorkbenchForTest(t.Context(), old, summary, sources, 0)
	if err != nil || latest.Watermark != 1026 {
		t.Fatalf("large batch=%+v, err=%v", latest, err)
	}
	if !slices.Equal(tracer.lookupSizes, []int{1024, 1}) || tracer.copies != 1 {
		t.Fatalf("unexpected PostgreSQL work: lookup sizes=%v, copies=%d", tracer.lookupSizes, tracer.copies)
	}
	var count, minSequence, maxSequence int
	if err = pool.QueryRow(t.Context(), `SELECT count(*),min(sequence),max(sequence) FROM workspace_agent_project_workbench_events WHERE scope_id=$1`, target.ID).Scan(&count, &minSequence, &maxSequence); err != nil {
		t.Fatal(err)
	}
	if count != 1024 || minSequence != 3 || maxSequence != 1026 {
		t.Fatalf("retained journal count/first/last=%d/%d/%d", count, minSequence, maxSequence)
	}
	current, expired := readBatchedWorkbench(t, r, target, 2)
	if current.RetainedAfter != 2 || !expired.ResetRequired {
		t.Fatalf("retention boundary=%+v, %+v", current, expired)
	}
	// 满窗口内重放同一事件，去重后只需一次等值查询且不能追加历史。
	replayed, err := writer.CommitWorkbenchForTest(t.Context(), current, summary, []api.ProjectSourceEvent{sources[1000], sources[1000]}, 0)
	if err != nil || replayed.Watermark != latest.Watermark || tracer.singleLookups != 1 || tracer.copies != 1 || len(tracer.lookupSizes) != 2 {
		t.Fatalf("replayed watermark=%d, trace=%+v, err=%v", replayed.Watermark, tracer, err)
	}
}

func readBatchedWorkbench(t *testing.T, r *workspaceagent.PostgresRepository, target workspaceagent.WorkbenchTarget, after uint64) (workspaceagent.WorkbenchRecord, api.ProjectWorkbenchEvents) {
	t.Helper()
	record, page, err := r.ReadWorkbenchForTest(t.Context(), target, after, 10)
	if err != nil {
		t.Fatal(err)
	}
	return record, page
}

type workbenchBatchTracer struct {
	lookupSizes   []int
	singleLookups int
	copies        int
}

func (t *workbenchBatchTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "cause=ANY(") {
		t.lookupSizes = append(t.lookupSizes, len(data.Args[1].([]string)))
	}
	if strings.Contains(data.SQL, "workspace_agent_project_workbench_events WHERE scope_id=$1 AND cause=$2") {
		t.singleLookups++
	}
	return ctx
}

func (*workbenchBatchTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (t *workbenchBatchTracer) TraceCopyFromStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceCopyFromStartData) context.Context {
	t.copies++
	return ctx
}

func (*workbenchBatchTracer) TraceCopyFromEnd(context.Context, *pgx.Conn, pgx.TraceCopyFromEndData) {}
