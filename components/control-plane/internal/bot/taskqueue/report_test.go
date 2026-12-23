package taskqueue

import (
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
)

// 材料与报告版本分别演进；最新 Work 材料不能覆盖旧报告采用的固定材料。
func TestChatWorkLatestReportAndMaterialsStayReadable(t *testing.T) {
	f := newQueueFixture(t)
	id := f.work(t, "report", "owner", "方案比较", time.Now())
	f.exec(t, `INSERT INTO fusion_work_material_versions(root_id,revision,input_id,summary) VALUES($1,1,'old','{"inputId":"old","state":"ready","total":1,"ready":1,"revision":1,"sources":[]}'),($1,2,'new','{"inputId":"new","state":"ready","total":2,"ready":2,"revision":2,"sources":[]}')`, id)
	f.exec(t, `INSERT INTO fusion_work_reports(id,root_id,version,command_id,request_digest,requirement_revision,title,summary,body_key,body_digest,scope,connection,state,document_url,materials) VALUES('report1',$1,1,'cmd1','digest1',1,'报告一','旧结论','body1','digest1','{}','{}','generated','','{"inputId":"old","state":"ready","total":1,"ready":1,"sources":[]}'),('report2',$1,2,'cmd2','digest2',1,'报告二','新结论','body2','digest2','{}','{}','document_created','https://example.com/report2','{"inputId":"old","state":"ready","total":1,"ready":1,"sources":[]}')`, id)
	f.exec(t, `INSERT INTO fusion_work_intakes(execution_id,invocation_id,root_id,owner_id,workspace_id,conversation_id,scope,phase) VALUES('exec','invoke',$1,'owner','ws','conv','{}','reviewing')`, id)
	q := nativereport.ListQuery{WorkspaceID: "ws", Page: 1, Size: 20}
	p, err := f.reports.List(t.Context(), "owner", q)
	if err != nil || p.Total != 1 || p.Works[0].ID != id {
		t.Fatalf("work list: %+v %v", p, err)
	}
	if queue := f.list(t, Query{WorkspaceID: "ws", Page: 1, Size: 20}); queue.Total != 0 {
		t.Fatalf("chat Work appeared in queue: %+v", queue)
	}
	w := p.Works[0]
	if w.Phase != "reviewing" || w.Materials == nil || w.Materials.InputID != "new" || w.Materials.Total != 2 || w.Report == nil || w.Report.ID != "report2" || w.Report.Number != 2 || w.Report.URL != "https://example.com/report2" || w.Report.Materials == nil || w.Report.Materials.InputID != "old" || w.Report.Materials.Total != 1 {
		t.Fatalf("wrong Work/report projection: %+v", w)
	}
	// 出错的报告/材料不能只抹掉附加信息后返回成功。
	f.exec(t, `UPDATE fusion_work_material_versions SET summary='[]' WHERE root_id=$1 AND revision=2`, id)
	if _, err := f.reports.List(t.Context(), "owner", q); err == nil {
		t.Fatalf("corrupt materials were accepted: %v", err)
	}
}

func TestQueueCorruptTaskProjectionDoesNotReturnPartialPage(t *testing.T) {
	f := newQueueFixture(t)
	at := time.Now()
	f.work(t, "valid", "owner", "有效 Work", at)
	f.task(t, "corrupt", "损坏 Task", at, nil)
	f.exec(t, `UPDATE task_orchestration_records SET payload=payload || '{"unknownField":true}'::jsonb WHERE task_id='corrupt'`)
	p, err := f.store.List(t.Context(), "owner", Query{WorkspaceID: "ws", Page: 1, Size: 20})
	if err == nil || p.Items != nil || p.Total != 0 {
		t.Fatalf("corrupt task became partial success: %+v %v", p, err)
	}
}
