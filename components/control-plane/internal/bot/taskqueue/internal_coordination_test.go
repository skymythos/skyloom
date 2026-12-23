package taskqueue

import (
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
)

// 显式登记的聊天 Work 和内部 Root 都不进入正式 Task 的分页或统计。
func TestQueueAndOverviewExcludeChatWorkAndInternalRoots(t *testing.T) {
	f := newQueueFixture(t)
	q := overviewQuery()
	at := q.From.Add(time.Hour)
	internal := f.coordinationRoot(t, "thread-admission", "owner", at.Add(5*time.Minute))
	active := f.work(t, "active", "owner", "聊天进行中", at.Add(4*time.Minute))
	completed := f.work(t, "completed", "owner", "聊天已完成", at.Add(3*time.Minute))
	failed := f.work(t, "failed", "owner", "聊天已失败", at.Add(2*time.Minute))
	f.exec(t, `UPDATE collaboration_roots SET state='completed',terminal_at=now() WHERE id=$1`, completed)
	f.exec(t, `UPDATE collaboration_roots SET state='failed',terminal_at=now() WHERE id=$1`, failed)
	f.exec(t, `INSERT INTO fusion_work_material_versions(root_id,revision,input_id,summary) VALUES($1,1,'chat-input','{"inputId":"chat-input","state":"ready","total":1,"ready":1,"revision":1,"sources":[]}')`, completed)
	f.exec(t, `INSERT INTO fusion_work_reports(id,root_id,version,command_id,request_digest,requirement_revision,title,summary,body_key,body_digest,scope,connection,state) VALUES('chat-report',$1,1,'chat-command','digest',1,'聊天报告','结论','body','digest','{}','{}','generated')`, completed)
	f.task(t, "t3", "正式任务三", at.Add(time.Minute), map[string]any{"finalSnapshot": taskSnapshot("t3", "completed", 1)})
	f.task(t, "t2", "正式任务二", at, nil)
	f.task(t, "t1", "正式任务一", at.Add(-time.Minute), map[string]any{"finalSnapshot": taskSnapshot("t1", "failed", 1)})
	list := Query{WorkspaceID: "ws", Page: 1, Size: 2}
	assertIDs(t, f.list(t, list), 3, "t3", "t2")
	list.Page = 2
	assertIDs(t, f.list(t, list), 3, "t1")
	list.Page, list.Query = 1, "聊天"
	assertIDs(t, f.list(t, list), 0)
	list.Query = internal
	assertIDs(t, f.list(t, list), 0)
	q.Size = 2
	page, err := f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || page.Total != 3 || len(page.Items) != 2 || page.Succeeded != 1 || page.Failed != 1 || page.Counts["running"] != 1 || page.Coverage != "task_only" {
		t.Fatalf("overview included chat Work: %+v %v", page, err)
	}
	total := 0
	for _, bucket := range page.Buckets {
		total += bucket.Total
	}
	if total != 3 {
		t.Fatalf("bucket total=%d, want 3", total)
	}
	q.Page = 2
	next, err := f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || next.Total != 3 || len(next.Items) != 1 || next.Items[0].ID != "t1" {
		t.Fatalf("second overview page: %+v %v", next, err)
	}
	q.Page, q.Query.Query = 1, "聊天"
	empty, err := f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || empty.Total != 0 {
		t.Fatalf("chat search: %+v %v", empty, err)
	}
	works, err := f.reports.List(t.Context(), "owner", nativereport.ListQuery{WorkspaceID: "ws", Page: 1, Size: 10})
	if err != nil || works.Total != 3 || works.Works[0].ID != active || works.Works[0].Report != nil {
		t.Fatalf("chat work without report changed: %+v %v", works, err)
	}
	withReport := works.Works[1]
	if withReport.ID != completed || withReport.Report == nil || withReport.Report.ID != "chat-report" || withReport.Materials == nil || withReport.Materials.InputID != "chat-input" {
		t.Fatalf("chat work report or materials changed: %+v", withReport)
	}
	var count int
	if err = f.store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM collaboration_roots WHERE id=ANY($1::text[])`, []string{internal, active, completed, failed}).Scan(&count); err != nil || count != 4 {
		t.Fatalf("execution roots changed: count=%d err=%v", count, err)
	}
}
