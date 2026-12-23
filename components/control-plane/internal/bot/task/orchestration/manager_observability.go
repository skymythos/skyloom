package remotetask

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (m *Manager) ensureObservabilityTask(ctx context.Context, workspaceID, taskID string) error {
	if m.observabilityRuns != nil {
		if _, err := m.observabilityRuns.GetByTask(ctx, workspaceID, taskID); err != nil {
			return ErrTaskNotFound
		}
	} else {
		m.mu.RLock()
		record, exists := m.records[taskID]
		m.mu.RUnlock()
		if !exists || record.WorkspaceID != workspaceID {
			return ErrTaskNotFound
		}
	}
	return nil
}

// ObservabilityContent is a deliberately separate, lazy path. Run summaries
// and trace queries never call it, which prevents message bodies from being
// prefetched into generic responses or browser caches.
func (m *Manager) ObservabilityContent(ctx context.Context, workspaceID, taskID string) (observability.Content, error) {
	if err := m.ensureObservabilityTask(ctx, workspaceID, taskID); err != nil {
		return observability.Content{}, err
	}
	if m.observabilityRuns != nil {
		run, err := m.observabilityRuns.GetByTask(ctx, workspaceID, taskID)
		if err != nil {
			return observability.Content{}, err
		}
		if run.Availability == observabilityrun.AvailabilityExpired || run.Availability == observabilityrun.AvailabilityPurged {
			return reportFromObservabilityRunIndex(run).Content, nil
		}
	}
	if contentBackend, ok := m.observabilityBackend.(observability.ContentBackend); ok {
		return contentBackend.QueryTaskContent(ctx, observability.TaskQuery{WorkspaceID: workspaceID, TaskID: taskID})
	}
	report, err := m.Observability(ctx, workspaceID, taskID)
	if err != nil {
		return observability.Content{}, err
	}
	return report.Content, nil
}

type ObservabilityRunDetail = taskcontract.ObservabilityRunDetail

func (m *Manager) ensureObservabilityRun(ctx context.Context, record persistedRecord) (observabilityrun.Run, error) {
	if m.observabilityRuns == nil {
		return observabilityrun.Run{}, errors.New("observability run index is unavailable")
	}
	workloadKind, workloadID := observabilityWorkload(record.Request)
	modelID := record.Request.ModelRef.Model
	run, err := m.observabilityRuns.Ensure(ctx, observabilityrun.EnsureRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, ProjectID: record.Request.ProjectID, OwnerUserID: record.Request.CreatedByUserID, Title: record.Request.Title, Repository: record.Request.Repository, FlowID: record.Request.FlowID, FlowVersion: record.Request.FlowVersion, WorkloadKind: workloadKind, WorkloadID: workloadID, ModelID: modelID, Status: string(initialSnapshot(record).Status), StartedAt: record.Creation.AcceptedAt})
	if err != nil {
		m.observabilityRepair.Store(record.TaskID, m.now().Add(30*time.Second))
	}
	return run, err
}

func (m *Manager) markObservabilityRunTerminal(ctx context.Context, record persistedRecord, status TaskStatus, endedAt time.Time) error {
	if m.observabilityRuns == nil {
		return nil
	}
	if _, err := m.ensureObservabilityRun(ctx, record); err != nil {
		return err
	}
	_, err := m.observabilityRuns.MarkTerminal(ctx, record.WorkspaceID, record.TaskID, string(status), endedAt)
	if err != nil {
		m.observabilityRepair.Store(record.TaskID, m.now().Add(30*time.Second))
	}
	return err
}

func observabilityWorkload(request CreateRequest) (string, string) {
	if request.RuntimeClass == "serverless" {
		if request.WorkloadID != "" {
			return "serverless_agent_bot", request.WorkloadID
		}
		return "serverless_agent_bot", request.FlowID
	}
	return "workflow", request.FlowID
}

func (m *Manager) ListObservabilityRuns(ctx context.Context, workspaceID string) ([]observabilityrun.Run, error) {
	if m.observabilityRuns == nil {
		return nil, errors.New("observability run index is unavailable")
	}
	if err := m.reconcileTerminalObservabilityRuns(ctx, workspaceID); err != nil {
		return nil, fmt.Errorf("reconcile terminal observability runs: %w", err)
	}
	return m.observabilityRuns.List(ctx, workspaceID)
}

// QueryObservabilityRuns applies authorization-ready filters and pagination in
// the durable Run repository. Callers must set OwnerUserID before invoking it.
func (m *Manager) QueryObservabilityRuns(ctx context.Context, query observabilityrun.Query) (observabilityrun.Page, error) {
	if m.observabilityRuns == nil {
		return observabilityrun.Page{}, errors.New("observability run index is unavailable")
	}
	return m.observabilityRuns.Query(ctx, query)
}

func (m *Manager) QueryObservabilitySessions(ctx context.Context, query observabilityrun.Query) (observabilityrun.SessionPage, error) {
	if m.observabilityRuns == nil {
		return observabilityrun.SessionPage{}, errors.New("observability run index is unavailable")
	}
	return m.observabilityRuns.Sessions(ctx, query)
}

func (m *Manager) WorkspaceObservability(ctx context.Context, query observabilityrun.Query, location *time.Location, bucket time.Duration) (observabilityrun.WorkspaceReport, error) {
	if m.observabilityRuns == nil {
		return observabilityrun.WorkspaceReport{}, errors.New("observability run index is unavailable")
	}
	return m.observabilityRuns.Workspace(ctx, query, location, bucket)
}

func (m *Manager) ObservabilityStatus(ctx context.Context) map[string]any {
	indexAvailable := m.observabilityRuns != nil
	result := map[string]any{
		"runIndex": map[string]any{"available": indexAvailable, "evidence": "postgresql_run_index"},
	}
	if m.observabilityBackend == nil {
		result["traceDetail"] = map[string]any{"available": false, "evidence": "not_configured"}
		return result
	}
	health := m.observabilityBackend.Health(ctx)
	detail := "unavailable"
	if health.Available {
		detail = "healthy"
	}
	result["traceDetail"] = map[string]any{"name": health.Name, "available": health.Available, "checkedAt": health.CheckedAt, "detail": detail, "evidence": "backend_health_probe"}
	return result
}

func (m *Manager) ResolveObservabilityRunByTask(ctx context.Context, workspaceID, taskID string) (observabilityrun.Run, error) {
	if m.observabilityRuns == nil {
		return observabilityrun.Run{}, ErrTaskNotFound
	}
	run, err := m.observabilityRuns.GetByTask(ctx, workspaceID, taskID)
	if errors.Is(err, observabilityrun.ErrRunNotFound) {
		return observabilityrun.Run{}, ErrTaskNotFound
	}
	return run, err
}

func reportFromObservabilityRunIndex(run observabilityrun.Run) observability.Report {
	availability := observability.AvailabilityPartial
	warning := "GreptimeDB 尚未查询到该 Run 的 Trace 明细；当前显示持久执行统计"
	if run.Availability == observabilityrun.AvailabilityExpired || run.Availability == observabilityrun.AvailabilityPurged {
		availability = observability.AvailabilityExpired
		warning = "该 Run 的 Trace 明细已到期或已清除；当前只保留审计索引"
	}
	warnings := []string{warning}
	overview := observability.Overview{
		TaskID: run.TaskID, TraceID: run.TraceID, Availability: availability, Status: run.Status,
		FlowID: run.FlowID, FlowVersion: run.FlowVersion, StartedAt: run.StartedAt, EndedAt: run.EndedAt,
		DurationMS: run.DurationMillis, AgentTurns: run.Turns, ToolCalls: run.ToolCalls,
		Tokens: observability.TokenUsage{Input: run.InputTokens, Output: run.OutputTokens, Unclassified: run.UnclassifiedTokens, Reasoning: run.ReasoningTokens, CacheRead: run.CacheReadTokens, CacheWrite: run.CacheWriteTokens}, WorkNodes: []observability.StageRollup{}, Warnings: append([]string(nil), warnings...),
	}
	if run.CostKnown || run.EstimatedCostUSD > 0 {
		overview.Cost = observability.CostSummary{Available: run.CostKnown, Currency: "USD", EstimatedUSD: run.EstimatedCostUSD}
	}
	return observability.Report{
		Overview: overview,
		Trace:    observability.Trace{TaskID: run.TaskID, TraceID: run.TraceID, Availability: availability, Spans: []observability.Span{}, Warnings: append([]string(nil), warnings...)},
		Metrics:  observability.Metrics{TaskID: run.TaskID, TraceID: run.TraceID, Availability: availability, Series: []observability.Series{}, Warnings: append([]string(nil), warnings...)},
		Content:  observability.Content{TaskID: run.TaskID, TraceID: run.TraceID, Availability: availability, Items: []observability.ContentRecord{}, Warnings: []string{observability.ContentBoundaryWarning, "Prompt / Response 正文仅通过独立按需接口读取"}},
	}
}

func (m *Manager) PurgeObservabilityRun(ctx context.Context, workspaceID, runID, userID string) error {
	if m.observabilityRuns == nil {
		return ErrTaskNotFound
	}
	run, err := m.observabilityRuns.Get(ctx, workspaceID, runID)
	if errors.Is(err, observabilityrun.ErrRunNotFound) {
		return ErrTaskNotFound
	} else if err != nil {
		return err
	}
	purger, ok := m.observabilityBackend.(observability.Purger)
	if !ok {
		return errors.New("observability backend does not support purge")
	}
	if err := purger.PurgeTask(ctx, observability.TaskQuery{WorkspaceID: workspaceID, TaskID: run.TaskID}); err != nil {
		return fmt.Errorf("purge observability backend: %w", err)
	}
	return m.observabilityRuns.Purge(ctx, workspaceID, runID, userID)
}

// QueueMessage 在当前身份与模型权限复验后发送普通会话消息；不创建恢复命令或新的 DAG Attempt。

// Planning spans may reach storage before a Runner exists or its task root is
// flushed. Preserve the durable execution lifecycle while exposing that the
// trace is incomplete; otherwise reading telemetry can erase a failed Run.
func isTerminalRunStatus(status string) bool {
	return status == "completed" || status == "failed" || status == "canceled"
}

func reportWithRunLifecycle(run observabilityrun.Run, report observability.Report) observability.Report {
	incomplete := report.Overview.Status == "" || report.Overview.StartedAt.IsZero()
	if report.Overview.Status == "" || isTerminalRunStatus(run.Status) {
		report.Overview.Status = run.Status
	}
	if report.Overview.StartedAt.IsZero() || run.StartedAt.Before(report.Overview.StartedAt) {
		report.Overview.StartedAt = run.StartedAt
	}
	if run.EndedAt != nil {
		report.Overview.EndedAt = run.EndedAt
		report.Overview.DurationMS = run.DurationMillis
	}
	if report.Overview.FlowID == "" {
		report.Overview.FlowID, report.Overview.FlowVersion = run.FlowID, run.FlowVersion
	}
	if incomplete {
		warning := "已收到部分执行明细，完整执行生命周期尚未到达；状态与耗时来自持久运行索引"
		report.Overview.Availability = observability.AvailabilityPartial
		report.Trace.Availability = observability.AvailabilityPartial
		report.Metrics.Availability = observability.AvailabilityPartial
		report.Overview.Warnings = append(report.Overview.Warnings, warning)
		report.Trace.Warnings = append(report.Trace.Warnings, warning)
	}
	report.Overview.DurationMS = run.DurationMillis
	report.Overview.AgentTurns, report.Overview.ToolCalls = run.Turns, run.ToolCalls
	report.Overview.Tokens = observability.TokenUsage{Input: run.InputTokens, Output: run.OutputTokens, Unclassified: run.UnclassifiedTokens, Reasoning: run.ReasoningTokens, CacheRead: run.CacheReadTokens, CacheWrite: run.CacheWriteTokens}
	report.Overview.Cost.Available = run.CostKnown
	report.Overview.Cost.Currency = "USD"
	report.Overview.Cost.EstimatedUSD = run.EstimatedCostUSD
	report.Overview.Cost.Status = ""
	return report
}

func traceMetadata(report observability.Report) observabilityrun.TraceUpdate {
	return observabilityrun.TraceUpdate{TraceID: report.Overview.TraceID, Partial: report.Overview.Availability == observability.AvailabilityPartial || report.Overview.Availability == observability.AvailabilityDegraded}
}

// QueueSourceSQL 返回统一列表的 Task 摘要来源，$1 为 workspace。
// owner 不收窄工作区 Task 权限；状态计算复用原列表的创建及 generation 围栏。
func QueueSourceSQL() string {
	return `SELECT 'task'::text AS source,task_id AS id,
 coalesce(payload->'request'->>'title','') AS title,(` + listTaskStatusSQL + `) AS status,created_at
 FROM task_orchestration_records WHERE workspace_id=$1`
}

// QueueSnapshots 在调用方的只读事务内投影本页 Task，不探测 Runner 或开启另一事务。
// workspace=w、ids=[t1] → 同一快照的 t1；无匹配返回空集合，损坏记录或读失败返回错误。
// 私人学习回执沿用原列表剥除规则，不能经统一列表泄露给工作区其他成员。
func QueueSnapshots(ctx context.Context, tx pgx.Tx, workspace string, ids []string) (map[string]taskcontract.Snapshot, error) {
	values := make(map[string]taskcontract.Snapshot, len(ids))
	if len(ids) == 0 {
		return values, nil
	}
	rows, err := tx.Query(ctx, "SELECT "+taskRecordColumns+" FROM task_orchestration_records WHERE workspace_id=$1 AND task_id=ANY($2::text[])", workspace, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		record, err := scanTaskRecord(rows)
		if err != nil {
			return nil, err
		}
		values[record.TaskID] = listedSnapshot(record)
	}
	return values, rows.Err()
}

type QueueFollowupSnapshot struct {
	Status    TaskStatus
	Questions map[string]QueueFollowupQuestion
}

type QueueFollowupQuestion struct{ State, Summary string }

//go:embed queries/task_followup.sql
var queueFollowupSQL string

func QueueFollowupSnapshots(ctx context.Context, pool *pgxpool.Pool, workspace, owner string, questionsByTask map[string][]string) (map[string]QueueFollowupSnapshot, error) {
	ids := slices.Collect(maps.Keys(questionsByTask))
	records, err := readQueueObservations(ctx, pool.Query, workspace, owner, ids, questionsByTask, false)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	values := make(map[string]QueueFollowupSnapshot, len(records))
	for _, record := range records {
		status, snapshot := queueFollowupObservation(record, now)
		value := QueueFollowupSnapshot{Status: status}
		if snapshot != nil {
			value.Questions = followupQuestions(record, snapshot.Questions, owner, questionsByTask[record.TaskID])
		}
		values[record.TaskID] = value
	}
	return values, nil
}

func QueueInboxQuestions(ctx context.Context, tx pgx.Tx, workspace, owner string, ids []string) (map[string][]uq.Question, error) {
	records, err := readQueueObservations(ctx, tx.Query, workspace, owner, ids, nil, true)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	values := make(map[string][]uq.Question, len(records))
	for _, record := range records {
		values[record.TaskID] = nil
		if isPersonalTask(record) {
			continue
		}
		_, snapshot := queueFollowupObservation(record, now)
		if snapshot == nil || snapshot.Status != TaskPaused {
			continue
		}
		values[record.TaskID] = inboxQuestions(record, snapshot.Questions, owner)
	}
	return values, nil
}

func readQueueObservations(ctx context.Context, query func(context.Context, string, ...any) (pgx.Rows, error), workspace, owner string, ids []string, questionsByTask map[string][]string, inbox bool) ([]persistedRecord, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := query(ctx, queueFollowupSQL, workspace, ids, owner, questionsByTask, inbox)
	if err != nil {
		return nil, fmt.Errorf("read task queue observations: %w", err)
	}
	defer rows.Close()
	records := make([]persistedRecord, 0, len(ids))
	for rows.Next() {
		record, err := scanTaskRecord(rows)
		if err != nil {
			return nil, err
		}
		if isPersonalTask(record) && (owner == "" || record.Request.CreatedByUserID != owner) {
			continue
		}
		records = append(records, record)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate task queue observations: %w", err)
	}
	return records, nil
}

func queueFollowupObservation(record persistedRecord, now time.Time) (TaskStatus, *TaskSnapshot) {
	if retiredLocalRecord(record) || record.DeletionPending || (record.Restore != nil && record.Restore.State == RestorePreparing) {
		return "", nil
	}
	if record.Creation.Status != CreationSucceeded {
		return followupCreationStatus(record.Creation.Status), nil
	}
	if isPersonalTask(record) && record.FinalSnapshot == nil && !now.Before(record.PersonalDeadline) {
		return TaskFailed, nil
	}
	snapshot := followupObservation(record)
	if snapshot == nil {
		return "", nil
	}
	return snapshot.Status, snapshot
}

func followupCreationStatus(status CreationStatus) TaskStatus {
	switch status {
	case CreationQueued, CreationRunning, CreationRetrying:
		return TaskCreating
	case CreationFailed:
		return TaskFailed
	default:
		return ""
	}
}

func followupObservation(record persistedRecord) *TaskSnapshot {
	if final := record.FinalSnapshot; currentFollowupObservation(record, final) && terminalListStatus(final.Status) {
		return final
	}
	snapshot := record.ListSnapshot
	if !currentFollowupObservation(record, snapshot) {
		return nil
	}
	if terminalListStatus(snapshot.Status) {
		return snapshot
	}
	if record.TerminalAt == nil && summaryRuntimePresent(record) && (snapshot.Status == TaskRunning || snapshot.Status == TaskPaused) {
		return snapshot
	}
	return nil
}

func currentFollowupObservation(record persistedRecord, snapshot *TaskSnapshot) bool {
	return snapshot != nil && snapshot.ExecutionGeneration > 0 && snapshot.RuntimeGeneration > 0 && matchesTaskObservation(record, *snapshot)
}

func followupQuestions(record persistedRecord, questions []uq.Question, owner string, ids []string) map[string]QueueFollowupQuestion {
	values := make(map[string]QueueFollowupQuestion, len(ids))
	for _, question := range questions {
		if question.ID != "" && slices.Contains(ids, question.ID) && followupQuestionInScope(record, question, owner) {
			values[question.ID] = QueueFollowupQuestion{State: question.State, Summary: question.Message}
		}
	}
	return values
}

func inboxQuestions(record persistedRecord, questions []uq.Question, owner string) []uq.Question {
	var values []uq.Question
	for _, question := range questions {
		if question.ID != "" && question.State == uq.StatePending && followupQuestionInScope(record, question, owner) {
			values = append(values, question)
		}
	}
	return values
}

func followupQuestionInScope(record persistedRecord, question uq.Question, owner string) bool {
	return question.UserID == owner && question.WorkspaceID == record.WorkspaceID &&
		(question.TaskScope == nil || (question.TaskScope.TaskID == record.TaskID && question.TaskScope.ExecutionGeneration == record.ActiveExecutionGeneration))
}

func (m *Manager) restoreObservabilityIndex() {
	if m.observabilityRuns == nil {
		return
	}
	for _, record := range m.records {
		_, err := m.ensureObservabilityRun(m.ctx, record)
		if err == nil && terminalListStatus(cachedTaskSnapshot(record).Status) {
			m.observabilityRepair.Store(record.TaskID, m.now())
		}
	}
}

func (m *Manager) repairObservabilityIndex(ctx context.Context) {
	if m.observabilityRuns == nil {
		return
	}
	now := m.now()
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	remaining := 32
	m.observabilityRepair.Range(func(key, value any) bool {
		if probeCtx.Err() != nil || remaining == 0 {
			return false
		}
		due := value.(time.Time)
		if due.After(now) {
			return true
		}
		remaining--
		taskID := key.(string)
		err := m.repairTaskObservability(probeCtx, taskID)
		if err != nil && !errors.Is(err, errRecordNotFound) {
			m.observabilityRepair.CompareAndSwap(key, value, now.Add(30*time.Second))
			return true
		}
		m.observabilityRepair.CompareAndDelete(key, value)
		return true
	})
}

func (m *Manager) repairTaskObservability(ctx context.Context, taskID string) error {
	record, err := m.repository.Get(ctx, taskID)
	if err != nil {
		return err
	}
	if _, err := m.ensureObservabilityRun(ctx, record); err != nil {
		return err
	}
	snapshot := cachedTaskSnapshot(record)
	if !terminalListStatus(snapshot.Status) {
		return nil
	}
	endedAt := m.now()
	if record.TerminalAt != nil {
		endedAt = *record.TerminalAt
	} else if record.Creation.CompletedAt != nil {
		endedAt = *record.Creation.CompletedAt
	}
	_, err = m.observabilityRuns.MarkTerminal(ctx, record.WorkspaceID, record.TaskID, string(snapshot.Status), endedAt)
	return err
}
