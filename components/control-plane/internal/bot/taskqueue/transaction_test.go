package taskqueue

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type commitRejectTracer struct {
	readOnly atomic.Bool
	rejected atomic.Bool
}

func (t *commitRejectTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	sql := strings.ToLower(data.SQL)
	if strings.HasPrefix(sql, "begin") && strings.Contains(sql, "repeatable read") && strings.Contains(sql, "read only") {
		t.readOnly.Store(true)
	}
	if sql == "commit" {
		t.rejected.Store(true)
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		return canceled
	}
	return ctx
}
func (*commitRejectTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// 提交被取消时，即使计数、分页和 Task 投影成功，也不能交付一页貌似成功的数据。
func TestQueueCommitFailureReturnsNoPage(t *testing.T) {
	f := newQueueFixture(t)
	f.task(t, "task", "可读 Task", time.Now(), nil)
	f.work(t, "work", "owner", "可读 Work", time.Now())
	config := f.store.Pool.Config()
	tracer := &commitRejectTracer{}
	config.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	page, err := (Store{Pool: pool}).List(t.Context(), "owner", Query{WorkspaceID: "ws", Page: 1, Size: 20})
	if err == nil || page.Items != nil || page.Total != 0 || !tracer.rejected.Load() || !tracer.readOnly.Load() {
		t.Fatalf("commit failure returned partial page: %+v %v rejected=%v readonly=%v", page, err, tracer.rejected.Load(), tracer.readOnly.Load())
	}
}

type afterCountTracer struct {
	update func()
	once   atomic.Bool
}

func (t *afterCountTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	// COUNT 已建立快照；更新发生在下一次页查询发送前。
	if strings.Contains(data.SQL, "SELECT source,id,title,status,created_at FROM filtered") && t.once.CompareAndSwap(false, true) {
		t.update()
	}
	return ctx
}
func (*afterCountTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// 计数与投影之间发生写入，当前页仍使用旧快照；下一请求才能看见新版本。
func TestQueueCountPageAndProjectionShareOneSnapshot(t *testing.T) {
	f := newQueueFixture(t)
	id := "snapshot"
	f.task(t, id, "原始目标", time.Now(), nil)
	tracer := &afterCountTracer{update: func() {
		f.exec(t, `UPDATE task_orchestration_records SET payload=jsonb_set(payload,'{request,title}', '"新目标"') WHERE task_id=$1`, id)
	}}
	config := f.store.Pool.Config()
	config.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	q := Query{WorkspaceID: "ws", Page: 1, Size: 20, Query: "原始目标"}
	page, err := (Store{Pool: pool}).List(t.Context(), "owner", q)
	if err != nil {
		t.Fatal(err)
	}
	assertIDs(t, page, 1, id)
	if !tracer.once.Load() || page.Items[0].Title != "原始目标" || page.Items[0].Task.Title != "原始目标" {
		t.Fatalf("mixed snapshot: %+v", page)
	}
	assertIDs(t, f.list(t, q), 0)
}
