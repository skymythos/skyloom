package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestWorkCardKeepsChatWorkInConversation(t *testing.T) {
	t.Parallel()
	text := workCardText(nativereport.Work{
		ID: "chat-work", Title: "聊天调研", State: "completed", RequirementRevision: 1,
		Report: &nativereport.Version{Number: 1, RequirementRevision: 1, State: "queued"},
	}, "发起人")
	if strings.Contains(text, "任务列表") || !strings.Contains(text, "原对话") {
		t.Fatal("聊天 Work 不能引导到正式 Task 列表", text)
	}
}

func TestWorkCardKeepsOneMessageAcrossReportAndExecutionStates(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	r := f.reports
	if err := r.store.Title(t.Context(), f.root.ID, "群讨论调研"); err != nil {
		t.Fatal(err)
	}
	if err := r.projectCard(f.context(), f.owner, f.root); err != nil {
		t.Fatal(err)
	}
	card := loadTestWorkCard(t, f)
	if card.Revision != 1 {
		t.Fatal(card)
	}
	if err := r.projectCard(f.context(), f.owner, f.root); err != nil {
		t.Fatal(err)
	}
	if again := loadTestWorkCard(t, f); again != card {
		t.Fatal("identical poll queued another card", again)
	}
	finishTestCard(t, f, card)
	if _, err := r.store.Pool.Exec(t.Context(), `UPDATE collaboration_roots SET state='completed',terminal_at=now() WHERE id=$1`, f.root.ID); err != nil {
		t.Fatal(err)
	}
	root, err := r.auto.repo.GetRoot(t.Context(), f.root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.projectCard(f.context(), f.owner, root); err != nil {
		t.Fatal(err)
	}
	next := loadTestWorkCard(t, f)
	if next.MessageID != card.MessageID || next.Revision != 2 || next.Seq <= card.Seq {
		t.Fatal(next)
	}
	finishTestCard(t, f, next)
	if _, err = r.store.Pool.Exec(t.Context(), `UPDATE collaboration_roots SET state='cancelled',terminal_at=now() WHERE id=$1`, f.root.ID); err != nil {
		t.Fatal(err)
	}
	if err = r.reconcileCards(f.context()); err != nil {
		t.Fatal(err)
	}
	last := loadTestWorkCard(t, f)
	if last.MessageID != card.MessageID || last.Revision != 3 {
		t.Fatal(last)
	}
}

func (f *reportIntegration) context() context.Context {
	return identity.WithPrincipal(context.Background(), f.owner)
}

func loadTestWorkCard(t *testing.T, f *reportIntegration) workCard {
	t.Helper()
	var c workCard
	err := f.reports.store.Pool.QueryRow(t.Context(), `SELECT message_id,revision,seq,body_digest,topic_id FROM fusion_work_cards WHERE root_id=$1`, f.root.ID).Scan(&c.MessageID, &c.Revision, &c.Seq, &c.Digest, &c.TopicID)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func finishTestCard(t *testing.T, f *reportIntegration, c workCard) {
	t.Helper()
	d, err := f.reports.groups.ClaimDelivery(t.Context(), f.owner, f.root.Audience.ID, c.Seq, c.TopicID)
	if err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"provider_message_id":"actual-work-card"}`)
	if err = f.reports.groups.SaveDeliveryCheckpoint(t.Context(), d.GroupChatID, d.Seq, d.Token, raw, "actual-work-card", d.TopicID); err != nil {
		t.Fatal(err)
	}
	if err = f.reports.groups.CompleteDelivery(t.Context(), d.GroupChatID, d.Seq, d.Token, d.TopicID); err != nil {
		t.Fatal(err)
	}
}

func TestWorkCardUnknownDoesNotCreateAnotherMessage(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	r := f.reports
	if err := r.store.Title(t.Context(), f.root.ID, "调研"); err != nil {
		t.Fatal(err)
	}
	if err := r.projectCard(f.context(), f.owner, f.root); err != nil {
		t.Fatal(err)
	}
	c := loadTestWorkCard(t, f)
	if _, err := r.groups.ClaimDelivery(t.Context(), f.owner, f.root.Audience.ID, c.Seq, c.TopicID); err != nil {
		t.Fatal(err)
	}
	root := f.root
	root.State = collaborationrun.RootPaused
	if _, err := r.store.Pool.Exec(t.Context(), `UPDATE collaboration_roots SET state='paused' WHERE id=$1`, root.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.projectCard(f.context(), f.owner, root); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	if after := loadTestWorkCard(t, f); after != c {
		t.Fatal("unknown delivery was recreated", after)
	}
	f.allowed.Store(false)
	if err := r.projectCard(f.context(), f.owner, root); err == nil {
		t.Fatal("revoked invoker updated public card")
	}
}

func TestWorkCardOnlyShowsNativeLinksAfterPermissionVerification(t *testing.T) {
	t.Parallel()
	w := nativereport.Work{ID: "work", Title: "报告", State: "completed", RequirementRevision: 2, Report: &nativereport.Version{Number: 1, RequirementRevision: 1, State: "document_created", Summary: "关键结论", URL: "https://team.larksuite.com/docx/secret"}}
	if text := workCardText(w, "发起人"); strings.Contains(text, w.Report.URL) || !strings.Contains(text, "需求 v1") || !strings.Contains(text, "已完成") {
		t.Fatal(text)
	}
	w.Report.State = "queued"
	w.Report.DeliveryState = "unknown"
	if text := workCardText(w, "发起人"); !strings.Contains(text, w.Report.URL) || strings.Contains(text, "已发布到群") {
		t.Fatal(text)
	}
	w.Report.DeliveryState = "delivered"
	if text := workCardText(w, "发起人"); !strings.Contains(text, "已发布到群") || !strings.Contains(text, "无需绑定 SkyMythos") {
		t.Fatal(text)
	}
	for _, state := range []string{"generated", "creating_unknown", "document_created"} {
		w.Report.State = state
		w.Report.DeliveryState = ""
		if text := workCardText(w, "发起人"); strings.Contains(text, w.Report.URL) || strings.Contains(text, "已发布到群") {
			t.Fatal(text)
		}
	}
	w.Report.State = "queued"
	w.Report.DeliveryState = "failed"
	if text := workCardText(w, "发起人"); !strings.Contains(text, "群发送失败") {
		t.Fatal(text)
	}
	if len([]rune(publicReportSummary(strings.Repeat("长", 1000)))) > 601 {
		t.Fatal("summary exceeded native card capacity")
	}
}

func TestWorkCardReconciliationStopsOnRevocationAndCancelledContext(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	if err := f.reports.store.Title(t.Context(), f.root.ID, "调研"); err != nil {
		t.Fatal(err)
	}
	f.allowed.Store(false)
	f.reports.reconcileCardsBounded(f.context())
	var count int
	if err := f.reports.store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_work_cards`).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	ctx, cancel := context.WithCancel(f.context())
	cancel()
	if err := f.reports.projectCard(ctx, f.owner, f.root); err == nil {
		t.Fatal("cancelled context queued side effect")
	}
	f.reports.reconcileCardsBounded(ctx)
	direct := f.root
	direct.Audience.Kind = "direct"
	if err := f.reports.projectCard(f.context(), f.owner, direct); err != nil {
		t.Fatal("direct work created a group card", err)
	}
}
