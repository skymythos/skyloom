package application

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestReportTextChecksCompleteBodyAndMessageLimit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	bodies := groupIMDiskBodies(t.TempDir())
	r := workReports{bodies: bodies}
	body := []byte("# 报告\n完整正文")
	_, err := bodies.Put(ctx, "report", body, "text/markdown")
	if err != nil {
		t.Fatal(err)
	}
	v := nativereport.Version{Title: "标题", Number: 1, BodyKey: "report", Digest: gc.Digest(body)}
	text, err := r.reportText(ctx, v)
	if err != nil || text != "标题 · 报告 v1\n\n"+string(body) {
		t.Fatalf("text=%q error=%v", text, err)
	}
	v.Digest = "wrong"
	if _, err = r.reportText(ctx, v); !errors.Is(err, nativereport.ErrConflict) {
		t.Fatalf("digest error=%v", err)
	}
	body = []byte(strings.Repeat("界", 3000))
	_, err = bodies.Put(ctx, "report", body, "text/markdown")
	if err != nil {
		t.Fatal(err)
	}
	v.Digest = gc.Digest(body)
	if _, err = r.reportText(ctx, v); !errors.Is(err, nativereport.ErrMessageSize) {
		t.Fatalf("size error=%v", err)
	}
}

// 真实工具入口固定版本并将完整正文排入原渠道；重放和撤销分别验证幂等与授权。
func TestWorkReportTextProviders(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"slack", "wecom", "dingtalk"} {
		t.Run(provider, func(t *testing.T) {
			f := newReportIntegration(t, provider)
			ctx := identity.WithPrincipal(t.Context(), f.owner)
			tools, err := f.bridge.ResolveWorkTools(ctx, f.owner, "workspace", "conv", "turn")
			if err != nil {
				t.Fatal(err)
			}
			oversized, _ := json.Marshal(map[string]string{"commandId": "large", "title": "报告", "summary": "摘要", "markdown": strings.Repeat("x", 4501)})
			call := agentruntime.RuntimeToolCall{Name: "skymythos_work_report__v1", WorkspaceID: "workspace", TurnID: "turn", Arguments: oversized}
			raw, err := tools[7].Execute(ctx, call)
			if err != nil || !strings.Contains(string(raw), "report.message_payload_too_large") {
				t.Fatalf("oversized report=%s error=%v", raw, err)
			}
			var count int
			if err = f.reports.store.Pool.QueryRow(ctx, `SELECT count(*) FROM fusion_work_reports`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("oversized report created %d versions: %v", count, err)
			}
			call.Arguments = json.RawMessage(`{"commandId":"fixed","title":"报告","summary":"摘要","markdown":"# 完整报告\n正文"}`)
			raw, err = tools[7].Execute(ctx, call)
			if err != nil {
				t.Fatal(err)
			}
			var v nativereport.Version
			if json.Unmarshal(raw, &v) != nil || v.State != "queued" || v.URL != "" || f.nativeCreates.Load() != 0 {
				t.Fatalf("report=%s", raw)
			}
			stored, err := f.reports.store.Get(ctx, v.ID)
			if err != nil || stored.DeliveryState != "pending" {
				t.Fatalf("stored=%+v error=%v", stored, err)
			}
			var messageID, route string
			var revision int64
			err = f.reports.store.Pool.QueryRow(ctx, `SELECT e.message_id,e.revision,o.provider FROM fusion_group_events e JOIN fusion_group_outbox o ON o.topic_id=e.topic_id AND o.seq=e.seq WHERE e.topic_id=$1 AND e.seq=$2`, stored.Scope.TopicID, stored.DeliverySeq).Scan(&messageID, &revision, &route)
			if err != nil {
				t.Fatal(err)
			}
			event, err := f.reports.groups.MessageRevision(ctx, f.owner, stored.Scope.GroupID, stored.Scope.TopicID, messageID, revision)
			if err != nil || route != provider || !strings.Contains(event.Text, "# 完整报告\n正文") {
				t.Fatalf("route=%s event=%+v error=%v", route, event, err)
			}
			if _, err = tools[7].Execute(ctx, call); err != nil {
				t.Fatal(err)
			}
			f.allowed.Store(false)
			ref, _ := json.Marshal(map[string]string{"reportId": v.ID})
			if _, err = f.bridge.executeReportTool(ctx, f.owner, "workspace", "conv", "turn", agentruntime.RuntimeToolCall{Name: "skymythos_work_report_retry__v1", Arguments: ref}); err == nil {
				t.Fatal("revoked source accepted")
			}
		})
	}
}
