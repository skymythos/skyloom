package taskqueue

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOverviewCommitFailureDoesNotReturnSuccessfulFacts(t *testing.T) {
	f := newQueueFixture(t)
	q := overviewQuery()
	f.task(t, "task", "任务", q.From.Add(time.Hour), nil)
	config := f.store.Pool.Config()
	tracer := &commitRejectTracer{}
	config.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	p, err := (Store{Pool: pool}).ReadOverview(t.Context(), "owner", q)
	if err == nil || p.Items != nil || p.Total != 0 || !tracer.rejected.Load() || !tracer.readOnly.Load() {
		t.Fatalf("partial commit result: %+v %v", p, err)
	}
}

type overviewUpdateTracer struct {
	once   atomic.Bool
	update func()
}

func (t *overviewUpdateTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "FROM cohort ORDER BY") && t.once.CompareAndSwap(false, true) {
		t.update()
	}
	return ctx
}
func (*overviewUpdateTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestOverviewCountPageAndSourceSnapshotCannotMixRevisions(t *testing.T) {
	f := newQueueFixture(t)
	q := overviewQuery()
	f.task(t, "task", "任务", q.From.Add(time.Hour), nil)
	raw, err := json.Marshal(taskSnapshot("task", "completed", 1))
	if err != nil {
		t.Fatal(err)
	}
	tracer := &overviewUpdateTracer{update: func() {
		f.exec(t, `UPDATE task_orchestration_records SET payload=jsonb_set(payload,'{finalSnapshot}',$1::jsonb) WHERE task_id='task'`, raw)
	}}
	config := f.store.Pool.Config()
	config.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	p, err := (Store{Pool: pool}).ReadOverview(t.Context(), "owner", q)
	if err != nil || !tracer.once.Load() || p.Succeeded != 0 || p.Counts["running"] != 1 || len(p.Items) != 1 || p.Items[0].Status != "running" || p.Items[0].Task.Status != "running" {
		t.Fatalf("mixed snapshot: %+v %v", p, err)
	}
	later, err := f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || later.Succeeded != 1 {
		t.Fatalf("new snapshot did not observe update: %+v %v", later, err)
	}
}
