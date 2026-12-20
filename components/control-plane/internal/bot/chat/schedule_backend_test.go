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
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type stubSandboxCoord struct {
	mu          sync.Mutex
	state       workspaceagent.PersonalSandboxSnapshot
	err         error
	ensureCalls int
}

func (c *stubSandboxCoord) PersonalSandboxState(context.Context, identity.Principal) (workspaceagent.PersonalSandboxSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state, c.err
}

func (c *stubSandboxCoord) EnsurePersonalSandbox(context.Context, identity.Principal, string) (workspaceagent.PersonalSandboxSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureCalls++
	return c.state, c.err
}

type stubTurnInspector struct {
	mu           sync.Mutex
	detail       workspaceagent.ConversationDetail
	err          error
	cancelCalls  []workspaceagent.CancelTurnRequest
	inspectCalls int
}

func (i *stubTurnInspector) GetConversation(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.inspectCalls++
	return i.detail, i.err
}

func (i *stubTurnInspector) CancelTurn(_ context.Context, _ identity.Principal, req workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.cancelCalls = append(i.cancelCalls, req)
	return workspaceagent.Turn{ID: req.TurnID, Status: workspaceagent.TurnCanceled}, workspaceagent.Event{Type: workspaceagent.EventTurnCanceled}, nil
}

type stubActionModeReader struct {
	mode workspaceagent.ActionMode
}

func (r stubActionModeReader) GetWorkspaceActionMode(context.Context, string) (workspaceagent.VersionedActionMode, error) {
	return workspaceagent.VersionedActionMode{Mode: r.mode, Revision: 1}, nil
}

func TestScheduleOnceUntilAndWorkspaceActionModeLimit(t *testing.T) {
	t.Parallel()
	store := chattest.NewMemoryScheduleStore()
	base := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)

	// 1. 单次任务至多触发一次并自动标记为 completed
	runAt := base.Add(30 * time.Minute)
	onceSched, err := store.Create(t.Context(), "u1", "ws-1", workspaceagent.SkybotScheduleInput{
		Name: "one-shot", ScheduleKind: workspaceagent.ScheduleKindOnce, RunAt: &runAt,
		Timezone: "UTC", Prompt: "remind me", Enabled: true,
	}, base)
	if err != nil || onceSched.ScheduleKind != workspaceagent.ScheduleKindOnce || onceSched.Status != workspaceagent.ScheduleStatusActive {
		t.Fatalf("create once schedule = (%+v, %v)", onceSched, err)
	}
	claimed, err := store.ClaimDue(t.Context(), runAt.Add(time.Minute), 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("first claim once = (%+v, %v)", claimed, err)
	}
	reloaded, _ := store.Get(t.Context(), "u1", "ws-1", onceSched.ID)
	if reloaded.Status != workspaceagent.ScheduleStatusCompleted || reloaded.Enabled || reloaded.NextRunAt != nil {
		t.Fatalf("once schedule did not complete after single claim: %+v", reloaded)
	}
	second, err := store.ClaimDue(t.Context(), runAt.Add(2*time.Hour), 10)
	if err != nil || len(second) != 0 {
		t.Fatalf("once schedule fired twice: (%+v, %v)", second, err)
	}

	// 2. 周期任务超过 untilAt 自动完成
	until := base.Add(90 * time.Minute)
	bounded, err := store.Create(t.Context(), "u1", "ws-1", workspaceagent.SkybotScheduleInput{
		Name: "until-job", CronExpr: "0 * * * *", UntilAt: &until,
		Timezone: "UTC", Prompt: "hourly until 09:30", Enabled: true,
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	claimedUntil, err := store.ClaimDue(t.Context(), base.Add(65*time.Minute), 10)
	if err != nil || len(claimedUntil) != 1 {
		t.Fatalf("claim bounded = (%+v, %v)", claimedUntil, err)
	}
	afterUntil, _ := store.Get(t.Context(), "u1", "ws-1", bounded.ID)
	if afterUntil.Status != workspaceagent.ScheduleStatusCompleted || afterUntil.NextRunAt != nil {
		t.Fatalf("expected completed past untilAt: %+v", afterUntil)
	}

	// 3. 工作区权限上限约束：请求 automatic 但工作区上限为 smart_approval 时，生效权限不得超限
	recorder := &scheduleDispatchRecorder{}
	principals := staticPrincipalResolver{principals: map[string]identity.Principal{
		"u1": {SubjectID: "u1", Status: identity.UserActive, WorkspaceIDs: []string{"ws-1"}},
	}}
	poller, err := workspaceagent.NewSkybotSchedulePoller(store, recorder, principals)
	if err != nil {
		t.Fatal(err)
	}
	(*poller.MaxJitterPtrForTest()) = 0
	if err = poller.SetActionModeReader(stubActionModeReader{mode: workspaceagent.ActionModeSmartApproval}); err != nil {
		t.Fatal(err)
	}
	poller.DispatchClaimed(t.Context(), claimed[0])
	if len(recorder.turnCalls) != 1 || recorder.turnCalls[0].ActionMode != workspaceagent.ActionModeSmartApproval {
		t.Fatalf("expected actionMode bounded by workspace limit smart_approval, got %+v", recorder.turnCalls)
	}
}

func TestScheduleReconcilerLongRunning24hCrashReclaimAndMcpFallback(t *testing.T) {
	t.Parallel()
	store := chattest.NewMemoryScheduleStore()
	base := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	principals := staticPrincipalResolver{principals: map[string]identity.Principal{
		"u1": {SubjectID: "u1", Status: identity.UserActive, WorkspaceIDs: []string{"ws-1"}},
	}}
	coord := &stubSandboxCoord{state: workspaceagent.PersonalSandboxSnapshot{Exists: true, Ready: true, Healthy: true, Generation: 3}}
	inspector := &stubTurnInspector{
		detail: workspaceagent.ConversationDetail{
			Turns: []workspaceagent.Turn{{ID: "turn-24h", Status: workspaceagent.TurnRunning}},
		},
	}
	reconciler, err := workspaceagent.NewSkybotScheduleRunReconciler(store, principals, coord, inspector)
	if err != nil {
		t.Fatal(err)
	}

	sched, err := store.Create(t.Context(), "u1", "ws-1", workspaceagent.SkybotScheduleInput{
		Name: "long-audit", CronExpr: "0 0 * * *", Timezone: "UTC", Prompt: "deep audit", AutoArchive: true, Enabled: true,
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimManual(t.Context(), "u1", "ws-1", sched.ID, base)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.MarkRunDispatched(t.Context(), claimed.Run.ID, workspaceagent.ScheduleRunRunning, "conv-long", "turn-24h", "message-long", 3, base); err != nil {
		t.Fatal(err)
	}

	// 1. 跑满 24 小时后沙箱仍在线且 Turn=running：绝不判超时，刷新心跳继续运行
	at24h := base.Add(24 * time.Hour)
	(*reconciler.NowPtrForTest()) = func() time.Time { return at24h }
	if _, err = reconciler.ReconcileOnce(t.Context(), 16); err != nil {
		t.Fatal(err)
	}
	runs, _ := store.ListRuns(t.Context(), "u1", "ws-1", sched.ID, 5)
	if runs[0].Status != workspaceagent.ScheduleRunRunning || runs[0].LastHeartbeatAt == nil || !runs[0].LastHeartbeatAt.Equal(at24h) {
		t.Fatalf("24h live long-running task should stay running with refreshed heartbeat: %+v", runs[0])
	}

	// 2. CP 滚动重启导致 MCP 未主动上报，但沙箱 Turn 成功完成：对账器兜底提取末条回复落 Inbox
	inspector.mu.Lock()
	inspector.detail = workspaceagent.ConversationDetail{
		Turns:    []workspaceagent.Turn{{ID: "turn-24h", Status: workspaceagent.TurnSucceeded}},
		Messages: []workspaceagent.Message{{ID: "m1", TurnID: "turn-24h", Role: "assistant", Text: "24 小时深度审计完成，发现 2 处潜在并发问题。"}},
	}
	inspector.mu.Unlock()
	at24h1m := at24h.Add(time.Minute)
	(*reconciler.NowPtrForTest()) = func() time.Time { return at24h1m }
	if _, err = reconciler.ReconcileOnce(t.Context(), 16); err != nil {
		t.Fatal(err)
	}
	runs, _ = store.ListRuns(t.Context(), "u1", "ws-1", sched.ID, 5)
	if runs[0].Status != workspaceagent.ScheduleRunCompleted || runs[0].Outcome != workspaceagent.ScheduleOutcomeFinding || runs[0].TriageState != workspaceagent.ScheduleTriagePendingReview || !strings.Contains(runs[0].InboxSummary, "深度审计完成") {
		t.Fatalf("fallback reconcile did not preserve succeeded result: %+v", runs[0])
	}

	// 3. 沙箱重启（generation 变更）或休眠失联 15 分钟：只读对账不唤醒沙箱，15 分钟后回收并释放重叠锁
	claimed2, err := store.ClaimManual(t.Context(), "u1", "ws-1", sched.ID, at24h1m.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	tStart := at24h1m.Add(time.Minute)
	_ = store.MarkRunDispatched(t.Context(), claimed2.Run.ID, workspaceagent.ScheduleRunRunning, "conv-crash", "turn-crash", "message-crash", 3, tStart)
	coord.mu.Lock()
	coord.state = workspaceagent.PersonalSandboxSnapshot{Exists: true, Ready: false, Healthy: false, Stopped: true, ColdOrWaking: true, Generation: 4}
	coord.mu.Unlock()
	(*reconciler.NowPtrForTest()) = func() time.Time { return tStart.Add(16 * time.Minute) }
	if _, err = reconciler.ReconcileOnce(t.Context(), 16); err != nil {
		t.Fatal(err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("reconciler must never wake hibernated/stopped sandbox, ensureCalls=%d", coord.ensureCalls)
	}
	runs, _ = store.ListRuns(t.Context(), "u1", "ws-1", sched.ID, 5)
	if runs[0].Status != workspaceagent.ScheduleRunFailed || runs[0].ErrorCode != "schedule.execution_lost" || runs[0].TriageState != workspaceagent.ScheduleTriagePendingReview {
		t.Fatalf("dead sandbox run should be reclaimed as failed pending_review (never hidden by autoArchive): %+v", runs[0])
	}
	// 失败运行绝不允许归档
	if _, archErr := store.ArchiveRun(t.Context(), "u1", "ws-1", runs[0].ID, tStart.Add(17*time.Minute)); !errors.Is(archErr, workspaceagent.ErrScheduleFailureArchive) {
		t.Fatalf("failed run should reject archive, got %v", archErr)
	}
	// 打开关联对话双向消未读
	marked, err := store.MarkConversationRunsRead(t.Context(), "u1", "ws-1", "conv-crash", tStart.Add(18*time.Minute))
	if err != nil || marked != 1 {
		t.Fatalf("MarkConversationRunsRead = (%d, %v), want 1", marked, err)
	}

	// 验证 List 返回最新一条运行摘要与批量 Triage（mark_read + archive 不归档失败记录）
	claimed3, err := store.ClaimManual(t.Context(), "u1", "ws-1", sched.ID, tStart.Add(19*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.FinalizeRun(t.Context(), claimed3.Run.ID, workspaceagent.ScheduleRunFinalize{
		Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeFinding, TriageState: workspaceagent.ScheduleTriagePendingReview,
		InboxTitle: "发现 1 个待评审 PR", InboxSummary: "PR #204 已通过 CI 等待评审。", FinishedAt: tStart.Add(20 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	listed, err := store.List(t.Context(), "u1", "ws-1")
	if err != nil || len(listed) != 1 || listed[0].LatestRunTitle != "发现 1 个待评审 PR" || listed[0].LatestRunSummary != "PR #204 已通过 CI 等待评审。" || listed[0].LatestRunOutcome != workspaceagent.ScheduleOutcomeFinding {
		t.Fatalf("List missing latest run summary projection: %+v (%v)", listed, err)
	}
	// Run 1（conv-long）与 Run 3 均处于 pending_review 未读态，Run 2（conv-crash）已标记为已读且为失败态。
	readCount, err := store.BatchTriageRuns(t.Context(), "u1", "ws-1", "mark_read", nil, tStart.Add(21*time.Minute))
	if err != nil || readCount != 2 {
		t.Fatalf("BatchTriageRuns(mark_read) = (%d, %v), want 2", readCount, err)
	}
	archivedCount, err := store.BatchTriageRuns(t.Context(), "u1", "ws-1", "archive", nil, tStart.Add(22*time.Minute))
	if err != nil || archivedCount != 2 {
		t.Fatalf("BatchTriageRuns(archive) = (%d, %v), want 2 (must skip failed run)", archivedCount, err)
	}
	afterRuns, _ := store.ListRuns(t.Context(), "u1", "ws-1", sched.ID, 5)
	for _, r := range afterRuns {
		if r.Status == workspaceagent.ScheduleRunFailed && r.TriageState == workspaceagent.ScheduleTriageArchived {
			t.Fatalf("failed run must never be archived by batch triage: %+v", r)
		}
	}
}

func TestSkybotScheduleMCPToolsCreateConfirmDeleteAndReport(t *testing.T) {
	t.Parallel()
	store := chattest.NewMemoryScheduleStore()
	propRepo := chattest.NewMemoryProposalRepository()
	propSvc, err := workspaceagent.NewProposalService(propRepo)
	if err != nil {
		t.Fatal(err)
	}
	if err = propSvc.SetActionReceiptVerifier(workspaceagent.ActionReceiptVerifiersByKind{workspaceagent.ActionSkybotScheduleUpsert: &workspaceagent.SkybotScheduleReceiptVerifier{Schedules: store}}); err != nil {
		t.Fatal(err)
	}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Schedules: store, Proposals: propSvc}})
	scope := workspaceagent.SkybotScheduleToolScope{UserID: "u1", WorkspaceID: "ws-1", ConversationID: "conv-chat-1", TurnID: "turn-1"}
	principal := identity.Principal{SubjectID: "u1", WorkspaceIDs: []string{"ws-1"}}

	confirmDecision := "cancel"
	askTools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{workspaceagent.StructuredAskUserToolDefinition()}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.Marshal(map[string]any{"action": "accept", "answers": map[string]any{"decision": confirmDecision}})
	}))
	if err != nil {
		t.Fatal(err)
	}
	var emitted []workspaceagent.Event
	tools, _, err := worker.LocalSkybotScheduleToolsForTest(scope, false, askTools[0], func(context.Context) error { return nil }, func(_ context.Context, ev workspaceagent.Event) error {
		emitted = append(emitted, ev)
		return nil
	})
	if err != nil || len(tools) != 1 {
		t.Fatalf("expected schedule tool, got %d err=%v", len(tools), err)
	}
	schedTool := tools[0]

	// 1. 非法 Cron 在起草阶段立即拦回模型，不产生无效提案
	badOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-1", SourceCallID: "call-bad",
		Arguments: json.RawMessage(`{"mode":"create","name":"坏定时","cronExpr":"bad cron","timezone":"Asia/Shanghai","prompt":"检查"}`),
	})
	if err != nil || !strings.Contains(string(badOut), `"error":"skybot.schedule.invalid"`) {
		t.Fatalf("expected validation error JSON, got %s (%v)", string(badOut), err)
	}

	// 2. 对话内 create 生成待确认 Proposal（不直接落库），默认绑定 thread 模式和当前 conversationId
	createOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-1", SourceCallID: "call-1",
		Arguments: json.RawMessage(`{"mode":"create","name":"每日早报","cronExpr":"0 9 * * 1-5","timezone":"Asia/Shanghai","prompt":"汇总待审 PR"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var propRes struct {
		Type       string `json:"type"`
		ActionType string `json:"actionType"`
		Operation  string `json:"operation"`
		ProposalID string `json:"proposalId"`
		Status     string `json:"status"`
	}
	if err = json.Unmarshal(createOut, &propRes); err != nil || propRes.Type != "action_form" ||
		propRes.ActionType != string(workspaceagent.ActionSkybotScheduleUpsert) || propRes.Operation != "create" ||
		propRes.ProposalID == "" || propRes.Status != string(workspaceagent.ProposalPending) {
		t.Fatalf("unexpected create proposal result: %s (%v)", string(createOut), err)
	}
	if list, _ := store.List(t.Context(), "u1", "ws-1"); len(list) != 0 {
		t.Fatalf("create proposal must not persist schedule before user saves, got %d", len(list))
	}
	if len(emitted) != 0 {
		t.Fatalf("create proposal should not emit skybot.schedule.updated before save, got %#v", emitted)
	}
	proposal, err := propSvc.Get(t.Context(), principal, "ws-1", propRes.ProposalID)
	if err != nil {
		t.Fatal(err)
	}
	var draft workspaceagent.SkybotScheduleProposalPayload
	if err = json.Unmarshal(proposal.Payload, &draft); err != nil || draft.SessionMode != workspaceagent.ScheduleSessionThread || draft.ConversationID != "conv-chat-1" {
		t.Fatalf("unexpected create proposal payload: %+v (%v)", draft, err)
	}

	// 3. 模拟用户在弹窗确认保存真实定时任务，并提交 CompleteActionForm 回执校验
	created, err := store.Create(t.Context(), "u1", "ws-1", workspaceagent.SkybotScheduleInput{
		Name: draft.Name, Prompt: draft.Prompt, ScheduleKind: draft.ScheduleKind, CronExpr: draft.CronExpr,
		Timezone: draft.Timezone, SessionMode: draft.SessionMode, ConversationID: draft.ConversationID, Enabled: true,
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	// 伪造不存在的 resourceId 必须被回执校验器拒绝
	if _, badReceiptErr := propSvc.CompleteActionForm(t.Context(), principal, workspaceagent.CompleteActionFormRequest{
		WorkspaceID: "ws-1", ProposalID: proposal.ID, ExpectedRevision: proposal.Revision, IdempotencyKey: "bad-receipt",
		Result: workspaceagent.ActionResult{ResourceKind: workspaceagent.SkybotScheduleResourceKind, ResourceID: "skybot-sched-forged"},
	}); !errors.Is(badReceiptErr, workspaceagent.ErrScheduleNotFound) {
		t.Fatalf("expected forged receipt rejected with ErrScheduleNotFound, got %v", badReceiptErr)
	}
	applied, err := propSvc.CompleteActionForm(t.Context(), principal, workspaceagent.CompleteActionFormRequest{
		WorkspaceID: "ws-1", ProposalID: proposal.ID, ExpectedRevision: proposal.Revision, IdempotencyKey: "save-create-1",
		Result: workspaceagent.ActionResult{ResourceKind: workspaceagent.SkybotScheduleResourceKind, ResourceID: created.ID},
	})
	if err != nil || applied.Status != workspaceagent.ProposalApplied || applied.Result == nil || applied.Result.ResourceID != created.ID {
		t.Fatalf("CompleteActionForm failed: %+v (%v)", applied, err)
	}

	// FormatScheduledPrompt 首行应为人类可读标题（不把内部 <schedule_id> 暴露在会话标题前），且 ExtractScheduleIDFromText 仍可解析
	formatted := workspaceagent.FormatScheduledPrompt(created, workspaceagent.SkybotScheduleRun{ID: "run-fmt-1"})
	if !strings.HasPrefix(formatted, "定时任务「每日早报」") || workspaceagent.ExtractScheduleIDFromText(formatted) != created.ID {
		t.Fatalf("FormatScheduledPrompt prefix/extract mismatch: %q", formatted)
	}

	// 4. update 也走 Proposal 草稿（合并现有字段但不立即改表），pause 直接生效并发射事件
	updOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-1", SourceCallID: "call-upd",
		Arguments: json.RawMessage(`{"mode":"update","scheduleId":"` + created.ID + `","name":"每日十点早报","cronExpr":"0 10 * * 1-5"}`),
	})
	if err != nil || !strings.Contains(string(updOut), `"operation":"update"`) || !strings.Contains(string(updOut), `"status":"pending"`) {
		t.Fatalf("expected update proposal, got %s (%v)", string(updOut), err)
	}
	if stillOld, _ := store.Get(t.Context(), "u1", "ws-1", created.ID); stillOld.Name != "每日早报" {
		t.Fatalf("update proposal must not mutate schedule before save, got %q", stillOld.Name)
	}
	pauseOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-1", SourceCallID: "call-pause",
		Arguments: json.RawMessage(`{"mode":"pause","scheduleId":"` + created.ID + `"}`),
	})
	if err != nil || !strings.Contains(string(pauseOut), `"action":"pause"`) {
		t.Fatalf("pause tool failed: %s (%v)", string(pauseOut), err)
	}
	if len(emitted) != 1 || emitted[0].Type != workspaceagent.EventSkybotScheduleUpdated {
		t.Fatalf("expected durable %s event on pause, got %#v", workspaceagent.EventSkybotScheduleUpdated, emitted)
	}

	// 5. 删除操作先拒绝确认 -> 任务不得被删
	confirmDecision = "cancel"
	delCancelOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-1", SourceCallID: "call-2",
		Arguments: json.RawMessage(`{"mode":"delete","scheduleId":"` + created.ID + `"}`),
	})
	if err != nil || !strings.Contains(string(delCancelOut), `"cancelled":true`) {
		t.Fatalf("expected cancelled delete response, got %s (%v)", string(delCancelOut), err)
	}
	if _, getErr := store.Get(t.Context(), "u1", "ws-1", created.ID); getErr != nil {
		t.Fatalf("schedule should remain after cancelled delete: %v", getErr)
	}

	// 6. 定时运行中调用 skybot_schedule_report__v1 上报 no_update 并写入结构化线程事件 + 监控自停 complete
	claimed, err := store.ClaimManual(t.Context(), "u1", "ws-1", created.ID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	scope.ReportSource = workspaceagent.ScheduleRunReportSource{
		RunID: claimed.Run.ID, UserID: "u1", WorkspaceID: "ws-1", ConversationID: "conv-chat-1", TurnID: "turn-1", MessageID: "schedule-message",
	}
	if err = store.MarkRunDispatched(t.Context(), claimed.Run.ID, workspaceagent.ScheduleRunRunning, "conv-chat-1", "turn-1", "schedule-message", 1, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	reportTools, _, err := worker.LocalSkybotScheduleToolsForTest(scope, true, askTools[0], func(context.Context) error { return nil }, func(_ context.Context, ev workspaceagent.Event) error {
		emitted = append(emitted, ev)
		return nil
	})
	if err != nil || len(reportTools) != 2 {
		t.Fatalf("expected schedule and report tools, got %d err=%v", len(reportTools), err)
	}
	reportTool := reportTools[1]
	emittedBeforeReport := len(emitted)
	repOut, err := reportTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleReportProviderName, WorkspaceID: "ws-1", TurnID: "turn-1", SourceCallID: "call-3",
		Arguments: json.RawMessage(`{"outcome":"no_update","title":"无新变化","summary":"昨晚无新增失败构建"}`),
	})
	if err != nil || !strings.Contains(string(repOut), `"recorded":true`) {
		t.Fatalf("report tool failed: %s (%v)", string(repOut), err)
	}
	if len(emitted) != emittedBeforeReport+1 || !strings.Contains(string(emitted[len(emitted)-1].Data), `"action":"report"`) {
		t.Fatalf("expected report event emitted into thread, got %#v", emitted)
	}
	compOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-1", SourceCallID: "call-4",
		Arguments: json.RawMessage(`{"mode":"complete","scheduleId":"` + created.ID + `","completedReason":"目标已完成"}`),
	})
	if err != nil || !strings.Contains(string(compOut), `"status":"completed"`) {
		t.Fatalf("complete tool failed: %s (%v)", string(compOut), err)
	}

	// 7. 删除操作用户确认 -> 成功删除
	confirmDecision = "confirm"
	delOkOut, err := schedTool.Execute(t.Context(), agentruntime.RuntimeToolCall{
		Name: workspaceagent.SkybotScheduleProviderName, WorkspaceID: "ws-1", TurnID: "turn-1", SourceCallID: "call-5",
		Arguments: json.RawMessage(`{"mode":"delete","scheduleId":"` + created.ID + `"}`),
	})
	if err != nil || !strings.Contains(string(delOkOut), `"deleted":true`) {
		t.Fatalf("confirmed delete failed: %s (%v)", string(delOkOut), err)
	}
	if _, getErr := store.Get(t.Context(), "u1", "ws-1", created.ID); !errors.Is(getErr, workspaceagent.ErrScheduleNotFound) {
		t.Fatalf("expected deleted schedule not found, got %v", getErr)
	}
}

func TestScheduleBackendLeanInvariantsAndWakeSafety(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

	// 1. 24h / 48h 长时任务保活（无总时长上限）与 15m 失联回收、可选 maxDurationSeconds
	for _, elapsed := range []time.Duration{time.Hour, 24 * time.Hour, 48 * time.Hour} {
		if got := workspaceagent.EvaluateRunHealth(true, base, base.Add(elapsed-time.Minute), base.Add(elapsed), workspaceagent.DefaultScheduleHeartbeatTimeout, nil); got != workspaceagent.RunHealthHealthyRunning {
			t.Fatalf("alive %v run health = %q, want healthy_running", elapsed, got)
		}
	}
	if got := workspaceagent.EvaluateRunHealth(false, base, base, base.Add(15*time.Minute), workspaceagent.DefaultScheduleHeartbeatTimeout, nil); got != workspaceagent.RunHealthLostTimeout {
		t.Fatalf("dead 15m run health = %q, want lost_timeout", got)
	}
	cap1h := 3600
	if got := workspaceagent.EvaluateRunHealth(true, base, base.Add(time.Hour), base.Add(time.Hour), workspaceagent.DefaultScheduleHeartbeatTimeout, &cap1h); got != workspaceagent.RunHealthCapExceeded {
		t.Fatalf("cap exceeded health = %q, want cap_exceeded", got)
	}

	// 2. 沙箱唤醒分流：RecoveryRequired 永远 fail_closed
	if got := workspaceagent.ClassifySandboxWakeDecision(workspaceagent.PersonalSandboxSnapshot{RecoveryRequired: true, Ready: true, Healthy: true}); got != workspaceagent.WakeDecisionFailClosed {
		t.Fatalf("recovery_required decision = %q, want fail_closed", got)
	}
	if got := workspaceagent.ClassifySandboxWakeDecision(workspaceagent.PersonalSandboxSnapshot{Ready: false, Waking: false}); got != workspaceagent.WakeDecisionWakeAndEnqueue {
		t.Fatalf("hibernated decision = %q, want wake_and_enqueue", got)
	}
	if got := workspaceagent.ClassifySandboxWakeDecision(workspaceagent.PersonalSandboxSnapshot{Ready: false, Waking: true}); got != workspaceagent.WakeDecisionEnqueueOnly {
		t.Fatalf("waking decision = %q, want enqueue_only", got)
	}
	if got := workspaceagent.ClassifySandboxWakeDecision(workspaceagent.PersonalSandboxSnapshot{Ready: true, Healthy: true}); got != workspaceagent.WakeDecisionDispatchDirect {
		t.Fatalf("ready decision = %q, want dispatch_direct", got)
	}

	// 3. 失败永不被 autoArchive 隐藏；MCP 丢失时成功 Turn 仍进待查看；no_update + autoArchive 归档
	for _, status := range []workspaceagent.TurnStatus{workspaceagent.TurnFailed, workspaceagent.TurnCanceled} {
		out, triage := workspaceagent.ReconcileRunOutcome(status, nil, true)
		if out != workspaceagent.ScheduleOutcomeFailed || triage != workspaceagent.ScheduleTriagePendingReview {
			t.Fatalf("failed turn %q with autoArchive=true got (%q,%q), want (failed,pending_review)", status, out, triage)
		}
	}
	if out, triage := workspaceagent.ReconcileRunOutcome(workspaceagent.TurnSucceeded, nil, true); out != workspaceagent.ScheduleOutcomeFinding || triage != workspaceagent.ScheduleTriagePendingReview {
		t.Fatalf("mcp-loss succeeded turn got (%q,%q), want (finding,pending_review)", out, triage)
	}
	if out, triage := workspaceagent.ReconcileRunOutcome(workspaceagent.TurnSucceeded, &workspaceagent.ScheduleRunReport{Outcome: workspaceagent.ScheduleOutcomeNoUpdate}, true); out != workspaceagent.ScheduleOutcomeNoUpdate || triage != workspaceagent.ScheduleTriageArchived {
		t.Fatalf("no_update + autoArchive got (%q,%q), want (no_update,archived)", out, triage)
	}

	// 4. 权限上限约束与已读单调性
	if got := workspaceagent.EffectiveScheduleActionMode(workspaceagent.ActionModeAutomatic, workspaceagent.ActionModeSmartApproval); got != workspaceagent.ActionModeSmartApproval {
		t.Fatalf("EffectiveScheduleActionMode(automatic, smart_approval) = %q, want smart_approval", got)
	}
	if got := workspaceagent.MarkTriageRead(workspaceagent.ScheduleTriageArchived); got != workspaceagent.ScheduleTriageArchived {
		t.Fatalf("MarkTriageRead(archived) = %q, want archived", got)
	}
}
