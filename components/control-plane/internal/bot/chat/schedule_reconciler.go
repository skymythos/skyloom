package workspaceagent

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	defaultReconcileInterval  = 20 * time.Second
	defaultReconcileBatchSize = 64
	defaultWakeGraceTimeout   = wakeWorkerMaxWait + time.Minute
)

// ScheduleTurnInspector 为对账器提供只读会话查看和可选上限触发时的取消能力。
type ScheduleTurnInspector interface {
	GetConversation(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (ConversationDetail, error)
	CancelTurn(ctx context.Context, principal identity.Principal, request CancelTurnRequest) (Turn, Event, error)
}

// SkybotScheduleRunReconciler 定期对账运行中的定时任务，保障 24h+ 长程任务不误杀、
// CP 滚动重启后不丢结果、以及沙箱失活后按心跳超时释放重叠锁。
// 只读探测绝不唤醒已休眠沙箱。
type SkybotScheduleRunReconciler struct {
	store            SkybotScheduleStore
	principals       PrincipalResolver
	coordinator      SandboxEnvironmentCoordinator
	inspector        ScheduleTurnInspector
	poller           *SkybotSchedulePoller
	interval         time.Duration
	heartbeatTimeout time.Duration
	wakeGrace        time.Duration
	now              func() time.Time
}

// NewSkybotScheduleRunReconciler 创建定时任务运行态对账器。
func NewSkybotScheduleRunReconciler(store SkybotScheduleStore, principals PrincipalResolver, coordinator SandboxEnvironmentCoordinator, inspector ScheduleTurnInspector) (*SkybotScheduleRunReconciler, error) {
	if store == nil || principals == nil || inspector == nil {
		return nil, ErrInvalid
	}
	return &SkybotScheduleRunReconciler{
		store:            store,
		principals:       principals,
		coordinator:      coordinator,
		inspector:        inspector,
		interval:         defaultReconcileInterval,
		heartbeatTimeout: DefaultScheduleHeartbeatTimeout,
		wakeGrace:        defaultWakeGraceTimeout,
		now:              func() time.Time { return time.Now().UTC() },
	}, nil
}

// Run 持续执行定时任务运行态对账直到上下文取消。
func (r *SkybotScheduleRunReconciler) Run(ctx context.Context) {
	if r == nil {
		return
	}
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = r.ReconcileOnce(ctx, defaultReconcileBatchSize)
		}
	}
}

func (r *SkybotScheduleRunReconciler) SetDispatchRecovery(poller *SkybotSchedulePoller) error {
	if r == nil || poller == nil || r.poller != nil {
		return ErrInvalid
	}
	r.poller = poller
	return nil
}

// ReconcileOnce 扫描一批活跃运行记录并逐条对账收敛。
func (r *SkybotScheduleRunReconciler) ReconcileOnce(ctx context.Context, limit int) (int, error) {
	runs, err := r.store.ClaimRunsForCheck(ctx, r.now(), limit)
	if err != nil || len(runs) == 0 {
		return 0, err
	}
	for _, run := range runs {
		if ctx.Err() != nil {
			break
		}
		r.reconcileRun(ctx, run)
	}
	return len(runs), ctx.Err()
}

func (r *SkybotScheduleRunReconciler) finalizeRun(ctx context.Context, runID string, fin ScheduleRunFinalize) {
	if err := r.store.FinalizeRun(ctx, runID, fin); err != nil {
		slog.Warn("skybot schedule finalize run failed", "runId", runID, "errorCode", fin.ErrorCode, "error", err)
	}
}

func (r *SkybotScheduleRunReconciler) reconcileRun(ctx context.Context, run SkybotScheduleRun) {
	now := r.now()
	if run.Status == ScheduleRunClaimed && schedule.DispatchAfterClaim(run.ScheduleSnapshot != nil, run.DispatchStartedAt) == schedule.DispatchUnstarted {
		switch {
		case run.CancelRequestedAt != nil:
			r.finalizeRun(ctx, run.ID, canceledScheduleRun(run, false, now))
		case r.poller != nil:
			r.poller.DispatchClaimed(ctx, ClaimedScheduleRun{Schedule: *run.ScheduleSnapshot, Run: run})
		}
		return
	}
	principal, err := r.principals.ResolveActivePrincipal(ctx, run.UserID)
	if err != nil || !schedulePrincipalMatches(principal, run) {
		r.markRunNeedsReview(ctx, run.ID, "schedule.authorization_unavailable", "暂时无法以所有者身份核对本次定时任务，运行结果仍待确认。")
		return
	}
	if run.Status == ScheduleRunClaimed {
		r.recoverScheduleReceipt(ctx, principal, run, now)
		return
	}
	sched := run.ScheduleSnapshot
	if sched == nil {
		latest, err := r.store.GetByID(ctx, run.ScheduleID)
		if err != nil {
			r.markRunNeedsReview(ctx, run.ID, "schedule.definition_unavailable", "无法读取历史计划配置，定时任务结果仍待确认。")
			return
		}
		if latest.Generation != run.Generation {
			latest.MaxDurationSeconds = nil
		}
		sched = &latest
	}
	if EvaluateRunHealth(true, run.StartedAt, now, now, r.heartbeatTimeout, sched.MaxDurationSeconds) == RunHealthCapExceeded && run.CancelRequestedAt == nil {
		requested, err := r.store.RequestRunCancellation(ctx, run.ID, schedule.CancelForDuration, now)
		if err != nil {
			slog.Warn("定时任务取消请求写入失败", "runId", run.ID, "error", err)
			return
		}
		run = requested
	}
	if run.CancelRequestedAt != nil {
		confirmed, err := settleScheduleCancellation(ctx, r.store, r.inspector, principal, run, now)
		if err != nil {
			slog.Warn("记录定时任务取消回执失败", "runId", run.ID, "error", err)
		}
		if confirmed {
			return
		}
	}
	if (scheduleTargetsMainInput(*sched) || run.ScheduleSnapshot == nil) && r.reconcileScheduleSharedInput(ctx, principal, *sched, run, now) {
		return
	}
	snap, snapErr := r.readOnlySandboxState(ctx, principal)
	if run.Status == ScheduleRunWaking {
		r.reconcileWakingRun(ctx, principal, *sched, run, snap, now)
		return
	}
	r.reconcileRunningRun(ctx, principal, *sched, run, snap, snapErr, now)
}

func (r *SkybotScheduleRunReconciler) recoverScheduleReceipt(ctx context.Context, principal identity.Principal, run SkybotScheduleRun, now time.Time) {
	accepted, waking, err := findScheduleAcceptance(ctx, r.inspector, principal, run)
	if err == nil && accepted.Conversation.ID != "" && accepted.Turn.ID != "" {
		status := ScheduleRunRunning
		if waking && accepted.Turn.Status == TurnQueued {
			status = ScheduleRunWaking
		}
		if err = r.store.MarkRunDispatched(ctx, run.ID, status, accepted.Conversation.ID, accepted.Turn.ID, accepted.Message.ID, run.SandboxGeneration, now); err != nil {
			slog.Warn("定时任务派发回执恢复失败", "runId", run.ID, "error", err)
		}
		return
	}
	r.markRunNeedsReview(ctx, run.ID, "schedule.dispatch_outcome_unknown", "无法确认此定时任务是否已投递。已暂停同一计划的后续运行，等待原投递回执。")
}

func (r *SkybotScheduleRunReconciler) markRunNeedsReview(ctx context.Context, runID, code, message string) {
	changed, err := r.store.SetRunNeedsReview(ctx, runID, code, message)
	if changed || err != nil {
		slog.Warn("定时任务需要核对", "runId", runID, "code", code, "error", err)
	}
}

func (r *SkybotScheduleRunReconciler) reconcileScheduleSharedInput(ctx context.Context, principal identity.Principal, sched SkybotSchedule, run SkybotScheduleRun, now time.Time) bool {
	accepted, waking, err := findScheduleAcceptance(ctx, r.inspector, principal, run)
	if err != nil {
		r.markRunNeedsReview(ctx, run.ID, "schedule.dispatch_outcome_unknown", "无法核对本次定时输入的原始回执，执行结果仍待确认。")
		return true
	}
	if waking || accepted.MainInput == nil {
		return false
	}
	if accepted.Conversation.ID != run.ConversationID {
		return true
	}
	switch accepted.MainInput.State {
	case api.MainInputFailed, api.MainInputCancelled:
		r.finalizeRun(ctx, run.ID, failedRunFinalize(sched.Name, "schedule.shared_input_"+accepted.MainInput.State, "共享会话中的定时输入未能投递。", now))
	case api.MainInputDelivered:
		r.markRunNeedsReview(ctx, run.ID, "schedule.shared_input_result_pending", "共享会话已收到本次定时输入，运行结果需单独核对。")
	case api.MainInputUnknown:
		r.markRunNeedsReview(ctx, run.ID, "schedule.shared_input_delivery_unknown", "共享会话中的定时输入投递结果待核对。")
	}
	return true
}

func (r *SkybotScheduleRunReconciler) readOnlySandboxState(ctx context.Context, principal identity.Principal) (PersonalSandboxSnapshot, error) {
	if r.coordinator == nil || shouldUsePGAuthorityEnv() {
		return PersonalSandboxSnapshot{Exists: true, Ready: true, Healthy: true}, nil
	}
	return r.coordinator.PersonalSandboxState(ctx, principal)
}

func (r *SkybotScheduleRunReconciler) reconcileWakingRun(ctx context.Context, principal identity.Principal, sched SkybotSchedule, run SkybotScheduleRun, snap PersonalSandboxSnapshot, now time.Time) {
	if snap.Ready && snap.Healthy && run.ConversationID != "" && run.TurnID != "" {
		// 沙箱已就绪，尝试读取 Turn 看是否已由 WakeWorker 投递并推进。
		if detail, err := inspectScheduleConversation(ctx, r.inspector, principal, run); err == nil {
			if turn, ok := findScheduleTurn(detail.Turns, run.TurnID); ok {
				r.applyTurnObservation(ctx, sched, run, detail, turn, now)
				return
			}
		}
	}
	if run.CancelRequestedAt == nil && !now.Before(run.StartedAt.Add(r.wakeGrace)) {
		r.markRunNeedsReview(ctx, run.ID, "schedule.sandbox_wake_timeout", "个人开发沙箱唤醒超时，正在核对本次定时任务是否已投递。")
	}
}

func (r *SkybotScheduleRunReconciler) reconcileRunningRun(ctx context.Context, principal identity.Principal, sched SkybotSchedule, run SkybotScheduleRun, snap PersonalSandboxSnapshot, snapErr error, now time.Time) {
	lastHB := effectiveRunHeartbeat(run)
	sandboxOnline := isRunSandboxOnline(run, snap, snapErr)
	if sandboxOnline && r.tryApplyObservedTurn(ctx, principal, sched, run, now) {
		return
	}
	if run.CancelRequestedAt != nil || EvaluateRunHealth(false, run.StartedAt, lastHB, now, r.heartbeatTimeout, nil) != RunHealthLostTimeout {
		return
	}
	if snapErr == nil && run.SandboxGeneration > 0 && snap.Generation > run.SandboxGeneration && snap.Stopped {
		r.finalizeRun(ctx, run.ID, failedRunFinalize(sched.Name, "schedule.execution_lost", "原执行沙箱代次已退役，已释放本次运行锁。", now))
		return
	}
	r.markRunNeedsReview(ctx, run.ID, "schedule.execution_lost", "个人开发沙箱失联，正在核对本次定时任务的执行结果。")
}

func effectiveRunHeartbeat(run SkybotScheduleRun) time.Time {
	if run.LastHeartbeatAt != nil {
		return *run.LastHeartbeatAt
	}
	return run.StartedAt
}

func isRunSandboxOnline(run SkybotScheduleRun, snap PersonalSandboxSnapshot, snapErr error) bool {
	if snapErr != nil || !snap.Ready || !snap.Healthy {
		return false
	}
	return run.SandboxGeneration == 0 || snap.Generation == run.SandboxGeneration
}

func (r *SkybotScheduleRunReconciler) tryApplyObservedTurn(ctx context.Context, principal identity.Principal, sched SkybotSchedule, run SkybotScheduleRun, now time.Time) bool {
	if run.ConversationID == "" || run.TurnID == "" {
		return false
	}
	detail, err := inspectScheduleConversation(ctx, r.inspector, principal, run)
	if err != nil {
		return false
	}
	turn, ok := findScheduleTurn(detail.Turns, run.TurnID)
	if !ok {
		return false
	}
	r.applyTurnObservation(ctx, sched, run, detail, turn, now)
	return true
}

func (r *SkybotScheduleRunReconciler) applyTurnObservation(ctx context.Context, sched SkybotSchedule, run SkybotScheduleRun, detail ConversationDetail, turn Turn, now time.Time) {
	switch turn.Status {
	case TurnRunning, TurnQueued:
		if err := r.store.TouchRunHeartbeat(ctx, run.ID, now); err != nil {
			slog.Warn("skybot schedule touch run heartbeat failed", "runId", run.ID, "error", err)
		}
	case TurnSucceeded, TurnFailed, TurnCanceled:
		r.finalizeObservedScheduleTurn(ctx, sched, run, detail, turn, now)
	}
}

func (r *SkybotScheduleRunReconciler) finalizeObservedScheduleTurn(ctx context.Context, sched SkybotSchedule, run SkybotScheduleRun, detail ConversationDetail, turn Turn, now time.Time) {
	if turn.Status == TurnCanceled && run.CancelRequestedAt != nil {
		r.finalizeRun(ctx, run.ID, canceledScheduleRun(run, false, now))
		return
	}
	outcome, triage := ReconcileRunOutcome(turn.Status, nil, sched.AutoArchive)
	if turn.Status == TurnSucceeded {
		summary := extractAssistantSummary(detail.Messages, turn.ID)
		r.finalizeRun(ctx, run.ID, ScheduleRunFinalize{
			Status: ScheduleRunCompleted, Outcome: outcome, TriageState: triage,
			InboxTitle: sched.Name, InboxSummary: summary, FinishedAt: now,
		})
		return
	}
	errCode := strings.TrimSpace(turn.FailureCode)
	if errCode == "" {
		errCode = "schedule.turn_" + string(turn.Status)
	}
	errMsg := strings.TrimSpace(turn.FailureMessage)
	if errMsg == "" {
		errMsg = "定时任务执行未成功完成。"
	}
	r.finalizeRun(ctx, run.ID, failedRunFinalize(sched.Name, errCode, errMsg, now))
}

func failedRunFinalize(title, code, msg string, now time.Time) ScheduleRunFinalize {
	return ScheduleRunFinalize{
		Status:       ScheduleRunFailed,
		Outcome:      ScheduleOutcomeFailed,
		TriageState:  ScheduleTriagePendingReview,
		InboxTitle:   title,
		InboxSummary: msg,
		ErrorCode:    code,
		ErrorMessage: msg,
		FinishedAt:   now.UTC(),
	}
}

func findScheduleTurn(turns []Turn, turnID string) (Turn, bool) {
	for _, t := range turns {
		if t.ID == turnID {
			return t, true
		}
	}
	return Turn{}, false
}

func extractAssistantSummary(messages []Message, turnID string) string {
	for _, m := range slices.Backward(messages) {
		if m.Role == "assistant" && (turnID == "" || m.TurnID == turnID) && strings.TrimSpace(m.Text) != "" {
			return TruncateInboxSummary(m.Text)
		}
	}
	return ""
}

func CancelActiveScheduleRun(ctx context.Context, store SkybotScheduleStore, inspector ScheduleTurnInspector, p identity.Principal, workspaceID, scheduleID string, now time.Time) (string, bool, error) {
	if p.IsService() || !p.CanAccessWorkspace(workspaceID) {
		return "", false, ErrForbidden
	}
	active, err := store.ActiveRunForSchedule(ctx, p.SubjectID, workspaceID, scheduleID)
	if err != nil {
		return "", false, err
	}
	run, err := store.RequestRunCancellation(ctx, active.ID, schedule.CancelByUser, now)
	if err != nil {
		return active.ID, false, err
	}
	confirmed, err := settleScheduleCancellation(ctx, store, inspector, p, run, now)
	return run.ID, confirmed, err
}

func settleScheduleCancellation(ctx context.Context, store SkybotScheduleStore, inspector ScheduleTurnInspector, p identity.Principal, run SkybotScheduleRun, now time.Time) (bool, error) {
	if run.Status == ScheduleRunClaimed {
		if schedule.DispatchAfterClaim(run.ScheduleSnapshot != nil, run.DispatchStartedAt) != schedule.DispatchUnstarted {
			return false, nil
		}
		err := store.FinalizeRun(ctx, run.ID, canceledScheduleRun(run, false, now))
		return err == nil, err
	}
	target, lookupErr := scheduleCancellationTarget(ctx, inspector, p, run)
	if lookupErr != nil {
		slog.Debug("定时任务取消目标待核对", "runId", run.ID, "error", lookupErr)
	}
	switch target {
	case scheduleStopFollowup:
		err := store.FinalizeRun(ctx, run.ID, canceledScheduleRun(run, true, now))
		return err == nil, err
	case scheduleStopExclusive:
		return confirmScheduleTurnCancellation(ctx, store, inspector, p, run, now)
	default:
		return false, nil
	}
}

type scheduleStopTarget uint8

const (
	scheduleStopUnverified scheduleStopTarget = iota
	scheduleStopFollowup
	scheduleStopExclusive
)

func scheduleCancellationTarget(ctx context.Context, inspector ScheduleTurnInspector, p identity.Principal, run SkybotScheduleRun) (scheduleStopTarget, error) {
	if run.ScheduleSnapshot != nil && scheduleTargetsMainInput(*run.ScheduleSnapshot) {
		return scheduleStopFollowup, nil
	}
	if inspector == nil || run.ConversationID == "" || run.TurnID == "" {
		return scheduleStopUnverified, nil
	}
	if run.ScheduleSnapshot != nil {
		return scheduleStopExclusive, nil
	}
	return legacyScheduleCancellationTarget(ctx, inspector, p, run)
}

func legacyScheduleCancellationTarget(ctx context.Context, inspector ScheduleTurnInspector, p identity.Principal, run SkybotScheduleRun) (scheduleStopTarget, error) {
	accepted, _, err := findScheduleAcceptance(ctx, inspector, p, run)
	if err != nil {
		return scheduleStopUnverified, err
	}
	if accepted.Conversation.ID != run.ConversationID || accepted.Turn.ID != run.TurnID {
		return scheduleStopUnverified, ErrConflict
	}
	if accepted.MainInput != nil || accepted.Conversation.ProjectID != "" && accepted.Conversation.ThreadID == "" {
		return scheduleStopFollowup, nil
	}
	return scheduleStopExclusive, nil
}

func confirmScheduleTurnCancellation(ctx context.Context, store SkybotScheduleStore, inspector ScheduleTurnInspector, p identity.Principal, run SkybotScheduleRun, now time.Time) (bool, error) {
	read := func(ctx context.Context) (schedule.Turn, error) {
		detail, err := inspectScheduleConversation(ctx, inspector, p, run)
		if err != nil {
			return schedule.Turn{}, err
		}
		turn, _ := findScheduleTurn(detail.Turns, run.TurnID)
		return scheduleTurnState(run, turn), nil
	}
	current, readErr := read(ctx)
	if readErr != nil {
		slog.Debug("读取待取消定时任务状态失败", "runId", run.ID, "error", readErr)
	}
	confirmed, confirmErr := schedule.ConfirmCancellation(ctx, current, read, func(ctx context.Context, rev uint64) (schedule.Turn, error) {
		turn, _, err := inspector.CancelTurn(ctx, p, CancelTurnRequest{
			WorkspaceID: run.WorkspaceID, ConversationID: run.ConversationID, TurnID: run.TurnID, ExpectedRevision: rev,
		})
		return scheduleTurnState(run, turn), err
	})
	if confirmErr != nil {
		slog.Debug("定时任务的取消动作待核对", "runId", run.ID, "error", confirmErr)
	}
	if !confirmed {
		return false, nil
	}
	err := store.FinalizeRun(ctx, run.ID, canceledScheduleRun(run, false, now))
	return err == nil, err
}

func scheduleTurnState(run SkybotScheduleRun, turn Turn) schedule.Turn {
	if turn.ID != run.TurnID || turn.ConversationID != "" && turn.ConversationID != run.ConversationID ||
		turn.UserID != "" && turn.UserID != run.UserID || turn.WorkspaceID != "" && turn.WorkspaceID != run.WorkspaceID {
		return schedule.Turn{}
	}
	return schedule.Turn{Revision: turn.Revision, Active: turn.Status == TurnQueued || turn.Status == TurnRunning, Canceled: turn.Status == TurnCanceled}
}

func canceledScheduleRun(run SkybotScheduleRun, shared bool, now time.Time) ScheduleRunFinalize {
	title := ""
	if run.ScheduleSnapshot != nil {
		title = run.ScheduleSnapshot.Name
	}
	code, message := string(run.CancelReason), "定时任务的取消已确认。"
	if run.CancelReason == schedule.CancelForDuration {
		message = "定时任务已达到最大运行时长，取消已确认。"
	}
	if shared {
		code, message = "schedule.followup_stopped", "本次定时任务已停止跟进。共享会话及已经投递的输入仍可继续处理。"
	}
	result := failedRunFinalize(title, code, message, now)
	if run.CancelReason == schedule.CancelByUser {
		result.TriageState = ScheduleTriageRead
	}
	return result
}

func inspectScheduleConversation(ctx context.Context, inspector ScheduleTurnInspector, p identity.Principal, run SkybotScheduleRun) (ConversationDetail, error) {
	if evidence, ok := inspector.(interface {
		GetConversationEvidence(context.Context, identity.Principal, string, string) (ConversationDetail, error)
	}); ok {
		return evidence.GetConversationEvidence(ctx, p, run.WorkspaceID, run.ConversationID)
	}
	return inspector.GetConversation(ctx, p, run.WorkspaceID, run.ConversationID)
}
