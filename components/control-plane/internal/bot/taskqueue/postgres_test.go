package taskqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// 聊天 Work 混在同一数据库中时，分页仍只按正式 Task 排序和计数。
func TestQueueGlobalPaginationAndStableTies(t *testing.T) {
	f := newQueueFixture(t)
	at := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	for i, id := range []string{"t1", "t2", "t3", "t4", "t5"} {
		f.task(t, id, "正式任务", at.Add(time.Duration(i)*time.Second), nil)
	}
	f.work(t, "interleaved", "owner", "聊天调研", at.Add(10*time.Second))
	q := Query{WorkspaceID: "ws", Size: 2, Page: 1}
	assertIDs(t, f.list(t, q), 5, "t5", "t4")
	q.Page = 2
	assertIDs(t, f.list(t, q), 5, "t3", "t2")
	q.Page = 3
	p := f.list(t, q)
	assertIDs(t, p, 5, "t1")
	if p.Items[0].Source != "task" || p.Items[0].Task == nil {
		t.Fatalf("missing Task projection: %+v", p.Items[0])
	}
	q.Page = 4
	assertIDs(t, f.list(t, q), 5)
	f.exec(t, `UPDATE task_orchestration_records SET created_at=$1`, at)
	q.Page, q.Size = 1, 20
	assertIDs(t, f.list(t, q), 5, "t5", "t4", "t3", "t2", "t1")
}

func TestQueuePreservesWorkspaceTaskVisibility(t *testing.T) {
	f := newQueueFixture(t)
	at := time.Now()
	f.task(t, "workspace-task", "shared task", at, nil)
	f.work(t, "own", "owner", "my work", at)
	f.work(t, "other", "another", "private work", at)
	q := Query{WorkspaceID: "ws", Page: 1, Size: 20}
	assertIDs(t, f.list(t, q), 1, "workspace-task")
	other, err := f.store.List(t.Context(), "third", q)
	if err != nil {
		t.Fatal(err)
	}
	assertIDs(t, other, 1, "workspace-task")
	q.WorkspaceID = "other-workspace"
	assertIDs(t, f.list(t, q), 0)
}

func TestQueueLiteralSearchAndStates(t *testing.T) {
	f := newQueueFixture(t)
	at := time.Now()
	f.task(t, "task-literal", "Rate 100%_Match", at, nil)
	f.work(t, "literal", "owner", "Work only 100%_Match", at)
	q := Query{WorkspaceID: "ws", Page: 1, Size: 20, Query: "100%_MATCH"}
	assertIDs(t, f.list(t, q), 1, "task-literal")
	q.Query = "Work only"
	assertIDs(t, f.list(t, q), 0)
	q.Query = strings.ToUpper("task-literal")
	assertIDs(t, f.list(t, q), 1, "task-literal")
	q.Query, q.Status = "", "running"
	assertIDs(t, f.list(t, q), 1, "task-literal")
}

func TestQueueTaskGenerationFencesAndPrivateReceipt(t *testing.T) {
	f := newQueueFixture(t)
	at := time.Now()
	f.task(t, "lost", "lost", at, map[string]any{"lost": true, "listSnapshot": taskSnapshot("lost", "running", 1)})
	f.task(t, "terminal", "terminal", at, map[string]any{"finalSnapshot": taskSnapshot("terminal", "completed", 1)})
	f.task(t, "new-runtime", "new runtime", at, map[string]any{"runtimeGeneration": 2, "finalSnapshot": taskSnapshot("new-runtime", "completed", 1)})
	f.task(t, "creating", "creating", at, map[string]any{"creation": map[string]any{"status": "running"}})
	f.task(t, "paused", "paused", at, map[string]any{"listSnapshot": taskSnapshot("paused", "paused", 1)})
	for _, tc := range []struct{ status, id string }{{"failed", "lost"}, {"completed", "terminal"}, {"running", "new-runtime"}, {"creating", "creating"}, {"paused", "paused"}} {
		q := Query{WorkspaceID: "ws", Page: 1, Size: 20, Status: tc.status}
		p := f.list(t, q)
		assertIDs(t, p, 1, tc.id)
		if string(p.Items[0].Task.Status) != tc.status || p.Items[0].Task.MemoryContribution != nil {
			t.Fatalf("state/receipt mismatch: %+v", p.Items[0])
		}
	}
}

func TestQueueInvalidAndDependencyFailureReturnNoPartialPage(t *testing.T) {
	f := newQueueFixture(t)
	q := Query{WorkspaceID: "ws", Page: 1, Size: 20}
	for _, invalid := range []Query{{}, {WorkspaceID: "ws", Page: 0, Size: 20}, {WorkspaceID: "ws", Page: 1, Size: 101}, {WorkspaceID: "ws", Page: 1, Size: 20, Status: "active"}, {WorkspaceID: "ws", Page: int(^uint(0) >> 1), Size: 100}} {
		if _, err := f.store.List(t.Context(), "owner", invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid query accepted: %+v %v", invalid, err)
		}
	}
	if _, err := f.store.List(t.Context(), " ", q); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if p, err := (Store{}).List(t.Context(), "owner", q); err == nil || p.Items != nil || p.Total != 0 {
		t.Fatalf("nil pool: %+v %v", p, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p, err := f.store.List(ctx, "owner", q); err == nil || p.Items != nil || p.Total != 0 {
		t.Fatalf("cancel: %+v %v", p, err)
	}
	f.task(t, "good", "valid", time.Now(), nil)
	f.exec(t, `UPDATE task_orchestration_records SET payload=payload || '{"unknownField":true}'::jsonb WHERE task_id='good'`)
	if p, err := f.store.List(t.Context(), "owner", q); err == nil || p.Items != nil || p.Total != 0 {
		t.Fatalf("projection failure became partial success: %+v %v", p, err)
	}
	f.exec(t, `DROP TABLE task_orchestration_records CASCADE`)
	if p, err := f.store.List(t.Context(), "owner", q); err == nil || p.Items != nil || p.Total != 0 {
		t.Fatalf("count failure became empty success: %+v %v", p, err)
	}
}
