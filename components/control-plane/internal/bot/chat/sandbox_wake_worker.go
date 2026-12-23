package workspaceagent

import (
	"context"
	"errors"
	"log/slog"
	"time"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

func logWakeStoreErr(op, id string, err error) {
	if err != nil {
		slog.Warn("sandbox wake store update failed", "op", op, "id", id, "error", err)
	}
}

const (
	wakeWorkerPollInterval    = time.Second
	wakeWorkerCleanupInterval = 5 * time.Minute
	wakeWorkerMaxWait         = 3 * time.Minute
	wakeWorkerStaleLease      = 60 * time.Second
	wakeWorkerRetention       = 24 * time.Hour
)

// SandboxWakeWorker 负责在个人开发沙箱唤醒后，按同会话 FIFO 顺序把暂存请求转交给 Runner。
type SandboxWakeWorker struct {
	app           *Application
	store         wakeIntakeStorage
	principals    PrincipalResolver
	coordinator   SandboxEnvironmentCoordinator
	scheduleStore SkybotScheduleStore
	notify        chan struct{}
	now           func() time.Time
}

// SetScheduleStore 绑定定时任务存储，用于冷唤醒成功转交或失败时即时同步运行状态。
func (w *SandboxWakeWorker) SetScheduleStore(store SkybotScheduleStore) error {
	if w == nil || store == nil {
		return ErrInvalid
	}
	w.scheduleStore = store
	return nil
}

// NewSandboxWakeWorker 创建沙箱唤醒后台投递 Worker。
func NewSandboxWakeWorker(app *Application, store *SandboxWakeStore, principals PrincipalResolver, coordinator SandboxEnvironmentCoordinator) (*SandboxWakeWorker, error) {
	if app == nil || store == nil || principals == nil || coordinator == nil {
		return nil, ErrInvalid
	}
	return newSandboxWakeWorker(app, store, principals, coordinator), nil
}

func newSandboxWakeWorker(app *Application, store wakeIntakeStorage, principals PrincipalResolver, coordinator SandboxEnvironmentCoordinator) *SandboxWakeWorker {
	return &SandboxWakeWorker{
		app:         app,
		store:       store,
		principals:  principals,
		coordinator: coordinator,
		notify:      make(chan struct{}, 1),
		now:         func() time.Time { return time.Now().UTC() },
	}
}

// Trigger 唤醒工作循环立即尝试处理待投递记录；通道已满时非阻塞合并。
func (w *SandboxWakeWorker) Trigger() {
	if w == nil || w.notify == nil {
		return
	}
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

// Run 持续轮询并响应唤醒信号，空闲时指数退避并在收到唤醒或处理记录后重置。
func (w *SandboxWakeWorker) Run(ctx context.Context) {
	if w == nil {
		return
	}
	backoff := pollbackoff.NewIdle(wakeWorkerPollInterval)
	cleanupTicker := time.NewTicker(wakeWorkerCleanupInterval)
	defer cleanupTicker.Stop()

	if w.drainReady(ctx) {
		backoff.Reset()
	}
	for {
		timer := time.NewTimer(backoff.NextIdle())
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-w.notify:
			timer.Stop()
			backoff.Reset()
			w.drainReady(ctx)
		case <-timer.C:
			if w.drainReady(ctx) {
				backoff.Reset()
			}
		case <-cleanupTicker.C:
			timer.Stop()
			now := w.now()
			logWakeStoreErr("recover_stale", "", w.store.RecoverStaleHandingOff(ctx, now.Add(-wakeWorkerStaleLease), now))
			logWakeStoreErr("cleanup_terminal", "", w.store.CleanupTerminal(ctx, now.Add(-wakeWorkerRetention)))
		}
	}
}

func (w *SandboxWakeWorker) drainReady(ctx context.Context) bool {
	worked := false
	for ctx.Err() == nil {
		processed, _ := w.processNext(ctx)
		if !processed {
			return worked
		}
		worked = true
	}
	return worked
}

func (w *SandboxWakeWorker) processNext(ctx context.Context) (bool, error) {
	now := w.now()
	logWakeStoreErr("recover_stale", "", w.store.RecoverStaleHandingOff(ctx, now.Add(-wakeWorkerStaleLease), now))
	record, found, err := w.store.ClaimNextPending(ctx, now)
	if err != nil || !found {
		return false, err
	}
	w.processRecord(ctx, record)
	return true, nil
}

func (w *SandboxWakeWorker) processRecord(ctx context.Context, record wakeIntakeRecord) {
	now := w.now()
	if now.Sub(record.CreatedAt) > wakeWorkerMaxWait {
		w.failConversation(ctx, record, "chat.sandbox_wake_timeout", "个人开发沙箱唤醒超时，请检查个人沙箱状态后重试。", now)
		return
	}
	principal, err := w.principals.ResolveActivePrincipal(ctx, record.UserID)
	if err != nil {
		w.failConversation(ctx, record, "chat.forbidden", "用户身份已失效，无法投递排队消息。", now)
		return
	}
	if !w.ensureSandboxReadyForHandoff(ctx, principal, record, now) {
		return
	}
	handoffErr := w.app.handoffWakeIntake(ctx, principal, record)
	if handoffErr == nil {
		now := w.now()
		logWakeStoreErr("mark_handed_off", record.ID, w.store.MarkHandedOff(ctx, record.ID, now))
		if w.scheduleStore != nil {
			var gen uint64
			if snap, err := w.coordinator.PersonalSandboxState(ctx, principal); err == nil {
				gen = snap.Generation
			}
			logWakeStoreErr("mark_run_running", record.ID, w.scheduleStore.MarkRunRunningByTurn(ctx, record.UserID, record.WorkspaceID, record.ConversationID, record.Acceptance.Turn.ID, gen, now))
		}
		w.app.refreshDirectoryCacheBestEffort(ctx, principal, record.WorkspaceID)
		return
	}
	if isTransientWakeHandoffError(handoffErr) {
		w.reschedule(ctx, record, handoffErr, now)
		return
	}
	code, msg := classifyWakeFailure(handoffErr)
	w.failConversation(ctx, record, code, msg, w.now())
}

func (w *SandboxWakeWorker) ensureSandboxReadyForHandoff(ctx context.Context, principal identity.Principal, record wakeIntakeRecord, now time.Time) bool {
	state, stateErr := w.coordinator.PersonalSandboxState(ctx, principal)
	if ready, decided := w.evaluateSandboxState(ctx, record, state, stateErr, now); decided {
		return ready
	}
	snapshot, err := w.coordinator.EnsurePersonalSandbox(ctx, principal, record.WorkspaceID)
	if errors.Is(err, ErrSandboxRecoveryRequired) || snapshot.RecoveryRequired {
		w.failConversation(ctx, record, "chat.sandbox_recovery_required", "个人开发沙箱需要恢复或清理，未能投递排队消息。", now)
		return false
	}
	if err != nil || !snapshot.Ready {
		w.reschedule(ctx, record, err, now)
		return false
	}
	return true
}

func (w *SandboxWakeWorker) evaluateSandboxState(ctx context.Context, record wakeIntakeRecord, state PersonalSandboxSnapshot, stateErr error, now time.Time) (ready bool, decided bool) {
	if errors.Is(stateErr, ErrSandboxRecoveryRequired) || state.RecoveryRequired {
		w.failConversation(ctx, record, "chat.sandbox_recovery_required", "个人开发沙箱需要恢复或清理，未能投递排队消息。", now)
		return false, true
	}
	if stateErr != nil || !state.Exists {
		return false, false
	}
	if state.Stopped {
		w.failConversation(ctx, record, "chat.sandbox_stopped", "个人开发沙箱已停止，排队消息已停止投递。", now)
		return false, true
	}
	if state.Ready {
		return true, true
	}
	if state.Waking {
		w.reschedule(ctx, record, nil, now)
		return false, true
	}
	return false, false
}

func (w *SandboxWakeWorker) reschedule(ctx context.Context, record wakeIntakeRecord, cause error, now time.Time) {
	attempts := record.AttemptCount + 1
	backoff := wakeRetryBackoff(attempts)
	msg := ""
	if cause != nil {
		msg = cause.Error()
	}
	logWakeStoreErr("reschedule_pending", record.ID, w.store.ReschedulePending(ctx, record.ID, now.Add(backoff), attempts, msg, now))
}

func (w *SandboxWakeWorker) failConversation(ctx context.Context, record wakeIntakeRecord, code, message string, now time.Time) {
	logWakeStoreErr("mark_failed", record.ID, w.store.MarkFailed(ctx, record.ID, code, message, now))
	logWakeStoreErr("fail_conversation_pending", record.ID, w.store.FailConversationPending(ctx, record.UserID, record.WorkspaceID, record.ConversationID, code, message, now))
	if w.scheduleStore != nil {
		logWakeStoreErr("finalize_run_by_turn", record.ID, w.scheduleStore.FinalizeRunByTurn(ctx, record.UserID, record.WorkspaceID, record.ConversationID, record.Acceptance.Turn.ID, failedRunFinalize("", code, message, now)))
	}
}

func wakeRetryBackoff(attempt int) time.Duration {
	switch {
	case attempt <= 20:
		return 500 * time.Millisecond
	case attempt <= 60:
		return time.Second
	default:
		return 2 * time.Second
	}
}

func isTransientWakeHandoffError(err error) bool {
	return errors.Is(err, ErrAgentServerUnavailable) ||
		errors.Is(err, conversationworkspace.ErrUnavailable) ||
		errors.Is(err, ErrSandboxWaking)
}

func classifyWakeFailure(err error) (string, string) {
	switch {
	case errors.Is(err, ErrSandboxRecoveryRequired):
		return "chat.sandbox_recovery_required", "个人开发沙箱需要恢复或清理，请处理后重试。"
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrWorkspaceMismatch):
		return "chat.forbidden", "无权在此会话中投递消息。"
	case errors.Is(err, ErrExecutionEnvironment):
		return "chat.execution_environment_conflict", "此会话已绑定其他执行环境，无法转交到当前个人沙箱。"
	case errors.Is(err, ErrNotFound):
		return "chat.not_found", "目标会话或项目不存在，排队消息未能投递。"
	case errors.Is(err, ErrSandboxSubscriptionUnavailable):
		return "chat.sandbox_subscription_unavailable", "个人订阅已失效或未连接，未能投递排队消息。"
	case errors.Is(err, ErrSandboxSubscriptionChanged):
		return "chat.sandbox_subscription_changed", "个人订阅连接已变更，请新建会话后重试。"
	case errors.Is(err, ErrIdempotencyConflict), errors.Is(err, ErrConflict):
		return "chat.conflict", "会话状态已变化，请刷新后重试发送。"
	case errors.Is(err, personalmemory.ErrUnavailable), errors.Is(err, store.ErrUnavailable):
		return "chat.memory_unavailable", "记忆服务暂不可用，请联系平台管理员检查配置。"
	default:
		return "chat.operation_failed", "排队消息转交失败，请重试发送。"
	}
}

func (a *Application) handoffWakeIntake(ctx context.Context, principal identity.Principal, record wakeIntakeRecord) error {
	if record.ChannelBotName != "" {
		ctx = WithChannelBotDisplayName(ctx, record.ChannelBotName)
	}
	request := record.Request
	request.bypassSandboxWake = true
	request.wakeMessageID = record.MessageID
	if isSandboxSubscription(request.ModelRef) &&
		record.UserID == principal.SubjectID &&
		record.Acceptance.Turn.Model.CredentialUserID == principal.SubjectID {
		request.BindDirectConsoleUser(principal.SubjectID)
	}
	if record.IsNewConversation {
		request.ConversationID = ""
		request.wakeConversationID = record.ConversationID
	}
	if record.IsMainInput {
		_, err := a.SubmitMainInput(ctx, principal, request)
		return err
	}
	_, err := a.SubmitTurn(ctx, principal, request)
	return err
}
