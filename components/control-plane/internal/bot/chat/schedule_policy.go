package workspaceagent

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const (
	// SubscriptionMinIntervalSec 个人订阅定时任务强制最小间隔（15 分钟），防止高频脚本触发供应商封号。
	SubscriptionMinIntervalSec = 900
	// APIKeyMinIntervalSec 平台或 API Key 定时任务最小间隔（1 分钟）。
	APIKeyMinIntervalSec = 60
	// MinGraceWindowSec 触发宽限期下限（60 秒），避免 0 秒窗口在调度抖动时误漏跑。
	MinGraceWindowSec = 60
	// DefaultRetentionKeepRuns 默认保留最近 5 次只读定时 worktree。
	DefaultRetentionKeepRuns = 5
	// DefaultScheduleHeartbeatTimeout 沙箱失活或失联后的回收阈值（15 分钟）；活跃长程任务不设默认总时长上限。
	DefaultScheduleHeartbeatTimeout = 15 * time.Minute
	// DefaultScheduleMaxJitter 周期任务整点削峰的随机抖动上限（30 秒）。
	DefaultScheduleMaxJitter = 30 * time.Second
	maxScheduleNameBytes     = 120
	maxSchedulePromptBytes   = 16 << 10
	maxScheduleSummaryRunes  = 180
	maxScheduleSpecBytes     = 4 << 10
	maxCatchUpWalkSteps      = 5000
)

var (
	ErrScheduleIntervalTooShort = errors.New("schedule interval below minimum floor")
	ErrScheduleCloudSandboxOnly = errors.New("skybot schedule only supports personal cloud sandbox")
	ErrScheduleNotFound         = errors.New("skybot schedule not found")
	ErrScheduleConflict         = errors.New("skybot schedule conflict")
	ErrScheduleFailureArchive   = errors.New("failed schedule run cannot be archived")
)

type SkybotScheduleKind string

const (
	ScheduleKindOnce      SkybotScheduleKind = "once"
	ScheduleKindRecurring SkybotScheduleKind = "recurring"
)

type SkybotScheduleStatus string

const (
	ScheduleStatusActive    SkybotScheduleStatus = "active"
	ScheduleStatusPaused    SkybotScheduleStatus = "paused"
	ScheduleStatusCompleted SkybotScheduleStatus = "completed"
	ScheduleStatusDeleted   SkybotScheduleStatus = "deleted"
)

type SkybotScheduleSessionMode string

const (
	ScheduleSessionFresh  SkybotScheduleSessionMode = "fresh"
	ScheduleSessionThread SkybotScheduleSessionMode = "thread"
)

type SkybotScheduleRunStatus string

const (
	ScheduleRunClaimed        SkybotScheduleRunStatus = "claimed"
	ScheduleRunWaking         SkybotScheduleRunStatus = "waking"
	ScheduleRunRunning        SkybotScheduleRunStatus = "running"
	ScheduleRunCompleted      SkybotScheduleRunStatus = "completed"
	ScheduleRunFailed         SkybotScheduleRunStatus = "failed"
	ScheduleRunSkippedRunning SkybotScheduleRunStatus = "skipped_running"
	ScheduleRunSkippedStale   SkybotScheduleRunStatus = "skipped_stale"
)

type ScheduleRunOutcome string

const (
	ScheduleOutcomeNone     ScheduleRunOutcome = "none"
	ScheduleOutcomeFinding  ScheduleRunOutcome = "finding"
	ScheduleOutcomeNoUpdate ScheduleRunOutcome = "no_update"
	ScheduleOutcomeFailed   ScheduleRunOutcome = "failed"
)

type ScheduleTriageState string

const (
	ScheduleTriageNone          ScheduleTriageState = "none"
	ScheduleTriagePendingReview ScheduleTriageState = "pending_review"
	ScheduleTriageRead          ScheduleTriageState = "read"
	ScheduleTriageArchived      ScheduleTriageState = "archived"
)

type ScheduleRunHealth string

const (
	RunHealthHealthyRunning ScheduleRunHealth = "healthy_running"
	RunHealthLostTimeout    ScheduleRunHealth = "lost_timeout"
	RunHealthCapExceeded    ScheduleRunHealth = "cap_exceeded"
)

type SandboxWakeDecision string

const (
	WakeDecisionWakeAndEnqueue SandboxWakeDecision = "wake_and_enqueue"
	WakeDecisionEnqueueOnly    SandboxWakeDecision = "enqueue_only"
	WakeDecisionDispatchDirect SandboxWakeDecision = "dispatch_direct"
	WakeDecisionFailClosed     SandboxWakeDecision = "fail_closed"
)

// SkybotSchedule 是个人定时任务的权威配置（归 Control Plane PostgreSQL 管理）。
type SkybotSchedule struct {
	ID                  string                    `json:"id"`
	UserID              string                    `json:"userId"`
	WorkspaceID         string                    `json:"workspaceId"`
	ProjectID           string                    `json:"projectId,omitempty"`
	ConversationID      string                    `json:"conversationId,omitempty"`
	Name                string                    `json:"name"`
	ScheduleKind        SkybotScheduleKind        `json:"scheduleKind"`
	Status              SkybotScheduleStatus      `json:"status"`
	CronExpr            string                    `json:"cronExpr,omitempty"`
	RunAt               *time.Time                `json:"runAt,omitempty"`
	UntilAt             *time.Time                `json:"untilAt,omitempty"`
	ScheduleSpec        json.RawMessage           `json:"scheduleSpec,omitempty"`
	Timezone            string                    `json:"timezone"`
	Prompt              string                    `json:"prompt"`
	SessionMode         SkybotScheduleSessionMode `json:"sessionMode"`
	AutoArchive         bool                      `json:"autoArchive"`
	ActionMode          ActionMode                `json:"actionMode"`
	MaxDurationSeconds  *int                      `json:"maxDurationSeconds,omitempty"`
	ModelAuthoredPrompt bool                      `json:"modelAuthoredPrompt,omitempty"`
	CompletedReason     string                    `json:"completedReason,omitempty"`
	RuntimeID           string                    `json:"runtimeId,omitempty"`
	ModelGatewayID      string                    `json:"modelGatewayId,omitempty"`
	ModelID             string                    `json:"modelId,omitempty"`
	Enabled             bool                      `json:"enabled"`
	Generation          int64                     `json:"generation"`
	GraceSeconds        int                       `json:"graceSeconds"`
	RetentionKeepRuns   int                       `json:"retentionKeepRuns"`
	CaptureMemory       bool                      `json:"captureMemory"`
	NextRunAt           *time.Time                `json:"nextRunAt,omitempty"`
	LastRunAt           *time.Time                `json:"lastRunAt,omitempty"`
	LastStatus          string                    `json:"lastStatus,omitempty"`
	LastError           string                    `json:"lastError,omitempty"`
	UnreadCount         int                       `json:"unreadCount"`
	ActiveRunID         string                    `json:"activeRunId,omitempty"`
	LatestRunTitle      string                    `json:"latestRunTitle,omitempty"`
	LatestRunSummary    string                    `json:"latestRunSummary,omitempty"`
	LatestRunOutcome    ScheduleRunOutcome        `json:"latestRunOutcome,omitempty"`
	CreatedAt           time.Time                 `json:"createdAt"`
	UpdatedAt           time.Time                 `json:"updatedAt"`
}

// SkybotScheduleRun 记录一次定时触发的抢占、心跳、结果分类与 Inbox 投影状态。
type SkybotScheduleRun struct {
	ID                string                  `json:"id"`
	ScheduleID        string                  `json:"scheduleId"`
	UserID            string                  `json:"userId"`
	WorkspaceID       string                  `json:"workspaceId"`
	Generation        int64                   `json:"generation"`
	IdempotencyKey    string                  `json:"idempotencyKey"`
	ScheduledFor      time.Time               `json:"scheduledFor"`
	CollapsedCount    int                     `json:"collapsedCount"`
	Status            SkybotScheduleRunStatus `json:"status"`
	ConversationID    string                  `json:"conversationId,omitempty"`
	TurnID            string                  `json:"turnId,omitempty"`
	SandboxGeneration uint64                  `json:"sandboxGeneration,omitempty"`
	LastHeartbeatAt   *time.Time              `json:"lastHeartbeatAt,omitempty"`
	Outcome           ScheduleRunOutcome      `json:"outcome"`
	TriageState       ScheduleTriageState     `json:"triageState"`
	InboxTitle        string                  `json:"inboxTitle,omitempty"`
	InboxSummary      string                  `json:"inboxSummary,omitempty"`
	ReadAt            *time.Time              `json:"readAt,omitempty"`
	ArchivedAt        *time.Time              `json:"archivedAt,omitempty"`
	ErrorCode         string                  `json:"errorCode,omitempty"`
	ErrorMessage      string                  `json:"errorMessage,omitempty"`
	StartedAt         time.Time               `json:"startedAt"`
	FinishedAt        *time.Time              `json:"finishedAt,omitempty"`
	InputMessageID    string                  `json:"-"`
	ScheduleSnapshot  *SkybotSchedule         `json:"-"`
	DispatchStartedAt *time.Time              `json:"-"`
	NextCheckAt       *time.Time              `json:"-"`
	CancelRequestedAt *time.Time              `json:"-"`
	CancelReason      schedule.CancelReason   `json:"-"`
}

// SkybotScheduleInput 是创建或更新定时任务的业务输入。
type SkybotScheduleInput struct {
	ProjectID           string                    `json:"projectId,omitempty"`
	ConversationID      string                    `json:"conversationId,omitempty"`
	MachineID           string                    `json:"machineId,omitempty"`
	Name                string                    `json:"name"`
	ScheduleKind        SkybotScheduleKind        `json:"scheduleKind,omitempty"`
	CronExpr            string                    `json:"cronExpr,omitempty"`
	RunAt               *time.Time                `json:"runAt,omitempty"`
	UntilAt             *time.Time                `json:"untilAt,omitempty"`
	ScheduleSpec        json.RawMessage           `json:"scheduleSpec,omitempty"`
	Timezone            string                    `json:"timezone"`
	Prompt              string                    `json:"prompt"`
	SessionMode         SkybotScheduleSessionMode `json:"sessionMode,omitempty"`
	AutoArchive         bool                      `json:"autoArchive,omitempty"`
	ActionMode          ActionMode                `json:"actionMode,omitempty"`
	MaxDurationSeconds  *int                      `json:"maxDurationSeconds,omitempty"`
	ModelAuthoredPrompt bool                      `json:"modelAuthoredPrompt,omitempty"`
	RuntimeID           string                    `json:"runtimeId,omitempty"`
	ModelGatewayID      string                    `json:"modelGatewayId,omitempty"`
	ModelID             string                    `json:"modelId,omitempty"`
	Enabled             bool                      `json:"enabled"`
	GraceSeconds        int                       `json:"graceSeconds,omitempty"`
	RetentionKeepRuns   int                       `json:"retentionKeepRuns,omitempty"`
	CaptureMemory       bool                      `json:"captureMemory,omitempty"`
}

// ScheduleRunReport 表示定时运行中的 Agent 通过 skybot_schedule_report__v1 显式上报的分拣结论。
type ScheduleRunReport struct {
	Outcome ScheduleRunOutcome `json:"outcome"`
	Title   string             `json:"title,omitempty"`
	Summary string             `json:"summary,omitempty"`
}

// EffectiveIntervalSec 返回归一化后的最小触发间隔秒数。
func EffectiveIntervalSec(isPersonalSubscription bool, requestedSec int) int {
	floor := APIKeyMinIntervalSec
	if isPersonalSubscription {
		floor = SubscriptionMinIntervalSec
	}
	if requestedSec < floor {
		return floor
	}
	return requestedSec
}

// EffectiveGraceSec 返回不低于 60s 的宽限期秒数。
func EffectiveGraceSec(requestedSec int) int {
	if requestedSec < MinGraceWindowSec {
		return MinGraceWindowSec
	}
	return requestedSec
}

// EffectiveScheduleActionMode 计算定时任务生效权限，确保不超过工作区设置的最高权限上限。
func EffectiveScheduleActionMode(requested, workspaceMax ActionMode) ActionMode {
	if !ValidActionMode(requested) {
		requested = ActionModeAutomatic
	}
	if !ValidActionMode(workspaceMax) {
		return requested
	}
	if actionModeRank(requested) > actionModeRank(workspaceMax) {
		return workspaceMax
	}
	return requested
}

// EvaluateRunHealth 根据活性心跳与可选上限评估运行健康状态（对应 Lean 4 evaluateRunHealth）。
// 未设置 optionalMaxSec 时不设总时长上限，支持 24h+ 长程任务。
func EvaluateRunHealth(sandboxAlive bool, startedAt, lastHeartbeat, now time.Time, hbTimeout time.Duration, optionalMaxSec *int) ScheduleRunHealth {
	if hbTimeout <= 0 {
		hbTimeout = DefaultScheduleHeartbeatTimeout
	}
	if !sandboxAlive && !now.Before(lastHeartbeat.Add(hbTimeout)) {
		return RunHealthLostTimeout
	}
	if optionalMaxSec != nil && *optionalMaxSec > 0 {
		capAt := startedAt.Add(time.Duration(*optionalMaxSec) * time.Second)
		if !now.Before(capAt) {
			return RunHealthCapExceeded
		}
	}
	return RunHealthHealthyRunning
}

// ClassifySandboxWakeDecision 分类个人沙箱当前生命周期对应的派发决策（对应 Lean 4 classifyWakeDecision）。
func ClassifySandboxWakeDecision(snap PersonalSandboxSnapshot) SandboxWakeDecision {
	if snap.RecoveryRequired {
		return WakeDecisionFailClosed
	}
	if snap.Ready && snap.Healthy {
		return WakeDecisionDispatchDirect
	}
	if snap.Waking {
		return WakeDecisionEnqueueOnly
	}
	return WakeDecisionWakeAndEnqueue
}

// ReconcileRunOutcome 收敛 Turn 终态、可选 MCP 汇报与自动归档配置为最终 Inbox 状态。
// 失败与取消绝不自动归档；MCP 断连导致 report=nil 且 Turn 成功时按 finding 进入待查看。
func ReconcileRunOutcome(turnStatus TurnStatus, report *ScheduleRunReport, autoArchive bool) (ScheduleRunOutcome, ScheduleTriageState) {
	if turnStatus != TurnSucceeded {
		return ScheduleOutcomeFailed, ScheduleTriagePendingReview
	}
	if report != nil && report.Outcome == ScheduleOutcomeNoUpdate {
		if autoArchive {
			return ScheduleOutcomeNoUpdate, ScheduleTriageArchived
		}
		return ScheduleOutcomeNoUpdate, ScheduleTriagePendingReview
	}
	return ScheduleOutcomeFinding, ScheduleTriagePendingReview
}

// MarkTriageRead 幂等更新分拣已读状态，绝不把已归档状态翻回未读。
func MarkTriageRead(state ScheduleTriageState) ScheduleTriageState {
	if state == ScheduleTriagePendingReview {
		return ScheduleTriageRead
	}
	return state
}

// ScheduleIdempotencyKey 生成确定性幂等键，保证重复重试不会在 Runner 创建两条消息。
func ScheduleIdempotencyKey(scheduleID string, generation int64, scheduledFor time.Time) string {
	return "skybot-schedule:" + scheduleID + ":" + strconv.FormatInt(generation, 10) + ":" + scheduledFor.UTC().Format(time.RFC3339)
}

// ScheduleJitter 为周期性定时任务计算稳定的削峰随机抖动（0..maxJitter），避免整点集中触发。
func ScheduleJitter(scheduleID string, scheduledFor time.Time, maxJitter time.Duration) time.Duration {
	maxMs := maxJitter.Milliseconds()
	if maxMs <= 0 {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(scheduleID))
	_, _ = h.Write([]byte(scheduledFor.UTC().Format(time.RFC3339)))
	return time.Duration(int64(h.Sum32())%maxMs) * time.Millisecond
}

// ComputeCatchUp 计算到期后的下一次触发时间以及被合并跳过的漏跑次数。
func ComputeCatchUp(spec automation.CronSchedule, loc *time.Location, scheduledFor, now time.Time) (nextRunAt time.Time, collapsed int, ok bool) {
	cursor := scheduledFor.UTC()
	nowUTC := now.UTC()
	for range maxCatchUpWalkSteps {
		next, found := spec.Next(cursor, loc)
		if !found {
			return time.Time{}, collapsed, false
		}
		nextUTC := next.UTC()
		if nextUTC.After(nowUTC) {
			return nextUTC, collapsed, true
		}
		collapsed++
		cursor = nextUTC
	}
	next, found := spec.Next(nowUTC, loc)
	if !found {
		return time.Time{}, collapsed, false
	}
	return next.UTC(), collapsed, true
}

// ComputeNextScheduleFire 计算一次触发后的下一次计划时间；单次任务或超过 until_at 时返回 completed=true。
func ComputeNextScheduleFire(sched SkybotSchedule, scheduledFor, now time.Time) (nextRunAt *time.Time, collapsed int, completed bool, err error) {
	if sched.ScheduleKind == ScheduleKindOnce {
		return nil, 0, true, nil
	}
	spec, err := automation.ParseCron(sched.CronExpr)
	if err != nil {
		return nil, 0, false, err
	}
	loc, err := time.LoadLocation(sched.Timezone)
	if err != nil {
		return nil, 0, false, err
	}
	nextRun, skipped, hasNext := ComputeCatchUp(spec, loc, scheduledFor, now)
	if !hasNext {
		return nil, skipped, true, nil
	}
	if sched.UntilAt != nil && nextRun.After(sched.UntilAt.UTC()) {
		return nil, skipped, true, nil
	}
	nextUTC := nextRun.UTC()
	return &nextUTC, skipped, false, nil
}

func (r SkybotScheduleRun) CanDispatchWhenPaused(status SkybotScheduleStatus) bool {
	if status != ScheduleStatusPaused {
		return true
	}
	return r.ScheduleSnapshot != nil && r.ScheduleSnapshot.Status == ScheduleStatusPaused && r.IdempotencyKey == "skybot-schedule-manual:"+r.ScheduleID+":"+r.ID
}
