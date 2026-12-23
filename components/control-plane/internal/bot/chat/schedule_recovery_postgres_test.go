package workspaceagent_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type scheduleRecoveryInspector struct {
	turns     map[string]workspaceagent.Turn
	seen      map[string]int
	cancels   []workspaceagent.CancelTurnRequest
	cancelErr error
}

func (i *scheduleRecoveryInspector) GetConversation(_ context.Context, _ identity.Principal, _, conversationID string) (workspaceagent.ConversationDetail, error) {
	i.seen[conversationID]++
	return workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{i.turns[conversationID]}}, nil
}

func (i *scheduleRecoveryInspector) CancelTurn(_ context.Context, _ identity.Principal, request workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error) {
	i.cancels = append(i.cancels, request)
	if i.cancelErr != nil {
		return workspaceagent.Turn{}, workspaceagent.Event{}, i.cancelErr
	}
	turn := i.turns[request.ConversationID]
	if turn.Revision != request.ExpectedRevision {
		return workspaceagent.Turn{}, workspaceagent.Event{}, workspaceagent.ErrConflict
	}
	turn.Status = workspaceagent.TurnCanceled
	turn.Revision++
	return turn, workspaceagent.Event{Type: workspaceagent.EventTurnCanceled}, nil
}

func TestPostgresScheduleReconcileFairAcrossTwoBatches(t *testing.T) {
	_, pool, workspaceID, userID := newPostgresFixture(t, "schedule-fair")
	store, err := workspaceagent.NewPostgresScheduleStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	inspector := &scheduleRecoveryInspector{turns: map[string]workspaceagent.Turn{}, seen: map[string]int{}}
	principals := staticPrincipalResolver{principals: map[string]identity.Principal{
		userID: {SubjectID: userID, Status: identity.UserActive, WorkspaceIDs: []string{workspaceID}},
	}}
	reconciler, err := workspaceagent.NewSkybotScheduleRunReconciler(store, principals, nil, inspector)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-2 * time.Hour)
	for n := range 65 {
		at := start.Add(time.Duration(n) * time.Second)
		sched, err := store.Create(t.Context(), userID, workspaceID, workspaceagent.SkybotScheduleInput{
			Name: "fair", CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "check", Enabled: true,
		}, at)
		if err != nil {
			t.Fatal(err)
		}
		run, err := store.ClaimManual(t.Context(), userID, workspaceID, sched.ID, at)
		if err != nil {
			t.Fatal(err)
		}
		conv, turn := fmt.Sprintf("conv-%d", n), fmt.Sprintf("turn-%d", n)
		inspector.turns[conv] = workspaceagent.Turn{ID: turn, Status: workspaceagent.TurnRunning, Revision: 1}
		if err = store.MarkRunDispatched(t.Context(), run.Run.ID, workspaceagent.ScheduleRunRunning, conv, turn, "message-"+turn, 0, at); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := reconciler.ReconcileOnce(t.Context(), 64); err != nil {
			t.Fatal(err)
		}
	}
	if len(inspector.seen) != 65 {
		t.Fatalf("two batches visited %d of 65 runs", len(inspector.seen))
	}
}

func TestPostgresScheduleCancelRequiresConfirmationAndSpareSharedTurn(t *testing.T) {
	_, pool, workspaceID, userID := newPostgresFixture(t, "schedule-cancel")
	store, err := workspaceagent.NewPostgresScheduleStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	inspector := &scheduleRecoveryInspector{
		turns: map[string]workspaceagent.Turn{}, seen: map[string]int{}, cancelErr: errors.New("lost response"),
	}
	principals := staticPrincipalResolver{principals: map[string]identity.Principal{
		userID: {SubjectID: userID, Status: identity.UserActive, WorkspaceIDs: []string{workspaceID}},
	}}
	reconciler, err := workspaceagent.NewSkybotScheduleRunReconciler(store, principals, nil, inspector)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-2 * time.Minute)
	now := start.Add(3 * time.Minute)
	*reconciler.NowPtrForTest() = func() time.Time { return now }
	maxDuration := 60
	for _, shared := range []bool{false, true} {
		conv, turn := fmt.Sprintf("conv-%t", shared), fmt.Sprintf("turn-%t", shared)
		input := workspaceagent.SkybotScheduleInput{
			Name: conv, CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "check", Enabled: true, MaxDurationSeconds: &maxDuration,
		}
		if shared {
			input.ProjectID, input.ConversationID = "project-shared", conv
		}
		sched, err := store.Create(t.Context(), userID, workspaceID, input, start)
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := store.ClaimManual(t.Context(), userID, workspaceID, sched.ID, start)
		if err != nil {
			t.Fatal(err)
		}
		inspector.turns[conv] = workspaceagent.Turn{ID: turn, Status: workspaceagent.TurnRunning, Revision: 7}
		if err = store.MarkRunDispatched(t.Context(), claimed.Run.ID, workspaceagent.ScheduleRunRunning, conv, turn, "message-"+turn, 0, start); err != nil {
			t.Fatal(err)
		}
		if _, err := reconciler.ReconcileOnce(t.Context(), 64); err != nil {
			t.Fatal(err)
		}
		runs, err := store.ListRuns(t.Context(), userID, workspaceID, sched.ID, 1)
		if err != nil || len(runs) != 1 {
			t.Fatalf("run results = %+v, %v", runs, err)
		}
		if len(inspector.cancels) != 1 || inspector.cancels[0].ExpectedRevision != 7 || inspector.cancels[0].ConversationID != "conv-false" {
			t.Fatalf("cancel requests = %+v", inspector.cancels)
		}
		if !shared && (runs[0].Status != workspaceagent.ScheduleRunRunning || runs[0].FinishedAt != nil) {
			t.Fatalf("unconfirmed cancellation finished: %+v", runs[0])
		}
		if shared {
			continue
		}
		inspector.cancelErr = nil
		observed := inspector.turns[conv]
		observed.Revision = 9
		inspector.turns[conv] = observed
		now = now.Add(2 * time.Minute)
		if _, err := reconciler.ReconcileOnce(t.Context(), 64); err != nil {
			t.Fatal(err)
		}
		runs, err = store.ListRuns(t.Context(), userID, workspaceID, sched.ID, 1)
		if err != nil || len(runs) != 1 || runs[0].Status != workspaceagent.ScheduleRunFailed || runs[0].ErrorCode != "schedule.max_duration_exceeded" {
			t.Fatalf("confirmed cancellation = %+v, %v", runs, err)
		}
		if len(inspector.cancels) != 2 || inspector.cancels[1].ExpectedRevision != 9 {
			t.Fatalf("cancellation retry revision requests = %+v", inspector.cancels)
		}
		inspector.cancels = inspector.cancels[:1]
	}
}

type scheduleReconciliationDispatch struct {
	scheduleRecoveryInspector
	accepted map[string]workspaceagent.Acceptance
	lookups  []string
	submits  []string
}

func (f *scheduleReconciliationDispatch) FindScheduleAcceptance(_ context.Context, _ identity.Principal, run workspaceagent.SkybotScheduleRun) (workspaceagent.Acceptance, bool, error) {
	f.lookups = append(f.lookups, run.IdempotencyKey)
	if accepted, ok := f.accepted[run.IdempotencyKey]; ok {
		return accepted, false, nil
	}
	return workspaceagent.Acceptance{}, false, workspaceagent.ErrNotFound
}

func (f *scheduleReconciliationDispatch) SubmitMainInput(ctx context.Context, p identity.Principal, q workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error) {
	return f.SubmitTurn(ctx, p, q)
}

func (f *scheduleReconciliationDispatch) SubmitTurn(_ context.Context, _ identity.Principal, q workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error) {
	f.submits = append(f.submits, q.IdempotencyKey)
	f.accepted[q.IdempotencyKey] = workspaceagent.Acceptance{
		Conversation: workspaceagent.Conversation{ID: "conv-" + q.IdempotencyKey},
		Turn:         workspaceagent.Turn{ID: "turn-" + q.IdempotencyKey, Status: workspaceagent.TurnRunning},
	}
	return workspaceagent.Acceptance{}, context.DeadlineExceeded
}

func TestPostgresScheduleRecoversClaimAndLooksUpOriginalDispatch(t *testing.T) {
	_, pool, workspaceID, userID := newPostgresFixture(t, "schedule-recovery")
	store, err := workspaceagent.NewPostgresScheduleStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := &scheduleReconciliationDispatch{
		scheduleRecoveryInspector: scheduleRecoveryInspector{turns: map[string]workspaceagent.Turn{}, seen: map[string]int{}},
		accepted:                  map[string]workspaceagent.Acceptance{},
	}
	principals := staticPrincipalResolver{principals: map[string]identity.Principal{
		userID: {SubjectID: userID, Status: identity.UserActive, WorkspaceIDs: []string{workspaceID}},
	}}
	poller, err := workspaceagent.NewSkybotSchedulePoller(store, dispatch, principals)
	if err != nil {
		t.Fatal(err)
	}
	reconciler, err := workspaceagent.NewSkybotScheduleRunReconciler(store, principals, nil, dispatch)
	if err != nil {
		t.Fatal(err)
	}
	if err := reconciler.SetDispatchRecovery(nil); err == nil {
		t.Fatal("missing dispatch recovery accepted")
	}
	if err := reconciler.SetDispatchRecovery(poller); err != nil {
		t.Fatal(err)
	}
	if err := reconciler.SetDispatchRecovery(poller); err == nil {
		t.Fatal("duplicate dispatch recovery accepted")
	}
	start := time.Now().UTC().Truncate(time.Second)
	now := start
	*reconciler.NowPtrForTest() = func() time.Time { return now }
	*poller.NowPtrForTest() = func() time.Time { return now }

	createClaim := func(name string) workspaceagent.ClaimedScheduleRun {
		t.Helper()
		item, err := store.Create(t.Context(), userID, workspaceID, workspaceagent.SkybotScheduleInput{
			Name: name, CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "check", Enabled: true,
		}, start)
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := store.ClaimManual(t.Context(), userID, workspaceID, item.ID, start)
		if err != nil {
			t.Fatal(err)
		}
		return claimed
	}
	readActive := func(claim workspaceagent.ClaimedScheduleRun) workspaceagent.SkybotScheduleRun {
		t.Helper()
		run, err := store.ActiveRunForSchedule(t.Context(), userID, workspaceID, claim.Schedule.ID)
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	unstarted, legacy, sentWithoutReceipt := createClaim("claim lost"), createClaim("legacy claim"), createClaim("unknown dispatch")
	if _, err := pool.Exec(t.Context(), `UPDATE skybot_schedule_runs SET schedule_snapshot=NULL,next_check_at=NULL WHERE id=$1`, legacy.Run.ID); err != nil {
		t.Fatal(err)
	}
	if began, err := store.BeginRunDispatch(t.Context(), sentWithoutReceipt.Run.ID, 13, start); err != nil || !began {
		t.Fatalf("start dispatch = %t, %v", began, err)
	}

	if _, err := reconciler.ReconcileOnce(t.Context(), 64); err != nil {
		t.Fatal(err)
	}
	if len(dispatch.submits) != 0 {
		t.Fatalf("dispatched before initial lease expired: %+v", dispatch.submits)
	}
	if run := readActive(legacy); run.ErrorCode != "schedule.dispatch_outcome_unknown" || run.FinishedAt != nil || run.TriageState != workspaceagent.ScheduleTriagePendingReview {
		t.Fatalf("legacy claim without receipt = %+v", run)
	}

	now = start.Add(2 * time.Minute)
	if _, err := reconciler.ReconcileOnce(t.Context(), 64); err != nil {
		t.Fatal(err)
	}
	if len(dispatch.submits) != 1 || dispatch.submits[0] != unstarted.Run.IdempotencyKey {
		t.Fatalf("recovery dispatches = %+v, want only original claim key %q", dispatch.submits, unstarted.Run.IdempotencyKey)
	}
	if run := readActive(sentWithoutReceipt); run.ErrorCode != "schedule.dispatch_outcome_unknown" || run.FinishedAt != nil {
		t.Fatalf("started claim with unavailable receipt = %+v", run)
	}

	now = start.Add(4 * time.Minute)
	if _, err := reconciler.ReconcileOnce(t.Context(), 64); err != nil {
		t.Fatal(err)
	}
	if run := readActive(unstarted); run.Status != workspaceagent.ScheduleRunRunning || run.TurnID != "turn-"+unstarted.Run.IdempotencyKey || len(dispatch.submits) != 1 {
		t.Fatalf("lost reply should reconcile from the original acceptance: run=%+v submits=%+v", run, dispatch.submits)
	}
	if _, err := store.ClaimManual(t.Context(), userID, workspaceID, sentWithoutReceipt.Schedule.ID, now); !errors.Is(err, workspaceagent.ErrScheduleConflict) {
		t.Fatalf("unconfirmed dispatch released schedule overlap guard: %v", err)
	}
	foundLookup := false
	for _, key := range dispatch.lookups {
		foundLookup = foundLookup || key == unstarted.Run.IdempotencyKey
	}
	if !foundLookup {
		t.Fatalf("did not inspect original acceptance key: %+v", dispatch.lookups)
	}
}

func TestPostgresScheduleReportFencesSharedInputAndTerminalResult(t *testing.T) {
	_, pool, workspaceID, userID := newPostgresFixture(t, "schedule-shared-report")
	store, err := workspaceagent.NewPostgresScheduleStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	claimInput := func(message string) (workspaceagent.SkybotSchedule, workspaceagent.ScheduleRunReportSource) {
		t.Helper()
		sched, err := store.Create(t.Context(), userID, workspaceID, workspaceagent.SkybotScheduleInput{
			Name: "shared report", CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "check",
			ProjectID: "shared-project", ConversationID: "shared-conversation", Enabled: true,
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := store.ClaimManual(t.Context(), userID, workspaceID, sched.ID, now)
		if err != nil {
			t.Fatal(err)
		}
		source := workspaceagent.ScheduleRunReportSource{
			RunID: claimed.Run.ID, UserID: userID, WorkspaceID: workspaceID,
			ConversationID: "shared-conversation", TurnID: "shared-turn", MessageID: message,
		}
		if err = store.MarkRunDispatched(t.Context(), source.RunID, workspaceagent.ScheduleRunRunning, source.ConversationID, source.TurnID, source.MessageID, 0, now); err != nil {
			t.Fatal(err)
		}
		return sched, source
	}
	_, first := claimInput("first-input")
	secondSchedule, second := claimInput("second-input")
	report := workspaceagent.ScheduleRunReport{Outcome: workspaceagent.ScheduleOutcomeFinding, Title: "explicit report", Summary: "first result"}
	scopeOfWrongInput := first
	scopeOfWrongInput.RunID = second.RunID
	if _, err = store.RecordRunReport(t.Context(), scopeOfWrongInput, report, now); !errors.Is(err, workspaceagent.ErrScheduleNotFound) {
		t.Fatalf("cross-input report accepted: %v", err)
	}
	if _, err = store.RecordRunReport(t.Context(), first, report, now); err != nil {
		t.Fatal(err)
	}
	firstReadAt := now.Add(time.Minute)
	if _, err = store.MarkRunRead(t.Context(), userID, workspaceID, first.RunID, true, firstReadAt); err != nil {
		t.Fatal(err)
	}
	staleFallback := workspaceagent.ScheduleRunFinalize{
		Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeFinding,
		InboxTitle: "terminal Turn", InboxSummary: "stale fallback", FinishedAt: now.Add(time.Hour),
	}
	if err = store.FinalizeRun(t.Context(), first.RunID, staleFallback); err != nil {
		t.Fatal(err)
	}
	replayed, err := store.RecordRunReport(t.Context(), first, report, now.Add(time.Hour))
	if err != nil || replayed.InboxSummary != report.Summary || replayed.TriageState != workspaceagent.ScheduleTriageRead ||
		replayed.ReadAt == nil || !replayed.ReadAt.Equal(firstReadAt) || replayed.FinishedAt == nil || !replayed.FinishedAt.Equal(now) {
		t.Fatalf("stale fallback and repeat report changed terminal state: %+v, %v", replayed, err)
	}
	late := report
	late.Summary = "late report"
	if _, err = store.RecordRunReport(t.Context(), first, late, now); !errors.Is(err, workspaceagent.ErrScheduleConflict) {
		t.Fatalf("late terminal report = %v", err)
	}
	withoutInput := second
	withoutInput.MessageID = ""
	if _, err = store.RecordRunReport(t.Context(), withoutInput, report, now); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("unbound legacy report = %v", err)
	}
	_, legacy := claimInput("")
	legacy.MessageID = "unattested-legacy-message"
	if _, err = store.RecordRunReport(t.Context(), legacy, report, now); !errors.Is(err, workspaceagent.ErrScheduleNotFound) {
		t.Fatalf("unattested legacy run accepted a report: %v", err)
	}
	if run, err := store.ActiveRunForSchedule(t.Context(), userID, workspaceID, secondSchedule.ID); err != nil || run.ID != second.RunID {
		t.Fatalf("first report changed another input's run: %+v, %v", run, err)
	}

	fallback := workspaceagent.ScheduleRunFinalize{
		Status: workspaceagent.ScheduleRunCompleted, Outcome: workspaceagent.ScheduleOutcomeFinding,
		InboxTitle: "terminal Turn", InboxSummary: "fallback result", FinishedAt: now.Add(time.Second),
	}
	genericDone := make(chan error, 1)
	begin := make(chan struct{})
	go func() {
		<-begin
		genericDone <- store.FinalizeRun(t.Context(), second.RunID, fallback)
	}()
	close(begin)
	_, reportErr := store.RecordRunReport(t.Context(), second, report, now)
	if err := <-genericDone; err != nil {
		t.Fatal(err)
	}
	persisted, err := store.MarkRunRead(t.Context(), userID, workspaceID, second.RunID, true, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	verifyScheduleReportWinner(t, persisted, reportErr, report, fallback)
	if err = store.FinalizeRun(t.Context(), second.RunID, fallback); err != nil {
		t.Fatal(err)
	}
	after, err := store.ListRuns(t.Context(), userID, workspaceID, secondSchedule.ID, 1)
	if err != nil || len(after) != 1 {
		t.Fatalf("read terminal run = %+v, %v", after, err)
	}
	if after[0].InboxSummary != persisted.InboxSummary || after[0].TriageState != workspaceagent.ScheduleTriageRead ||
		after[0].ReadAt == nil || !after[0].ReadAt.Equal(*persisted.ReadAt) || !after[0].FinishedAt.Equal(*persisted.FinishedAt) {
		t.Fatalf("generic replay overwrote terminal evidence or manual read state: %+v", after[0])
	}
}

func verifyScheduleReportWinner(t *testing.T, run workspaceagent.SkybotScheduleRun, reportErr error, report workspaceagent.ScheduleRunReport, fallback workspaceagent.ScheduleRunFinalize) {
	t.Helper()
	if run.Status != workspaceagent.ScheduleRunCompleted || run.ReadAt == nil || run.FinishedAt == nil {
		t.Fatalf("run lacks terminal and read evidence: %+v", run)
	}
	switch {
	case reportErr == nil && run.InboxSummary == report.Summary:
	case errors.Is(reportErr, workspaceagent.ErrScheduleConflict) && run.InboxSummary == fallback.InboxSummary:
	default:
		t.Fatalf("persisted terminal result %q disagrees with report receipt %v", run.InboxSummary, reportErr)
	}
}

func TestPostgresExplicitRunOfPausedSchedule(t *testing.T) {
	_, pool, ws, user := newPostgresFixture(t, "paused-manual")
	db, err := workspaceagent.NewPostgresScheduleStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	before := time.Now().UTC().Truncate(time.Hour)
	input := workspaceagent.SkybotScheduleInput{Name: "paused", CronExpr: "0 * * * *", Timezone: "UTC", Prompt: "check", Enabled: false}
	paused, err := db.Create(ctx, user, ws, input, before)
	if err != nil {
		t.Fatal(err)
	}
	manual, err := db.ClaimManual(ctx, user, ws, paused.ID, before)
	if err != nil {
		t.Fatal(err)
	}
	recorder := &scheduleDispatchRecorder{}
	principals := staticPrincipalResolver{principals: map[string]identity.Principal{user: {SubjectID: user, Status: identity.UserActive, WorkspaceIDs: []string{ws}}}}
	poller, err := workspaceagent.NewSkybotSchedulePoller(db, recorder, principals)
	if err != nil {
		t.Fatal(err)
	}
	poller.DispatchClaimed(ctx, manual)
	if len(recorder.turnCalls) != 1 {
		t.Fatal("manual dispatch blocked while paused")
	}
	input.Enabled = true
	active, err := db.Create(ctx, user, ws, input, before)
	if err != nil {
		t.Fatal(err)
	}
	after := before.Add(65 * time.Minute)
	automatic, err := db.ClaimDue(ctx, after, 10)
	if err != nil || len(automatic) != 1 {
		t.Fatalf("due: %v %d", err, len(automatic))
	}
	input.Enabled = false
	if _, err = db.Update(ctx, user, ws, active.ID, input, after); err != nil {
		t.Fatal(err)
	}
	if started, beginErr := db.BeginRunDispatch(ctx, automatic[0].Run.ID, 1, after); beginErr != nil || started {
		t.Fatalf("stale automatic dispatch %t %v", started, beginErr)
	}
	poller.DispatchClaimed(ctx, automatic[0])
	if len(recorder.turnCalls) != 1 {
		t.Fatal("automatic claim survived pause")
	}
}
