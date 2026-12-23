package workspaceagent_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type scheduleDispatchRecorder struct {
	mu           sync.Mutex
	mainCalls    []workspaceagent.SubmitTurnRequest
	turnCalls    []workspaceagent.SubmitTurnRequest
	returnErr    error
	returnErrMap map[string]error
}

func (r *scheduleDispatchRecorder) SubmitMainInput(_ context.Context, _ identity.Principal, q workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error) {
	r.mu.Lock()
	r.mainCalls = append(r.mainCalls, q)
	err := r.errFor(q.IdempotencyKey)
	r.mu.Unlock()
	if err != nil {
		return workspaceagent.Acceptance{}, err
	}
	return workspaceagent.Acceptance{Conversation: workspaceagent.Conversation{ID: q.ConversationID}, Turn: workspaceagent.Turn{ID: "turn-main-" + q.IdempotencyKey}}, nil
}

func (r *scheduleDispatchRecorder) SubmitTurn(_ context.Context, _ identity.Principal, q workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error) {
	r.mu.Lock()
	r.turnCalls = append(r.turnCalls, q)
	err := r.errFor(q.IdempotencyKey)
	r.mu.Unlock()
	if err != nil {
		return workspaceagent.Acceptance{}, err
	}
	return workspaceagent.Acceptance{Conversation: workspaceagent.Conversation{ID: "conv-sched"}, Turn: workspaceagent.Turn{ID: "turn-sched-" + q.IdempotencyKey}}, nil
}

func (r *scheduleDispatchRecorder) errFor(key string) error {
	if r.returnErrMap != nil {
		if err, ok := r.returnErrMap[key]; ok {
			return err
		}
	}
	return r.returnErr
}

type staticPrincipalResolver struct {
	principals map[string]identity.Principal
}

func (r staticPrincipalResolver) ResolveActivePrincipal(_ context.Context, userID string) (identity.Principal, error) {
	p, ok := r.principals[userID]
	if !ok {
		return identity.Principal{}, workspaceagent.ErrForbidden
	}
	return p, nil
}

func TestSchedulePolicyValidationAndLeanInvariants(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)

	if _, _, err := workspaceagent.ValidateScheduleInput(workspaceagent.SkybotScheduleInput{
		Name: "local", CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "check", MachineID: "local-1", Enabled: true,
	}, now); !errors.Is(err, workspaceagent.ErrScheduleCloudSandboxOnly) {
		t.Fatalf("local machine accepted: %v", err)
	}
	if _, _, err := workspaceagent.ValidateScheduleInput(workspaceagent.SkybotScheduleInput{
		Name: "too-fast-sub", CronExpr: "*/5 * * * *", Timezone: "UTC", Prompt: "check",
		ModelGatewayID: native.QwenSubscriptionGatewayID, ModelID: "qwen-plus", Enabled: true,
	}, now); !errors.Is(err, workspaceagent.ErrScheduleIntervalTooShort) {
		t.Fatalf("5-minute personal subscription schedule accepted: %v", err)
	}
	clean, nextRun, err := workspaceagent.ValidateScheduleInput(workspaceagent.SkybotScheduleInput{
		Name: "valid-sub", CronExpr: "*/15 * * * *", Timezone: "Asia/Shanghai", Prompt: "daily report",
		ModelGatewayID: native.QwenSubscriptionGatewayID, ModelID: "qwen-plus", Enabled: true, GraceSeconds: 0,
	}, now)
	if err != nil || clean.GraceSeconds != 60 || clean.RetentionKeepRuns != workspaceagent.DefaultRetentionKeepRuns || clean.CaptureMemory {
		t.Fatalf("unexpected clean schedule: (%+v, %v, %v)", clean, nextRun, err)
	}
	if workspaceagent.EffectiveIntervalSec(true, workspaceagent.EffectiveIntervalSec(true, 120)) != 900 {
		t.Fatal("EffectiveIntervalSec is not idempotent")
	}
}

func TestScheduleCatchUpCollapseSkipRunningAndDoubleReplicaClaim(t *testing.T) {
	t.Parallel()
	store := chattest.NewMemoryScheduleStore()
	base := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	sched, err := store.Create(t.Context(), "u1", "ws-1", workspaceagent.SkybotScheduleInput{
		Name: "hourly", CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "summarize", Enabled: true,
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟停机错过 4 个整点（9:00, 10:00, 11:00, 12:00）后在 12:05 恢复：只补跑 1 次且 collapsedCount = 3
	recoverAt := time.Date(2026, 12, 2, 12, 5, 0, 0, time.UTC)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var claimed []workspaceagent.ClaimedScheduleRun
	for range 2 {
		wg.Go(func() {
			got, claimErr := store.ClaimDue(t.Context(), recoverAt, 10)
			if claimErr != nil {
				t.Errorf("ClaimDue err: %v", claimErr)
				return
			}
			mu.Lock()
			claimed = append(claimed, got...)
			mu.Unlock()
		})
	}
	wg.Wait()
	if len(claimed) != 1 || claimed[0].Run.CollapsedCount != 3 {
		t.Fatalf("expected exactly 1 collapsed claim with collapsedCount=3, got %+v", claimed)
	}
	// 在前一次运行仍处于 claimed/running 时，下一次 13:00 到期必须 skip_if_running（Orca #19855）
	overlap, err := store.ClaimDue(t.Context(), time.Date(2026, 12, 2, 13, 1, 0, 0, time.UTC), 10)
	if err != nil || len(overlap) != 0 {
		t.Fatalf("overlap run should be skipped while previous run active: (%+v, %v)", overlap, err)
	}
	runs, err := store.ListRuns(t.Context(), "u1", "ws-1", sched.ID, 10)
	if err != nil || len(runs) != 2 || runs[0].Status != workspaceagent.ScheduleRunSkippedRunning {
		t.Fatalf("expected skipped_running run recorded, got %+v, %v", runs, err)
	}
}

func TestSchedulePollerStaleGenerationRevokedAuthAndMemorySuppression(t *testing.T) {
	t.Parallel()
	store := chattest.NewMemoryScheduleStore()
	recorder := &scheduleDispatchRecorder{}
	principals := staticPrincipalResolver{principals: map[string]identity.Principal{
		"u1": {SubjectID: "u1", Status: identity.UserActive, WorkspaceIDs: []string{"ws-1"}},
	}}
	poller, err := workspaceagent.NewSkybotSchedulePoller(store, recorder, principals)
	if err != nil {
		t.Fatal(err)
	}
	(*poller.MaxJitterPtrForTest()) = 0
	base := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	(*poller.NowPtrForTest()) = func() time.Time { return time.Date(2026, 12, 2, 9, 1, 0, 0, time.UTC) }

	// 1. 正常项目主会话定时派发：必须走 SubmitMainInput 且默认关闭长期记忆写入
	s1, err := store.Create(t.Context(), "u1", "ws-1", workspaceagent.SkybotScheduleInput{
		Name: "proj-check", ProjectID: "proj-1", ConversationID: "conv-main-1",
		CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "check repo", Enabled: true,
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	count, err := poller.RunOnce(t.Context(), 10)
	if err != nil || count != 1 || len(recorder.mainCalls) != 1 || !recorder.mainCalls[0].SuppressMemoryCapture {
		t.Fatalf("expected 1 SubmitMainInput with SuppressMemoryCapture=true: count=%d err=%v calls=%+v", count, err, recorder.mainCalls)
	}
	// 受理后在 Turn 完成前应保持 running，先模拟完成以便后续手动触发
	if active, activeErr := store.ActiveRunForSchedule(t.Context(), "u1", "ws-1", s1.ID); activeErr != nil || active.Status != workspaceagent.ScheduleRunRunning {
		t.Fatalf("expected active running run after dispatch: (%+v, %v)", active, activeErr)
	} else if finErr := store.FinalizeRun(t.Context(), active.ID, workspaceagent.ScheduleRunFinalize{
		Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeFinding, TriageState: workspaceagent.ScheduleTriagePendingReview, FinishedAt: base.Add(time.Hour + 2*time.Minute),
	}); finErr != nil {
		t.Fatal(finErr)
	}

	// 2. 抢占后、派发前用户改了规则（generation 递增）：旧触发必须标记 skipped_stale，绝不派发
	manual, err := store.ClaimManual(t.Context(), "u1", "ws-1", s1.ID, base.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Update(t.Context(), "u1", "ws-1", s1.ID, workspaceagent.SkybotScheduleInput{
		Name: "proj-check-v2", ProjectID: "proj-1", ConversationID: "conv-main-1",
		CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "updated prompt", Enabled: true,
	}, base.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	poller.DispatchClaimed(t.Context(), manual)
	runs, _ := store.ListRuns(t.Context(), "u1", "ws-1", s1.ID, 10)
	if len(runs) == 0 || runs[0].Status != workspaceagent.ScheduleRunSkippedStale || len(recorder.mainCalls) != 1 {
		t.Fatalf("stale generation was not skipped: runs=%+v calls=%d", runs, len(recorder.mainCalls))
	}

	// 3. 个人订阅失效：显式记录 schedule.auth_revoked，绝不静默降级平台模型
	recorder.returnErr = workspaceagent.ErrSandboxSubscriptionUnavailable
	manual2, err := store.ClaimManual(t.Context(), "u1", "ws-1", s1.ID, base.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	poller.DispatchClaimed(t.Context(), manual2)
	runs, _ = store.ListRuns(t.Context(), "u1", "ws-1", s1.ID, 10)
	if runs[0].Status != workspaceagent.ScheduleRunFailed || runs[0].ErrorCode != "schedule.auth_revoked" {
		t.Fatalf("expected schedule.auth_revoked, got %+v", runs[0])
	}
}

func TestSuppressMemoryCaptureSkipsOutboxOnComplete(t *testing.T) {
	t.Parallel()
	repo := chattest.NewMemoryRepository()
	svc, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	sampleModel := workspaceagent.ModelLock{
		GatewayID: "gw-1", GatewayRevision: 1, CredentialRevision: 1,
		ProviderID: "openai", ModelID: "m1", LogicalModel: "m1",
		Protocol: "openai-responses", BaseURL: "https://model.example.invalid/v1",
	}
	const snapSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	accepted, err := svc.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "ws-1", UserID: "u1", Text: "scheduled check", IdempotencyKey: "sched-memory-off",
		PersonalMemorySnapshotID: "snap-1", PersonalMemorySnapshotSHA256: snapSHA,
		ConversationType: workspaceagent.ConversationTypeAgentSession, WorkMode: workspaceagent.WorkModeDefault, ActionMode: workspaceagent.ActionModeAutomatic,
		Model: sampleModel, CreateConversation: true, SuppressMemoryCapture: true,
	})
	if err != nil || !accepted.Turn.SuppressMemoryCapture {
		t.Fatalf("StartTurn suppressed = (%+v, %v)", accepted.Turn, err)
	}
	lease, err := repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-1", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatalf("Claim = %v", err)
	}
	msg := workspaceagent.Message{ID: "msg-a1", Role: "assistant", Text: "all green", CreatedAt: time.Now().UTC()}
	if _, _, err = repo.Apply(t.Context(), lease, workspaceagent.Update{
		Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, AssistantMessage: &msg, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded, Data: []byte(`{}`)},
	}); err != nil {
		t.Fatal(err)
	}
	deliveries, err := repo.ClaimMemoryEvidence(t.Context(), "relay-1", 10, time.Minute, time.Now().UTC().Add(time.Minute))
	if err != nil || len(deliveries) != 0 {
		t.Fatalf("suppressed turn leaked into memory evidence outbox: %+v, %v", deliveries, err)
	}
	// 对照：未抑制的普通对话完成时必须正常写入 MemoryEvidenceOutbox
	normal, err := svc.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "ws-1", UserID: "u1", Text: "normal chat", IdempotencyKey: "normal-memory-on",
		PersonalMemorySnapshotID: "snap-1", PersonalMemorySnapshotSHA256: snapSHA,
		ConversationType: workspaceagent.ConversationTypeAgentSession, WorkMode: workspaceagent.WorkModeDefault, ActionMode: workspaceagent.ActionModeAutomatic,
		Model: sampleModel, CreateConversation: true, SuppressMemoryCapture: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	lease2, err := repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker-1", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatalf("Claim normal = %v", err)
	}
	msg2 := workspaceagent.Message{ID: "msg-a2", Role: "assistant", Text: "noted", CreatedAt: time.Now().UTC()}
	if _, _, err = repo.Apply(t.Context(), lease2, workspaceagent.Update{
		Disposition: workspaceagent.Complete, ExpectedRevision: lease2.Turn.Revision, AssistantMessage: &msg2, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded, Data: []byte(`{}`)},
	}); err != nil {
		t.Fatal(err)
	}
	deliveries2, err := repo.ClaimMemoryEvidence(t.Context(), "relay-1", 10, time.Minute, time.Now().UTC().Add(time.Minute))
	if err != nil || len(deliveries2) != 1 || deliveries2[0].TurnID != normal.Turn.ID {
		t.Fatalf("normal turn did not enqueue memory evidence: %+v, %v", deliveries2, err)
	}
}

func FuzzSchedulePolicyAndCron(f *testing.F) {
	f.Add("*/15 * * * *", "UTC", 30, true)
	f.Add("0 9 * * 1-5", "Asia/Shanghai", 120, false)
	f.Add("* * * * *", "UTC", 0, true)
	f.Add("invalid cron", "Invalid/Zone", -10, false)
	f.Fuzz(func(t *testing.T, expr, tz string, grace int, isSub bool) {
		if workspaceagent.EffectiveGraceSec(grace) < workspaceagent.MinGraceWindowSec {
			t.Fatalf("grace below floor for %d", grace)
		}
		if workspaceagent.EffectiveIntervalSec(isSub, grace) < workspaceagent.APIKeyMinIntervalSec {
			t.Fatalf("interval below 60s for %d", grace)
		}
		if isSub && workspaceagent.EffectiveIntervalSec(true, grace) < workspaceagent.SubscriptionMinIntervalSec {
			t.Fatalf("subscription interval below 900s for %d", grace)
		}
		spec, err := automation.ParseCron(expr)
		if err != nil {
			return
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			loc = time.UTC
		}
		start := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
		next, collapsed, ok := workspaceagent.ComputeCatchUp(spec, loc, start, start.Add(6*time.Hour))
		if ok && !next.After(start.Add(6*time.Hour)) {
			t.Fatalf("nextRunAt %v not after now", next)
		}
		if collapsed < 0 {
			t.Fatalf("negative collapsed count %d", collapsed)
		}
	})
}

func BenchmarkScheduleClaimDue1000(b *testing.B) {
	base := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	for b.Loop() {
		b.StopTimer()
		store := chattest.NewMemoryScheduleStore()
		for i := range 1000 {
			_, _ = store.Create(b.Context(), fmt.Sprintf("u-%d", i%50), "ws-1", workspaceagent.SkybotScheduleInput{
				Name: fmt.Sprintf("sched-%d", i), CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "ping", Enabled: true,
			}, base)
		}
		b.StartTimer()
		claimed, err := store.ClaimDue(b.Context(), base.Add(2*time.Hour), 32)
		if err != nil || len(claimed) != 32 {
			b.Fatalf("ClaimDue = (%d, %v)", len(claimed), err)
		}
	}
}

func TestScheduleMainDispatchRejectedOrUnknown(t *testing.T) {
	t.Parallel()
	store := chattest.NewMemoryScheduleStore()
	recorder := &scheduleDispatchRecorder{}
	principals := staticPrincipalResolver{principals: map[string]identity.Principal{"u": {SubjectID: "u", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}}}
	poller, err := workspaceagent.NewSkybotSchedulePoller(store, recorder, principals)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sched, err := store.Create(t.Context(), "u", "ws", workspaceagent.SkybotScheduleInput{Name: "check", ProjectID: "p", ConversationID: "main", CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "check", Enabled: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		err  error
		code string
	}{
		{workspaceagent.ErrMainInputConfiguration, "schedule.main_input_configuration"},
		{workspaceagent.ErrMainInputUnsupported, "schedule.main_input_unsupported"},
		{context.DeadlineExceeded, ""},
	} {
		recorder.returnErr = tc.err
		claim, claimErr := store.ClaimManual(t.Context(), "u", "ws", sched.ID, now.Add(time.Duration(i)*time.Minute))
		if claimErr != nil {
			t.Fatal(claimErr)
		}
		poller.DispatchClaimed(t.Context(), claim)
		runs, listErr := store.ListRuns(t.Context(), "u", "ws", sched.ID, 10)
		if listErr != nil || len(runs) == 0 || runs[0].ErrorCode != tc.code || (runs[0].Status == workspaceagent.ScheduleRunFailed) != (tc.code != "") {
			t.Fatalf("outcome %v: %+v, %v", tc.err, runs, listErr)
		}
	}
	if _, err = store.ClaimManual(t.Context(), "u", "ws", sched.ID, now.Add(time.Hour)); !errors.Is(err, workspaceagent.ErrScheduleConflict) {
		t.Fatalf("ambiguous dispatch unlocked: %v", err)
	}
}
