package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestIMChannelTurnContext(t *testing.T) {
	t.Parallel()
	if workspaceagent.IsIMChannelTurn(t.Context()) {
		t.Fatal("plain context should not be IM channel turn")
	}
	if !workspaceagent.IsIMChannelTurn(workspaceagent.WithIMChannelTurn(t.Context())) {
		t.Fatal("WithIMChannelTurn should mark context as IM channel turn")
	}
	if !workspaceagent.IsIMChannelTurn(workspaceagent.WithChannelBotDisplayName(t.Context(), "SkyBot")) {
		t.Fatal("WithChannelBotDisplayName should imply IM channel turn")
	}
	if workspaceagent.IsIMChannelTurn(workspaceagent.WithChannelBotDisplayName(t.Context(), "  \n ")) {
		t.Fatal("blank display name alone should not mark IM channel turn")
	}
}

func TestSkybotScheduleMCPToolsIMConfirmCreateAndUpdate(t *testing.T) {
	t.Parallel()
	store := chattest.NewMemoryScheduleStore()
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Schedules: store}})
	scope := workspaceagent.SkybotScheduleToolScope{
		UserID: "u1", WorkspaceID: "ws-1", ConversationID: "conv-im-1", TurnID: "turn-im-1", FromIMChannel: true,
	}

	confirmDecision := "cancel"
	var askCalls []agentruntime.RuntimeToolCall
	askTools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{workspaceagent.StructuredAskUserToolDefinition()}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		askCalls = append(askCalls, call)
		return json.Marshal(map[string]any{"action": "accept", "answers": map[string]any{"decision": confirmDecision}})
	}))
	if err != nil {
		t.Fatal(err)
	}
	var authErr error
	var emitted []workspaceagent.Event
	tools, promptHint, err := worker.LocalSkybotScheduleToolsForTest(scope, false, askTools[0], func(context.Context) error { return authErr }, func(_ context.Context, ev workspaceagent.Event) error {
		emitted = append(emitted, ev)
		return nil
	})
	if err != nil || len(tools) != 1 {
		t.Fatalf("expected 1 tool, got %d err=%v", len(tools), err)
	}
	if !strings.Contains(promptHint, "交互确认卡片") {
		t.Fatalf("expected IM confirmation prompt hint, got %q", promptHint)
	}
	schedTool := tools[0]

	// 1. 非法 Cron 立即返回错误且不触发确认卡片
	badOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-im-1", SourceCallID: "call-bad",
		Arguments: json.RawMessage(`{"mode":"create","name":"坏任务","cronExpr":"bad","timezone":"Asia/Shanghai","prompt":"检查"}`),
	})
	if err != nil || !strings.Contains(string(badOut), `"error":"skybot.schedule.invalid"`) || len(askCalls) != 0 {
		t.Fatalf("expected validation error without ask card: out=%s err=%v askCalls=%d", string(badOut), err, len(askCalls))
	}

	// 2. 用户拒绝确认 -> 不落库，返回 cancelled:true
	cancelOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-im-1", SourceCallID: "call-cancel",
		Arguments: json.RawMessage(`{"mode":"create","name":"每日巡检","cronExpr":"0 9 * * *","timezone":"Asia/Shanghai","prompt":"巡检线上错误"}`),
	})
	if err != nil || !strings.Contains(string(cancelOut), `"cancelled":true`) || len(askCalls) != 1 {
		t.Fatalf("expected cancelled create, got out=%s err=%v askCalls=%d", string(cancelOut), err, len(askCalls))
	}
	if items, _ := store.List(t.Context(), "u1", "ws-1"); len(items) != 0 {
		t.Fatalf("cancelled IM create must not persist schedule, got %d", len(items))
	}

	// 3. 用户点击确认但权限失效 -> 拒绝落库
	confirmDecision = "confirm"
	authErr = workspaceagent.ErrForbidden
	if _, err = schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-im-1", SourceCallID: "call-denied",
		Arguments: json.RawMessage(`{"mode":"create","name":"每日巡检","cronExpr":"0 9 * * *","timezone":"Asia/Shanghai","prompt":"巡检线上错误"}`),
	}); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("expected ErrRuntimeToolInvocation when authorize fails after confirm, got %v", err)
	}
	if items, _ := store.List(t.Context(), "u1", "ws-1"); len(items) != 0 {
		t.Fatalf("unauthorized IM create must not persist schedule, got %d", len(items))
	}

	// 4. 用户点击确认且鉴权通过 -> 即使没有 Proposals 配置也直接创建生效并发送事件
	authErr = nil
	createOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-im-1", SourceCallID: "call-create",
		Arguments: json.RawMessage(`{"mode":"create","name":"每日巡检","cronExpr":"0 9 * * *","timezone":"Asia/Shanghai","prompt":"巡检线上错误"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var createRes struct {
		Action   string                        `json:"action"`
		Created  bool                          `json:"created"`
		Schedule workspaceagent.SkybotSchedule `json:"schedule"`
	}
	if err = json.Unmarshal(createOut, &createRes); err != nil || createRes.Action != "create" || !createRes.Created || createRes.Schedule.ID == "" {
		t.Fatalf("unexpected IM create output: %s (%v)", string(createOut), err)
	}
	if createRes.Schedule.SessionMode != workspaceagent.ScheduleSessionThread || createRes.Schedule.ConversationID != "conv-im-1" {
		t.Fatalf("unexpected schedule session binding: %+v", createRes.Schedule)
	}
	if !strings.Contains(string(askCalls[len(askCalls)-1].Arguments), "创建定时任务「每日巡检」") {
		t.Fatalf("unexpected confirm summary: %s", string(askCalls[len(askCalls)-1].Arguments))
	}

	// 5. IM 渠道 update 拒绝时不改库，确认后直接更新
	confirmDecision = "cancel"
	updCancelOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-im-1", SourceCallID: "call-upd-cancel",
		Arguments: json.RawMessage(`{"mode":"update","scheduleId":"` + createRes.Schedule.ID + `","name":"十点巡检","cronExpr":"0 10 * * *"}`),
	})
	if err != nil || !strings.Contains(string(updCancelOut), `"cancelled":true`) {
		t.Fatalf("expected cancelled update, got %s (%v)", string(updCancelOut), err)
	}
	if stillOld, _ := store.Get(t.Context(), "u1", "ws-1", createRes.Schedule.ID); stillOld.Name != "每日巡检" {
		t.Fatalf("cancelled update mutated schedule: %q", stillOld.Name)
	}

	confirmDecision = "confirm"
	updOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-im-1", SourceCallID: "call-upd-ok",
		Arguments: json.RawMessage(`{"mode":"update","scheduleId":"` + createRes.Schedule.ID + `","name":"十点巡检","cronExpr":"0 10 * * *"}`),
	})
	if err != nil || !strings.Contains(string(updOut), `"updated":true`) {
		t.Fatalf("expected confirmed IM update, got %s (%v)", string(updOut), err)
	}
	updated, err := store.Get(t.Context(), "u1", "ws-1", createRes.Schedule.ID)
	if err != nil || updated.Name != "十点巡检" || updated.CronExpr != "0 10 * * *" {
		t.Fatalf("schedule not updated: %+v (%v)", updated, err)
	}
	if len(emitted) < 3 {
		t.Fatalf("expected schedule mutation events, got %d", len(emitted))
	}

	// 6. Web 非 IM 渠道仍然走前端弹窗提示
	webScope := scope
	webScope.FromIMChannel = false
	_, webPromptHint, err := worker.LocalSkybotScheduleToolsForTest(webScope, false, askTools[0], nil, nil)
	if err != nil || !strings.Contains(webPromptHint, "弹出预填表单") {
		t.Fatalf("expected Web prompt hint, got %q (err=%v)", webPromptHint, err)
	}
}

type recordingScheduleNotifier struct {
	mu            sync.Mutex
	notifications []workspaceagent.SkybotScheduleRunNotification
	ch            chan workspaceagent.SkybotScheduleRunNotification
}

func newRecordingScheduleNotifier() *recordingScheduleNotifier {
	return &recordingScheduleNotifier{ch: make(chan workspaceagent.SkybotScheduleRunNotification, 8)}
}

func (r *recordingScheduleNotifier) NotifyScheduleRun(_ context.Context, n workspaceagent.SkybotScheduleRunNotification) error {
	r.mu.Lock()
	r.notifications = append(r.notifications, n)
	r.mu.Unlock()
	r.ch <- n
	return nil
}

func (r *recordingScheduleNotifier) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.notifications)
}

func TestShouldNotifyScheduleRunAndStoreDeduplication(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		run  workspaceagent.SkybotScheduleRun
		want bool
	}{
		{name: "completed finding", run: workspaceagent.SkybotScheduleRun{Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeFinding}, want: true},
		{name: "completed no_update", run: workspaceagent.SkybotScheduleRun{Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeNoUpdate}, want: false},
		{name: "failed normal", run: workspaceagent.SkybotScheduleRun{Status: workspaceagent.ScheduleRunFailed, Outcome: workspaceagent.ScheduleOutcomeFailed}, want: true},
		{name: "failed duration timeout", run: workspaceagent.SkybotScheduleRun{Status: workspaceagent.ScheduleRunFailed, Outcome: workspaceagent.ScheduleOutcomeFailed, CancelReason: schedule.CancelForDuration}, want: true},
		{name: "failed user cancel", run: workspaceagent.SkybotScheduleRun{Status: workspaceagent.ScheduleRunFailed, Outcome: workspaceagent.ScheduleOutcomeFailed, CancelReason: schedule.CancelByUser}, want: false},
		{name: "skipped stale", run: workspaceagent.SkybotScheduleRun{Status: workspaceagent.ScheduleRunSkippedStale}, want: false},
		{name: "skipped running", run: workspaceagent.SkybotScheduleRun{Status: workspaceagent.ScheduleRunSkippedRunning}, want: false},
		{name: "still running", run: workspaceagent.SkybotScheduleRun{Status: workspaceagent.ScheduleRunRunning}, want: false},
	}
	for _, tc := range cases {
		if got := workspaceagent.ShouldNotifyScheduleRun(tc.run); got != tc.want {
			t.Fatalf("%s: ShouldNotifyScheduleRun = %v, want %v", tc.name, got, tc.want)
		}
	}

	store := chattest.NewMemoryScheduleStore()
	recorder := newRecordingScheduleNotifier()
	if err := store.SetRunNotifier(recorder); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	sched, err := store.Create(t.Context(), "u1", "ws-1", workspaceagent.SkybotScheduleInput{
		Name: "构建告警监控", CronExpr: "0 * * * *", Timezone: "Asia/Shanghai", Prompt: "检查构建状态", Enabled: true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}

	// finding 通过 RecordRunReport 触发一次通知，后续重复 FinalizeRun 不再重复触发
	c1, err := store.ClaimManual(t.Context(), "u1", "ws-1", sched.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.MarkRunDispatched(t.Context(), c1.Run.ID, workspaceagent.ScheduleRunRunning, "conv-1", "turn-1", "msg-1", 1, now); err != nil {
		t.Fatal(err)
	}
	src := workspaceagent.ScheduleRunReportSource{RunID: c1.Run.ID, UserID: "u1", WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", MessageID: "msg-1"}
	if _, err = store.RecordRunReport(t.Context(), src, workspaceagent.ScheduleRunReport{Outcome: workspaceagent.ScheduleOutcomeFinding, Title: "发现 2 个失败", Summary: "PR #128 单测失败"}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-recorder.ch:
		if got.Run.ID != c1.Run.ID || got.Schedule.ID != sched.ID || got.Run.InboxSummary != "PR #128 单测失败" {
			t.Fatalf("unexpected notification payload: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for finding notification")
	}
	if err = store.FinalizeRun(t.Context(), c1.Run.ID, workspaceagent.ScheduleRunFinalize{Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeFinding, FinishedAt: now.Add(2 * time.Minute)}); err != nil {
		t.Fatal(err)
	}

	// no_update 不触发通知
	c2, err := store.ClaimManual(t.Context(), "u1", "ws-1", sched.ID, now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.FinalizeRun(t.Context(), c2.Run.ID, workspaceagent.ScheduleRunFinalize{Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeNoUpdate, TriageState: workspaceagent.ScheduleTriageArchived, FinishedAt: now.Add(4 * time.Minute)}); err != nil {
		t.Fatal(err)
	}

	// failed 触发通知
	c3, err := store.ClaimManual(t.Context(), "u1", "ws-1", sched.ID, now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.FinalizeRun(t.Context(), c3.Run.ID, workspaceagent.ScheduleRunFinalize{Status: workspaceagent.ScheduleRunFailed, Outcome: workspaceagent.ScheduleOutcomeFailed, ErrorMessage: "沙箱失联", InboxSummary: "沙箱失联", FinishedAt: now.Add(6 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-recorder.ch:
		if got.Run.ID != c3.Run.ID || got.Run.Status != workspaceagent.ScheduleRunFailed {
			t.Fatalf("unexpected failure notification: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for failure notification")
	}
	time.Sleep(50 * time.Millisecond)
	if recorder.count() != 2 {
		t.Fatalf("notification count = %d, want 2 (1 finding + 1 failed)", recorder.count())
	}
}
