package taskqueue

import (
	"errors"
	"testing"
	"time"
)

func overviewQuery() OverviewQuery {
	return OverviewQuery{Query: Query{WorkspaceID: "ws", Page: 1, Size: 2}, From: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
}

// 同一逻辑 Task 的历史尝试只更新投影，不能把累计重试数当作业务任务数。
func TestOverviewCountsWholeCohortNotCurrentPageOrRetries(t *testing.T) {
	f := newQueueFixture(t)
	q := overviewQuery()
	at := q.From.Add(time.Hour)
	f.task(t, "success", "成功", at, map[string]any{"finalSnapshot": taskSnapshot("success", "completed", 1)})
	f.task(t, "failed", "失败", at, map[string]any{"finalSnapshot": taskSnapshot("failed", "failed", 1)})
	f.task(t, "canceled", "取消", at, map[string]any{"finalSnapshot": taskSnapshot("canceled", "canceled", 1)})
	f.task(t, "active", "运行", at, nil)
	f.task(t, "internal", "不重复算内部执行", at, map[string]any{"request": map[string]any{"title": "内部 serverless 执行", "runtimeClass": "serverless"}})
	f.task(t, "before", "窗外", q.From.Add(-time.Second), nil)
	f.work(t, "private", "other", "私人", at)
	p, err := f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || p.Total != 4 || len(p.Items) != 2 || p.Succeeded != 1 || p.Failed != 1 || p.SuccessRate == nil || *p.SuccessRate != 0.5 {
		t.Fatalf("overview=%+v err=%v", p, err)
	}
	if p.AcceptedDeliveries != nil || p.HumanIntervention != nil || p.Counts["canceled"] != 1 || p.AsOf.IsZero() {
		t.Fatalf("unknown facts or excluded states were fabricated: %+v", p)
	}
	f.exec(t, `UPDATE task_orchestration_records SET payload=jsonb_set(payload,'{finalSnapshot,executionGeneration}','2'),active_execution_generation=2 WHERE task_id='success'`)
	q.Page = 2
	p, err = f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || p.Total != 4 || p.Succeeded != 1 || *p.SuccessRate != 0.5 {
		t.Fatalf("retry changed logical counts: %+v %v", p, err)
	}
}

func TestOverviewFiltersUseSameScopeAsCounts(t *testing.T) {
	f := newQueueFixture(t)
	q := overviewQuery()
	at := q.From.Add(time.Hour)
	f.work(t, "own", "owner", "100%_聊天", at)
	f.task(t, "task", "100%_实现", at, map[string]any{"request": map[string]any{"title": "100%_实现", "projectId": "project-a"}})
	q.ProjectID, q.Query.Query = "project-a", "100%_"
	p, err := f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || p.Total != 1 || p.Items[0].ID != "task" || p.Items[0].ProjectID != "project-a" || p.SuccessRate != nil || p.Coverage != "task_only" {
		t.Fatalf("scope mismatch: %+v %v", p, err)
	}
	q.ProjectID = "another"
	p, err = f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || p.Total != 0 || p.Items == nil || p.SuccessRate != nil {
		t.Fatalf("empty scope: %+v %v", p, err)
	}
	q = overviewQuery()
	p, err = f.store.ReadOverview(t.Context(), "other", q)
	if err != nil || p.Total != 1 || p.Items[0].Source != "task" {
		t.Fatalf("workspace Task visibility changed: %+v %v", p, err)
	}
}

func TestOverviewRejectsInvalidQueriesBeforeStorage(t *testing.T) {
	q := overviewQuery()
	for _, invalid := range []OverviewQuery{{}, {Query: q.Query, From: q.To, To: q.From}, {Query: q.Query, From: q.From, To: q.From.Add(367 * 24 * time.Hour)}} {
		if invalid.Valid() {
			t.Fatalf("accepted invalid query: %+v", invalid)
		}
		if _, err := (Store{}).ReadOverview(t.Context(), "owner", invalid); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if !q.Valid() {
		t.Fatal("valid query rejected")
	}
}
