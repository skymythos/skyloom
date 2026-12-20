package workspaceagent

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// ClaimedScheduleRun 是短事务抢占后交由后台异步派发器执行的任务载荷。
type ClaimedScheduleRun struct {
	Schedule SkybotSchedule
	Run      SkybotScheduleRun
}

// SkybotScheduleTriageItem 表示跨任务收件箱里的单条运行结果。
type SkybotScheduleTriageItem struct {
	Run          SkybotScheduleRun         `json:"run"`
	ScheduleName string                    `json:"scheduleName"`
	SessionMode  SkybotScheduleSessionMode `json:"sessionMode"`
}

// SkybotScheduleTriagePage 返回跨任务收件箱列表与当前工作区未读总数。
type SkybotScheduleTriagePage struct {
	Items       []SkybotScheduleTriageItem `json:"items"`
	UnreadCount int                        `json:"unreadCount"`
}

// ScheduleRunFinalize 描述一次运行收敛到终态时写入的完整结果与 Inbox 投影。
type ScheduleRunFinalize struct {
	Status           SkybotScheduleRunStatus
	Outcome          ScheduleRunOutcome
	TriageState      ScheduleTriageState
	InboxTitle       string
	InboxSummary     string
	ErrorCode        string
	ErrorMessage     string
	FinishedAt       time.Time
	RequireUnstarted bool
}

type ScheduleRunReportSource struct {
	RunID, UserID, WorkspaceID, ConversationID, TurnID, MessageID string
}

func (s ScheduleRunReportSource) Valid() bool {
	return s.RunID != "" && s.UserID != "" && s.WorkspaceID != "" && s.ConversationID != "" && s.TurnID != "" && s.MessageID != ""
}

func (s ScheduleRunReportSource) Matches(run SkybotScheduleRun) bool {
	return s == (ScheduleRunReportSource{
		RunID: run.ID, UserID: run.UserID, WorkspaceID: run.WorkspaceID,
		ConversationID: run.ConversationID, TurnID: run.TurnID, MessageID: run.InputMessageID,
	})
}

// SkybotScheduleStore 抽象个人定时规则、运行心跳、对账与 Inbox 投影的持久化与并发抢占。
type SkybotScheduleStore interface {
	Create(ctx context.Context, userID, workspaceID string, input SkybotScheduleInput, now time.Time) (SkybotSchedule, error)
	Get(ctx context.Context, userID, workspaceID, scheduleID string) (SkybotSchedule, error)
	GetByID(ctx context.Context, scheduleID string) (SkybotSchedule, error)
	List(ctx context.Context, userID, workspaceID string) ([]SkybotSchedule, error)
	Update(ctx context.Context, userID, workspaceID, scheduleID string, input SkybotScheduleInput, now time.Time) (SkybotSchedule, error)
	Complete(ctx context.Context, userID, workspaceID, scheduleID, reason string, now time.Time) (SkybotSchedule, error)
	Delete(ctx context.Context, userID, workspaceID, scheduleID string, now time.Time) error
	ClaimDue(ctx context.Context, now time.Time, limit int) ([]ClaimedScheduleRun, error)
	ClaimManual(ctx context.Context, userID, workspaceID, scheduleID string, now time.Time) (ClaimedScheduleRun, error)
	MarkRunDispatched(ctx context.Context, runID string, status SkybotScheduleRunStatus, conversationID, turnID, inputMessageID string, sandboxGen uint64, heartbeatAt time.Time) error
	MarkRunRunningByTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string, sandboxGen uint64, heartbeatAt time.Time) error
	TouchRunHeartbeat(ctx context.Context, runID string, heartbeatAt time.Time) error
	FinalizeRun(ctx context.Context, runID string, result ScheduleRunFinalize) error
	FinalizeRunByTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string, result ScheduleRunFinalize) error
	RecordRunReport(ctx context.Context, source ScheduleRunReportSource, report ScheduleRunReport, now time.Time) (SkybotScheduleRun, error)
	ClaimRunsForCheck(ctx context.Context, now time.Time, limit int) ([]SkybotScheduleRun, error)
	BeginRunDispatch(ctx context.Context, runID string, sandboxGen uint64, at time.Time) (bool, error)
	SetRunNeedsReview(ctx context.Context, runID string, code, message string) (bool, error)
	RequestRunCancellation(ctx context.Context, runID string, reason schedule.CancelReason, at time.Time) (SkybotScheduleRun, error)
	ActiveRunForSchedule(ctx context.Context, userID, workspaceID, scheduleID string) (SkybotScheduleRun, error)
	ListRuns(ctx context.Context, userID, workspaceID, scheduleID string, limit int) ([]SkybotScheduleRun, error)
	ListTriage(ctx context.Context, userID, workspaceID, filter string, limit int) (SkybotScheduleTriagePage, error)
	MarkRunRead(ctx context.Context, userID, workspaceID, runID string, read bool, now time.Time) (SkybotScheduleRun, error)
	MarkConversationRunsRead(ctx context.Context, userID, workspaceID, conversationID string, now time.Time) (int, error)
	ArchiveRun(ctx context.Context, userID, workspaceID, runID string, now time.Time) (SkybotScheduleRun, error)
	BatchTriageRuns(ctx context.Context, userID, workspaceID, action string, runIDs []string, now time.Time) (int, error)
}

func applyNextFireState(item *SkybotSchedule, nextRun *time.Time, completed bool, nowUTC time.Time) {
	item.NextRunAt = nextRun
	item.UpdatedAt = nowUTC
	if !completed {
		return
	}
	item.Status = ScheduleStatusCompleted
	item.Enabled = false
	if item.CompletedReason != "" {
		return
	}
	if item.ScheduleKind == ScheduleKindOnce {
		item.CompletedReason = "one-time schedule triggered"
		return
	}
	item.CompletedReason = "schedule reached end date"
}

func normalizeFinalTriage(status SkybotScheduleRunStatus, outcome ScheduleRunOutcome, requested ScheduleTriageState) ScheduleTriageState {
	// 安全不变量（TLA+ NoHiddenFailures）：失败绝不自动归档。
	if status == ScheduleRunFailed || outcome == ScheduleOutcomeFailed {
		if requested == ScheduleTriageRead {
			return ScheduleTriageRead
		}
		return ScheduleTriagePendingReview
	}
	if requested == "" || requested == ScheduleTriageNone {
		return ScheduleTriagePendingReview
	}
	return requested
}

func reportedScheduleRun(report ScheduleRunReport, autoArchive bool, now time.Time) ScheduleRunFinalize {
	outcome, triage := ReconcileRunOutcome(TurnSucceeded, &report, autoArchive)
	return ScheduleRunFinalize{
		Status: ScheduleRunCompleted, Outcome: outcome, TriageState: triage,
		InboxTitle: report.Title, InboxSummary: report.Summary, FinishedAt: now.UTC(),
	}
}

func matchesScheduleReport(run SkybotScheduleRun, result ScheduleRunFinalize) bool {
	return run.Status == result.Status && run.Outcome == result.Outcome &&
		run.InboxTitle == strings.TrimSpace(result.InboxTitle) && run.InboxSummary == TruncateInboxSummary(result.InboxSummary)
}

const scheduleNotificationTimeout = 15 * time.Second

// SkybotScheduleRunNotification 表示定时任务单次运行收敛到需通知终态后的上下文载荷。
type SkybotScheduleRunNotification struct {
	Schedule SkybotSchedule
	Run      SkybotScheduleRun
}

// SkybotScheduleRunNotifier 将定时任务终态结果投递给外部通知渠道（例如平台飞书 Bot 私聊）。
type SkybotScheduleRunNotifier interface {
	NotifyScheduleRun(ctx context.Context, notification SkybotScheduleRunNotification) error
}

// ShouldNotifyScheduleRun 仅对有新发现（finding）或非用户主动取消的失败（failed）触发主动推送。
func ShouldNotifyScheduleRun(run SkybotScheduleRun) bool {
	switch run.Status {
	case ScheduleRunCompleted:
		return run.Outcome == ScheduleOutcomeFinding
	case ScheduleRunFailed:
		return run.CancelReason != schedule.CancelByUser
	default:
		return false
	}
}

// DispatchScheduleRunNotification 异步尽力推送定时任务终态通知，绝不阻塞或影响运行状态收敛。
func DispatchScheduleRunNotification(ctx context.Context, notifier SkybotScheduleRunNotifier, notification SkybotScheduleRunNotification) {
	if notifier == nil || !ShouldNotifyScheduleRun(notification.Run) {
		return
	}
	notifyCtx := context.WithoutCancel(ctx)
	go safego.Run("skybot-schedule-notify", func() {
		sendCtx, cancel := context.WithTimeout(notifyCtx, scheduleNotificationTimeout)
		defer cancel()
		if err := notifier.NotifyScheduleRun(sendCtx, notification); err != nil {
			slog.Warn("skybot schedule run notification failed", "runId", notification.Run.ID, "scheduleId", notification.Run.ScheduleID, "error", err)
		}
	})
}

// SetRunNotifier 绑定定时任务终态主动推送器。
func (s *PostgresScheduleStore) SetRunNotifier(notifier SkybotScheduleRunNotifier) error {
	if s == nil || notifier == nil {
		return ErrInvalid
	}
	s.notifierMu.Lock()
	s.notifier = notifier
	s.notifierMu.Unlock()
	return nil
}

func (s *PostgresScheduleStore) currentRunNotifier() SkybotScheduleRunNotifier {
	s.notifierMu.RLock()
	notifier := s.notifier
	s.notifierMu.RUnlock()
	return notifier
}

func (s *PostgresScheduleStore) notifyRunFinalized(ctx context.Context, scheduleID, runID string, result ScheduleRunFinalize) {
	notifier := s.currentRunNotifier()
	if notifier == nil {
		return
	}
	if result.Status != ScheduleRunFailed && (result.Status != ScheduleRunCompleted || result.Outcome != ScheduleOutcomeFinding) {
		return
	}
	run, err := scanScheduleRun(s.pool.QueryRow(ctx, `SELECT `+scheduleRunSelectColumns+` FROM skybot_schedule_runs WHERE id=$1`, runID))
	if err != nil {
		slog.Warn("load finalized schedule run for notification failed", "runId", runID, "error", err)
		return
	}
	if !ShouldNotifyScheduleRun(run) {
		return
	}
	sched, err := s.GetByID(ctx, scheduleID)
	if err != nil {
		if !errors.Is(err, ErrScheduleNotFound) {
			slog.Warn("load schedule for notification failed", "scheduleId", scheduleID, "runId", runID, "error", err)
		}
		if run.ScheduleSnapshot != nil {
			sched = *run.ScheduleSnapshot
		} else {
			sched = SkybotSchedule{ID: scheduleID, UserID: run.UserID, WorkspaceID: run.WorkspaceID, Name: run.InboxTitle}
		}
	}
	DispatchScheduleRunNotification(ctx, notifier, SkybotScheduleRunNotification{Schedule: sched, Run: run})
}
