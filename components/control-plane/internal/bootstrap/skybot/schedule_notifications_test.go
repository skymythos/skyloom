package skybot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type stubScheduleChannelConfig struct {
	config imgateway.ChannelConfig
	err    error
}

func (s *stubScheduleChannelConfig) ResolveChannel(context.Context) (imgateway.ChannelConfig, error) {
	return s.config, s.err
}

type capturedScheduleCard struct {
	domain, appID, appSecret, openID, cardJSON, uuid string
}

func larkScheduleNotifyFixture(t *testing.T) (*larkScheduleRunNotifier, *stubScheduleChannelConfig, iam.Principal, *[]capturedScheduleCard) {
	t.Helper()
	repo := identitytest.NewMemoryRepository()
	idSvc := iam.NewService(repo)
	u, err := idSvc.Bootstrap(t.Context(), iam.BootstrapInput{
		Email: "owner@example.com", DisplayName: "Owner", Password: "correct horse battery staple",
		OrganizationName: "Acme", OrganizationSlug: "acme",
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := idSvc.ResolveActivePrincipal(t.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &stubScheduleChannelConfig{
		config: imgateway.ChannelConfig{
			OrganizationID: iam.DefaultOrganizationID, Provider: "feishu", TenantID: "tenant-1",
			AppID: "cli_app", AppSecret: "sec_app", Domain: "https://open.feishu.cn", Enabled: true,
		},
	}
	link := iam.IdentityLink{
		OrganizationID: cfg.config.OrganizationID, ConnectionID: cfg.config.OrganizationID + ":feishu",
		Provider: "feishu", ExternalTenantID: "tenant-1", Issuer: cfg.config.Domain,
		Subject: "ou_owner_open_1", UserID: u.ID, Status: "active", CreatedAt: time.Now(),
	}
	if err := repo.CreateIdentityLink(t.Context(), link); err != nil {
		t.Fatal(err)
	}
	var sent []capturedScheduleCard
	notifier := &larkScheduleRunNotifier{
		source:      cfg,
		identity:    idSvc,
		consoleBase: func(context.Context) (string, error) { return "https://harness.dev.skymythos.ai/", nil },
		sendCard: func(_ context.Context, domain, appID, appSecret, openID, cardJSON, uuid string) error {
			sent = append(sent, capturedScheduleCard{domain, appID, appSecret, openID, cardJSON, uuid})
			return nil
		},
	}
	return notifier, cfg, p, &sent
}

func TestLarkScheduleRunNotifierSendsFindingAndFailureCards(t *testing.T) {
	t.Parallel()
	notifier, _, p, sent := larkScheduleNotifyFixture(t)
	wsID := p.Memberships[0].WorkspaceID
	sched := workspaceagent.SkybotSchedule{
		ID: "sched-1", UserID: p.SubjectID, WorkspaceID: wsID, Name: "线上日报", Timezone: "Asia/Shanghai",
	}
	scheduledFor := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)

	err := notifier.NotifyScheduleRun(t.Context(), workspaceagent.SkybotScheduleRunNotification{
		Schedule: sched,
		Run: workspaceagent.SkybotScheduleRun{
			ID: "run-finding-1", ScheduleID: sched.ID, UserID: p.SubjectID, WorkspaceID: wsID,
			ConversationID: "conv-run-1", ScheduledFor: scheduledFor,
			Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeFinding,
			InboxTitle: "发现异常告警", InboxSummary: "请检查 <at id=all> 的报错日志",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 {
		t.Fatalf("sent count = %d, want 1", len(*sent))
	}
	first := (*sent)[0]
	if first.openID != "ou_owner_open_1" || first.uuid != imgateway.MessageUUID("skybot-schedule-run:run-finding-1") {
		t.Fatalf("unexpected recipient/uuid: %+v", first)
	}
	if strings.Contains(first.cardJSON, "<at") || strings.Contains(first.cardJSON, `\u003cat`) {
		t.Fatalf("raw mention tag must not appear in card JSON: %s", first.cardJSON)
	}
	var card map[string]any
	if err := json.Unmarshal([]byte(first.cardJSON), &card); err != nil {
		t.Fatal(err)
	}
	header := card["header"].(map[string]any)
	if header["template"] != "blue" || !strings.Contains(header["title"].(map[string]any)["content"].(string), "线上日报") {
		t.Fatalf("unexpected finding header: %#v", header)
	}
	elements := card["body"].(map[string]any)["elements"].([]any)
	summaryContent := elements[2].(map[string]any)["content"].(string)
	if !strings.Contains(summaryContent, "&lt;at id=all>") {
		t.Fatalf("escaped mention tag missing in decoded markdown: %q", summaryContent)
	}
	actions := elements[3].(map[string]any)["columns"].([]any)
	schedBtnURL := actions[0].(map[string]any)["elements"].([]any)[0].(map[string]any)["behaviors"].([]any)[0].(map[string]any)["default_url"].(string)
	chatBtnURL := actions[1].(map[string]any)["elements"].([]any)[0].(map[string]any)["behaviors"].([]any)[0].(map[string]any)["default_url"].(string)
	if schedBtnURL != "https://harness.dev.skymythos.ai/w/"+wsID+"/skybot/schedules?schedule=sched-1" {
		t.Fatalf("unexpected schedules console URL: %q", schedBtnURL)
	}
	if chatBtnURL != "https://harness.dev.skymythos.ai/w/"+wsID+"/chat?mode=agent&conversation=conv-run-1" {
		t.Fatalf("unexpected conversation console URL: %q", chatBtnURL)
	}

	err = notifier.NotifyScheduleRun(t.Context(), workspaceagent.SkybotScheduleRunNotification{
		Schedule: sched,
		Run: workspaceagent.SkybotScheduleRun{
			ID: "run-fail-1", ScheduleID: sched.ID, UserID: p.SubjectID, WorkspaceID: wsID,
			ScheduledFor: scheduledFor, Status: workspaceagent.ScheduleRunFailed, Outcome: workspaceagent.ScheduleOutcomeFailed,
			CancelReason: schedule.CancelForDuration, ErrorMessage: "运行达到最大时长",
		},
	})
	if err != nil || len(*sent) != 2 {
		t.Fatalf("expected 2 sent cards, got %d (err=%v)", len(*sent), err)
	}
	if !strings.Contains((*sent)[1].cardJSON, `"template":"red"`) || !strings.Contains((*sent)[1].cardJSON, "执行超时已取消") {
		t.Fatalf("unexpected failure card: %s", (*sent)[1].cardJSON)
	}
}

func TestLarkScheduleRunNotifierSkipsDisabledUnboundAndUnauthorized(t *testing.T) {
	t.Parallel()
	notifier, cfg, p, sent := larkScheduleNotifyFixture(t)
	wsID := p.Memberships[0].WorkspaceID
	sched := workspaceagent.SkybotSchedule{ID: "sched-1", UserID: p.SubjectID, WorkspaceID: wsID, Name: "监控", Timezone: "UTC"}
	finding := workspaceagent.SkybotScheduleRun{
		ID: "run-1", ScheduleID: sched.ID, UserID: p.SubjectID, WorkspaceID: wsID,
		Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeFinding, InboxSummary: "ok",
	}

	noUpdate := finding
	noUpdate.Outcome = workspaceagent.ScheduleOutcomeNoUpdate
	_ = notifier.NotifyScheduleRun(t.Context(), workspaceagent.SkybotScheduleRunNotification{Schedule: sched, Run: noUpdate})

	userCancel := finding
	userCancel.Status = workspaceagent.ScheduleRunFailed
	userCancel.Outcome = workspaceagent.ScheduleOutcomeFailed
	userCancel.CancelReason = schedule.CancelByUser
	_ = notifier.NotifyScheduleRun(t.Context(), workspaceagent.SkybotScheduleRunNotification{Schedule: sched, Run: userCancel})

	otherWS := finding
	otherWS.WorkspaceID = "other-ws"
	_ = notifier.NotifyScheduleRun(t.Context(), workspaceagent.SkybotScheduleRunNotification{Schedule: sched, Run: otherWS})

	origTenant := cfg.config.TenantID
	cfg.config.TenantID = "other-tenant"
	_ = notifier.NotifyScheduleRun(t.Context(), workspaceagent.SkybotScheduleRunNotification{Schedule: sched, Run: finding})
	cfg.config.TenantID = origTenant

	cfg.config.Enabled = false
	_ = notifier.NotifyScheduleRun(t.Context(), workspaceagent.SkybotScheduleRunNotification{Schedule: sched, Run: finding})
	cfg.config.Enabled = true

	unbound := finding
	unbound.UserID = "user-without-feishu"
	_ = notifier.NotifyScheduleRun(t.Context(), workspaceagent.SkybotScheduleRunNotification{Schedule: sched, Run: unbound})

	if len(*sent) != 0 {
		t.Fatalf("expected 0 notifications for skipped cases, got %d: %+v", len(*sent), *sent)
	}
}

func TestClassifyScheduleFailureTextSanitizesRawErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw, code, want string
	}{
		{"Post https://internal/api: dial tcp 10.0.0.1:443: connection refused", "transport_error", "网络连接异常，请稍后重试并在控制台查看执行会话。"},
		{"HTTP 502 Bad Gateway from upstream", "", "上游服务暂时不可用，请稍后重试。"},
		{"context deadline exceeded", "", "执行超时，请稍后重试或拆分任务复杂度。"},
		{"upstream returned 403 forbidden", "", "权限或授权校验未通过，请前往控制台检查相关连接器或模型凭据。"},
		{"sandbox runner disconnected", "", "云端执行环境暂不可用，请稍后重试。"},
		{"目标接口返回空报表", "", "目标接口返回空报表"},
		{"unexpected internal error", "internal_error", "定时任务未成功完成，请在控制台查看执行会话。"},
	}
	for _, tc := range cases {
		if got := classifyScheduleFailureText(tc.raw, tc.code); got != tc.want {
			t.Fatalf("classifyScheduleFailureText(%q, %q) = %q, want %q", tc.raw, tc.code, got, tc.want)
		}
	}
}
