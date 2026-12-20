package workspaceagent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const (
	defaultSchedulePollInterval  = 15 * time.Second
	defaultScheduleBatchLimit    = 32
	defaultScheduleConcurrency   = 4
	defaultScheduleDispatchLimit = 45 * time.Second
	scheduleIDOpenTag            = "<schedule_id>"
	scheduleIDCloseTag           = "</schedule_id>"
)

// SkybotScheduleDispatcher 抽象单次定时任务向个人云端沙箱的幂等派发接口。
type SkybotScheduleDispatcher interface {
	SubmitMainInput(ctx context.Context, p identity.Principal, q SubmitTurnRequest) (Acceptance, error)
	SubmitTurn(ctx context.Context, p identity.Principal, q SubmitTurnRequest) (Acceptance, error)
}

// WorkspaceActionModeReader 读取工作区最高权限上限，用于约束无人值守定时任务的生效权限。
type WorkspaceActionModeReader interface {
	GetWorkspaceActionMode(ctx context.Context, workspaceID string) (VersionedActionMode, error)
}

// SkybotSchedulePoller 周期性抢占到期定时任务，并在短事务外并发唤醒并派发到用户个人云端沙箱。
type SkybotSchedulePoller struct {
	store              SkybotScheduleStore
	dispatcher         SkybotScheduleDispatcher
	principals         PrincipalResolver
	actionModes        WorkspaceActionModeReader
	sandboxCoordinator SandboxEnvironmentCoordinator
	interval           time.Duration
	concurrency        int
	maxJitter          time.Duration
	now                func() time.Time
}

// NewSkybotSchedulePoller 创建 SkyBot 个人定时任务轮询器。
func NewSkybotSchedulePoller(store SkybotScheduleStore, dispatcher SkybotScheduleDispatcher, principals PrincipalResolver) (*SkybotSchedulePoller, error) {
	if store == nil || dispatcher == nil || principals == nil {
		return nil, ErrInvalid
	}
	return &SkybotSchedulePoller{
		store:       store,
		dispatcher:  dispatcher,
		principals:  principals,
		interval:    defaultSchedulePollInterval,
		concurrency: defaultScheduleConcurrency,
		maxJitter:   DefaultScheduleMaxJitter,
		now:         func() time.Time { return time.Now().UTC() },
	}, nil
}

// SetActionModeReader 绑定工作区权限上限读取器。
func (p *SkybotSchedulePoller) SetActionModeReader(reader WorkspaceActionModeReader) error {
	if p == nil || reader == nil {
		return ErrInvalid
	}
	p.actionModes = reader
	return nil
}

// SetSandboxCoordinator 绑定个人沙箱状态查询器，用于识别待恢复沙箱与记录投递代次。
func (p *SkybotSchedulePoller) SetSandboxCoordinator(coord SandboxEnvironmentCoordinator) error {
	if p == nil || coord == nil {
		return ErrInvalid
	}
	p.sandboxCoordinator = coord
	return nil
}

// Run 持续轮询到期定时任务直到上下文取消。
func (p *SkybotSchedulePoller) Run(ctx context.Context) {
	if p == nil {
		return
	}
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	_, _ = p.RunOnce(ctx, defaultScheduleBatchLimit)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = p.RunOnce(ctx, defaultScheduleBatchLimit)
		}
	}
}

// RunOnce 执行一轮抢占并有界并发派发。
func (p *SkybotSchedulePoller) RunOnce(ctx context.Context, limit int) (int, error) {
	claimed, err := p.store.ClaimDue(ctx, p.now(), limit)
	if err != nil || len(claimed) == 0 {
		return 0, err
	}
	sem := make(chan struct{}, max(1, p.concurrency))
	var wg sync.WaitGroup
	for _, item := range claimed {
		if ctx.Err() != nil {
			break
		}
		entry := item
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			if entry.Schedule.ScheduleKind == ScheduleKindRecurring && p.maxJitter > 0 {
				p.sleepJitter(ctx, ScheduleJitter(entry.Schedule.ID, entry.Run.ScheduledFor, p.maxJitter))
			}
			p.DispatchClaimed(ctx, entry)
		})
	}
	wg.Wait()
	return len(claimed), ctx.Err()
}

func (p *SkybotSchedulePoller) sleepJitter(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (p *SkybotSchedulePoller) DispatchClaimed(ctx context.Context, item ClaimedScheduleRun) {
	dispatchCtx, cancel := context.WithTimeout(ctx, defaultScheduleDispatchLimit)
	defer cancel()

	if schedule.DispatchAfterClaim(item.Run.ScheduleSnapshot != nil, item.Run.DispatchStartedAt) != schedule.DispatchUnstarted {
		return
	}
	frozen, ok := p.verifyDispatchSchedule(dispatchCtx, item.Run)
	if !ok {
		return
	}
	principal, ok := p.verifyDispatchPrincipal(dispatchCtx, frozen, item.Run)
	if !ok {
		return
	}
	snap, ok := p.checkSandboxBeforeDispatch(dispatchCtx, principal, item.Run)
	if !ok {
		return
	}
	effectiveMode := p.resolveEffectiveActionMode(dispatchCtx, frozen)
	started, err := p.store.BeginRunDispatch(dispatchCtx, item.Run.ID, snap.Generation, p.now())
	if err != nil || !started {
		if err != nil {
			slog.Warn("定时任务持久化派发开始失败", "runId", item.Run.ID, "error", err)
		}
		return
	}
	accepted, dispatchErr := p.submitRun(dispatchCtx, principal, frozen, item.Run, effectiveMode)
	now := p.now()
	if dispatchErr == nil {
		p.saveDispatchReceipt(dispatchCtx, item.Run, accepted, snap, now)
		return
	}
	if code, msg := classifyScheduleDispatchError(dispatchErr); code != "" {
		if err := p.store.FinalizeRun(dispatchCtx, item.Run.ID, failedRunFinalize(frozen.Name, code, msg, now)); err != nil {
			slog.Warn("记录定时任务派发拒绝出错", "runId", item.Run.ID, "error", err)
		}
		return
	}
	slog.Warn("定时任务派发结果待核对", "runId", item.Run.ID, "error", dispatchErr)
}

func (p *SkybotSchedulePoller) saveDispatchReceipt(ctx context.Context, run SkybotScheduleRun, accepted Acceptance, snap PersonalSandboxSnapshot, now time.Time) {
	if accepted.Conversation.ID == "" || accepted.Turn.ID == "" {
		return
	}
	nextStatus := ScheduleRunRunning
	if accepted.Turn.Status == TurnQueued && snap.ColdOrWaking {
		nextStatus = ScheduleRunWaking
	}
	if err := p.store.MarkRunDispatched(ctx, run.ID, nextStatus, accepted.Conversation.ID, accepted.Turn.ID, accepted.Message.ID, snap.Generation, now); err != nil {
		slog.Warn("更新定时任务已派发状态出错", "runId", run.ID, "error", err)
	}
}

func (p *SkybotSchedulePoller) verifyDispatchSchedule(ctx context.Context, run SkybotScheduleRun) (SkybotSchedule, bool) {
	latest, err := p.store.GetByID(ctx, run.ScheduleID)
	if err != nil && !errors.Is(err, ErrScheduleNotFound) {
		slog.Warn("读取定时任务配置失败", "runId", run.ID, "error", err)
		return SkybotSchedule{}, false
	}
	if errors.Is(err, ErrScheduleNotFound) || latest.Generation != run.Generation || !run.CanDispatchWhenPaused(latest.Status) {
		if finErr := p.store.FinalizeRun(ctx, run.ID, ScheduleRunFinalize{
			Status: ScheduleRunSkippedStale, Outcome: ScheduleOutcomeNone, TriageState: ScheduleTriageNone,
			ErrorCode: "schedule.stale_generation", ErrorMessage: "schedule changed, disabled, or removed before dispatch", FinishedAt: p.now(), RequireUnstarted: true,
		}); finErr != nil {
			slog.Warn("记录停用定时任务结果出错", "runId", run.ID, "error", finErr)
		}
		return SkybotSchedule{}, false
	}
	return *run.ScheduleSnapshot, true
}

func (p *SkybotSchedulePoller) verifyDispatchPrincipal(ctx context.Context, latest SkybotSchedule, run SkybotScheduleRun) (identity.Principal, bool) {
	principal, err := p.principals.ResolveActivePrincipal(ctx, latest.UserID)
	if err != nil && !errors.Is(err, ErrForbidden) && !errors.Is(err, identity.ErrForbidden) && !errors.Is(err, identity.ErrAuthenticationFailed) {
		slog.Warn("读取定时任务所有者失败", "runId", run.ID, "error", err)
		return identity.Principal{}, false
	}
	if err != nil || principal.IsService() || principal.SubjectID != run.UserID || !principal.CanAccessWorkspace(latest.WorkspaceID) {
		msg := "所有者账号已停用或失去目标工作区权限，定时任务未执行。"
		if finErr := p.store.FinalizeRun(ctx, run.ID, ScheduleRunFinalize{
			Status: ScheduleRunFailed, Outcome: ScheduleOutcomeFailed, TriageState: ScheduleTriagePendingReview,
			InboxTitle: latest.Name, InboxSummary: msg, ErrorCode: "schedule.auth_revoked", ErrorMessage: msg, FinishedAt: p.now(), RequireUnstarted: true,
		}); finErr != nil {
			slog.Warn("记录定时任务鉴权失败状态出错", "runId", run.ID, "error", finErr)
		}
		return identity.Principal{}, false
	}
	return principal, true
}

func (p *SkybotSchedulePoller) checkSandboxBeforeDispatch(ctx context.Context, principal identity.Principal, run SkybotScheduleRun) (PersonalSandboxSnapshot, bool) {
	if p.sandboxCoordinator == nil || shouldUsePGAuthorityEnv() {
		return PersonalSandboxSnapshot{Exists: true, Ready: true, Healthy: true}, true
	}
	snap, err := p.sandboxCoordinator.PersonalSandboxState(ctx, principal)
	if errors.Is(err, ErrSandboxRecoveryRequired) || ClassifySandboxWakeDecision(snap) == WakeDecisionFailClosed {
		msg := "个人开发沙箱需要恢复或清理，未能执行定时任务。"
		if finErr := p.store.FinalizeRun(ctx, run.ID, ScheduleRunFinalize{
			Status: ScheduleRunFailed, Outcome: ScheduleOutcomeFailed, TriageState: ScheduleTriagePendingReview,
			InboxSummary: msg, ErrorCode: "schedule.sandbox_recovery_required", ErrorMessage: msg, FinishedAt: p.now(), RequireUnstarted: true,
		}); finErr != nil {
			slog.Warn("记录沙箱待恢复定时任务结果出错", "runId", run.ID, "error", finErr)
		}
		return snap, false
	}
	return snap, true
}

func (p *SkybotSchedulePoller) resolveEffectiveActionMode(ctx context.Context, sched SkybotSchedule) ActionMode {
	if p.actionModes == nil {
		return EffectiveScheduleActionMode(sched.ActionMode, ActionModeAutomatic)
	}
	wsMode, err := p.actionModes.GetWorkspaceActionMode(ctx, sched.WorkspaceID)
	if err != nil || !ValidActionMode(wsMode.Mode) {
		return EffectiveScheduleActionMode(sched.ActionMode, ActionModeConfirmEach)
	}
	return EffectiveScheduleActionMode(sched.ActionMode, wsMode.Mode)
}

func (p *SkybotSchedulePoller) submitRun(ctx context.Context, principal identity.Principal, sched SkybotSchedule, run SkybotScheduleRun, actionMode ActionMode) (Acceptance, error) {
	conversationID := ""
	if sched.SessionMode == ScheduleSessionThread {
		conversationID = sched.ConversationID
	}
	req := SubmitTurnRequest{
		WorkspaceID:           sched.WorkspaceID,
		ProjectID:             sched.ProjectID,
		ConversationID:        conversationID,
		ConversationType:      ConversationTypeAgentSession,
		Text:                  FormatScheduledPrompt(sched, run),
		IdempotencyKey:        run.IdempotencyKey,
		RuntimeID:             sched.RuntimeID,
		ActionMode:            actionMode,
		SuppressMemoryCapture: !sched.CaptureMemory,
	}
	if sched.ModelGatewayID != "" && sched.ModelID != "" {
		req.ModelRef = &ModelRef{GatewayID: sched.ModelGatewayID, Model: sched.ModelID}
	}
	req.BindScheduledOwner(principal.SubjectID)
	if scheduleTargetsMainInput(sched) {
		req.ProjectRole = "main"
		return p.dispatcher.SubmitMainInput(ctx, principal, req)
	}
	return p.dispatcher.SubmitTurn(ctx, principal, req)
}

// FormatScheduledPrompt 封装定时触发提示，首行保留人类可读标题供会话列表展示，尾部注入 schedule_id 供监控自停与显式结果上报。
func FormatScheduledPrompt(sched SkybotSchedule, run SkybotScheduleRun) string {
	return fmt.Sprintf("定时任务「%s」自动触发。完成后可调用 skybot_schedule_report__v1 上报结果（finding 或 no_update）及简明摘要；若本监控任务目标已达成，可调用 skybot_schedule__v1 将其标记为 completed 并说明原因。\n\n%s\n\n%s%s%s\n<schedule_run_id>%s</schedule_run_id>",
		sched.Name, sched.Prompt, scheduleIDOpenTag, sched.ID, scheduleIDCloseTag, run.ID)
}

// ExtractScheduleIDFromText 从定时触发消息正文解析 schedule_id；普通用户消息返回空字符串。
func ExtractScheduleIDFromText(text string) string {
	_, rest, ok := strings.Cut(text, scheduleIDOpenTag)
	if !ok {
		return ""
	}
	id, _, ok := strings.Cut(rest, scheduleIDCloseTag)
	if !ok {
		return ""
	}
	return strings.TrimSpace(id)
}

func classifyScheduleDispatchError(err error) (string, string) {
	if errors.Is(err, ErrSandboxSubscriptionChanged) {
		return "schedule.subscription_changed", "个人订阅连接已变更，请重新绑定定时任务模型。"
	}
	switch {
	case errors.Is(err, ErrSandboxSubscriptionUnavailable):
		return "schedule.auth_revoked", "个人订阅已失效或未连接，定时任务未执行且未降级平台模型。"
	case errors.Is(err, ErrMainInputConfiguration):
		return "schedule.main_input_configuration", "计划的执行配置与当前主会话不一致，本次未提交。"
	case errors.Is(err, ErrMainInputUnsupported):
		return "schedule.main_input_unsupported", "当前主会话不支持追加输入，本次未提交。"
	default:
		return "", ""
	}
}

type scheduleAcceptanceInspector interface {
	FindScheduleAcceptance(context.Context, identity.Principal, SkybotScheduleRun) (Acceptance, bool, error)
}

func scheduleTargetsMainInput(sched SkybotSchedule) bool {
	return sched.SessionMode == ScheduleSessionThread && sched.ProjectID != "" && sched.ConversationID != ""
}

func findScheduleAcceptance(ctx context.Context, inspector ScheduleTurnInspector, p identity.Principal, run SkybotScheduleRun) (Acceptance, bool, error) {
	switch finder := inspector.(type) {
	case *Application:
		return findApplicationScheduleAcceptance(ctx, finder, p, run)
	case scheduleAcceptanceInspector:
		return finder.FindScheduleAcceptance(ctx, p, run)
	default:
		return Acceptance{}, false, ErrCapabilityUnavailable
	}
}

func findApplicationScheduleAcceptance(ctx context.Context, a *Application, p identity.Principal, run SkybotScheduleRun) (Acceptance, bool, error) {
	if !schedulePrincipalMatches(p, run) {
		return Acceptance{}, false, ErrForbidden
	}
	ctx = identity.WithPrincipal(ctx, p)
	accepted, err := a.FindTurnAcceptance(ctx, p, run.WorkspaceID, run.IdempotencyKey)
	if err == nil {
		return accepted, false, verifyScheduleAcceptance(run, accepted)
	}
	if a.wakeStore == nil {
		return Acceptance{}, false, err
	}
	return findScheduleWakeAcceptance(ctx, a, run, err)
}

func findScheduleWakeAcceptance(ctx context.Context, a *Application, run SkybotScheduleRun, dispatchErr error) (Acceptance, bool, error) {
	intake, err := a.wakeStore.FindIntakeByIdempotency(ctx, run.UserID, run.WorkspaceID, run.IdempotencyKey)
	switch {
	case err == nil && intake.Status != wakeIntakeHandedOff:
		return intake.Acceptance, true, verifyScheduleAcceptance(run, intake.Acceptance)
	case err == nil || errors.Is(err, ErrNotFound):
		return Acceptance{}, false, dispatchErr
	default:
		return Acceptance{}, false, err
	}
}

func schedulePrincipalMatches(p identity.Principal, run SkybotScheduleRun) bool {
	return !p.IsService() && p.SubjectID != "" && p.SubjectID == run.UserID && p.CanAccessWorkspace(run.WorkspaceID)
}

func verifyScheduleAcceptance(run SkybotScheduleRun, accepted Acceptance) error {
	conv := accepted.Conversation
	if conv.UserID != run.UserID || conv.WorkspaceID != run.WorkspaceID || !matchesScheduleMessage(run, accepted) {
		return ErrConflict
	}
	if accepted.MainInput != nil && !mainInputReceiptMatches(accepted) {
		return ErrConflict
	}
	if run.ScheduleSnapshot != nil && run.ScheduleSnapshot.SessionMode == ScheduleSessionThread && conv.ID != run.ScheduleSnapshot.ConversationID {
		return ErrConflict
	}
	return nil
}

func matchesScheduleMessage(run SkybotScheduleRun, accepted Acceptance) bool {
	conv, msg, turn := accepted.Conversation, accepted.Message, accepted.Turn
	return conv.ID != "" && turn.ID != "" && msg.ID != "" && turn.ConversationID == conv.ID &&
		msg.ConversationID == conv.ID && msg.TurnID == turn.ID && msg.Role == "user" &&
		strings.HasSuffix(strings.TrimSpace(msg.Text), "<schedule_run_id>"+run.ID+"</schedule_run_id>")
}
