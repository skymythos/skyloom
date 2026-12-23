package remotetask

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

type taskRecordPage struct {
	Records []persistedRecord
	Total   int
}

type taskListRepository interface {
	ListPage(context.Context, taskcontract.ListQuery) (taskRecordPage, error)
}

// List 读取持久化摘要页，不同步访问 Runner。失联任务仍存在，数据库失败返回错误。
// 例如 workspace=w、page=2、size=20 → 该工作区第 21–40 条及同一查询范围的总数。
func (m *Manager) List(ctx context.Context, query taskcontract.ListQuery) (taskcontract.ListPage, error) {
	if !query.Valid() {
		return taskcontract.ListPage{}, errors.New("invalid task list query")
	}
	repository, ok := m.repository.(taskListRepository)
	if !ok {
		return taskcontract.ListPage{}, errors.New("persistent task list unavailable")
	}
	page, err := repository.ListPage(ctx, query)
	if err != nil {
		return taskcontract.ListPage{}, err
	}
	result := taskcontract.ListPage{Tasks: make([]TaskSnapshot, 0, len(page.Records)), Total: page.Total}
	for _, record := range page.Records {
		result.Tasks = append(result.Tasks, listedSnapshot(record))
	}
	return result, nil
}

const listTaskStatusSQL = `CASE
 WHEN status = 'lost' THEN 'failed'
 WHEN coalesce(payload->'creation'->>'status','succeeded') <> 'succeeded' THEN
  CASE payload->'creation'->>'status' WHEN 'failed' THEN 'failed' WHEN 'canceled' THEN 'canceled' ELSE 'creating' END
 WHEN payload->'finalSnapshot' IS NOT NULL
  AND coalesce(nullif(payload->'finalSnapshot'->>'executionGeneration','0'),'1') = active_execution_generation::text
  AND coalesce(nullif(payload->'finalSnapshot'->>'runtimeGeneration','0'),'1') = runtime_generation::text THEN payload->'finalSnapshot'->>'status'
 WHEN payload->'listSnapshot' IS NOT NULL
  AND coalesce(nullif(payload->'listSnapshot'->>'executionGeneration','0'),'1') = active_execution_generation::text
  AND coalesce(nullif(payload->'listSnapshot'->>'runtimeGeneration','0'),'1') = runtime_generation::text THEN payload->'listSnapshot'->>'status'
 ELSE 'running' END`

const listTaskWhereSQL = ` FROM task_orchestration_records WHERE workspace_id=$1
 AND ($2='' OR strpos(lower(coalesce(payload->'request'->>'title','') || ' ' || task_id),lower($2))>0)
 AND ($3='' OR (` + listTaskStatusSQL + `)=$3)
` + listTaskOwnerSQL

const listTaskOwnerSQL = ` AND (coalesce(payload->'request'->>'modelSource','')<>'subscription' OR (payload->'request'->>'createdByUserId'=$4 AND $4<>''))`

func InboxQueueSourceSQL() string {
	return QueueSourceSQL() + listTaskOwnerSQL
}

// ListPage 在同一只读快照中执行筛选、计数和分页，避免页数据与总数来自不同版本。
func (r *PostgresRepository) ListPage(ctx context.Context, query taskcontract.ListQuery) (taskRecordPage, error) {
	if !query.Valid() || r.pool == nil {
		return taskRecordPage{}, errors.New("invalid task list repository query")
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return taskRecordPage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	page := taskRecordPage{Records: []persistedRecord{}}
	principal, _ := iam.PrincipalFromContext(ctx)
	owner := principal.SubjectID
	if principal.IsService() {
		owner = ""
	}
	if err = tx.QueryRow(ctx, "SELECT count(*)"+listTaskWhereSQL, query.WorkspaceID, query.Query, query.Status, owner).Scan(&page.Total); err != nil {
		return taskRecordPage{}, err
	}
	rows, err := tx.Query(ctx, "SELECT "+taskRecordColumns+listTaskWhereSQL+" ORDER BY created_at DESC,task_id DESC LIMIT $5 OFFSET $6", query.WorkspaceID, query.Query, query.Status, owner, query.Size, (query.Page-1)*query.Size)
	if err != nil {
		return taskRecordPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		record, scanErr := scanTaskRecord(rows)
		if scanErr != nil {
			return taskRecordPage{}, scanErr
		}
		page.Records = append(page.Records, record)
	}
	if err = rows.Err(); err != nil {
		return taskRecordPage{}, err
	}
	return page, tx.Commit(ctx)
}

func listedSnapshot(record persistedRecord) TaskSnapshot {
	value := cachedTaskSnapshot(record)
	if record.Lost {
		value.Status = TaskFailed
	}
	value.RuntimeAvailable = !isPersonalTask(record) && record.Creation.Status == CreationSucceeded && !record.Lost && !record.SandboxDeleted && !record.DeletionPending
	value.ExecutionGeneration, value.RuntimeGeneration = record.ActiveExecutionGeneration, record.RuntimeGeneration
	// 学习回执属于创建者，列表不能把缓存中的私人回执传播给工作区其他成员。
	value.MemoryContribution = nil
	return value
}

func cachedTaskSnapshot(record persistedRecord) TaskSnapshot {
	value := initialSnapshot(record)
	if record.FinalSnapshot != nil && record.FinalSnapshot.Status == TaskCanceled {
		return record.FinalSnapshot.Clone()
	}
	if record.Creation.Status != CreationSucceeded {
		return value
	}
	for _, snapshot := range []*TaskSnapshot{record.ListSnapshot, record.FinalSnapshot} {
		if cachedSnapshotCurrent(record, snapshot) {
			value = snapshot.Clone()
		}
	}
	// 执行结果以终态快照为准，终态之后发布的 PR 仍接收摘要中的独立更新。
	if cachedSnapshotCurrent(record, record.ListSnapshot) && record.ListSnapshot.MergeRequest != nil {
		request := *record.ListSnapshot.MergeRequest
		value.MergeRequest = &request
	}
	return value
}

func cachedSnapshotCurrent(record persistedRecord, snapshot *TaskSnapshot) bool {
	return snapshot != nil && max(1, snapshot.ExecutionGeneration) == record.ActiveExecutionGeneration && max(1, snapshot.RuntimeGeneration) == record.RuntimeGeneration
}

func (m *Manager) persistPublishedMergeRequest(ctx context.Context, previous persistedRecord, request taskcontract.MergeRequestSnapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, exists := m.records[previous.TaskID]
	if !exists || !currentSummary(record, TaskSnapshot{ExecutionGeneration: previous.ActiveExecutionGeneration, RuntimeGeneration: previous.RuntimeGeneration}) {
		return nil
	}
	snapshot := listedSnapshot(record)
	snapshot.MergeRequest = &request
	record.ListSnapshot = &snapshot
	saved, err := m.repository.Save(ctx, record, record.Revision)
	if err == nil {
		m.records[previous.TaskID] = saved
	}
	return err
}

func (m *Manager) persistListSnapshot(ctx context.Context, snapshot TaskSnapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, exists := m.records[snapshot.TaskID]
	if !exists || !currentSummary(record, snapshot) {
		return nil
	}
	snapshot = snapshot.Clone()
	snapshot.MemoryContribution = nil
	if reflect.DeepEqual(record.ListSnapshot, &snapshot) {
		return nil
	}
	if record.ListSnapshot != nil && terminalListStatus(record.ListSnapshot.Status) && !terminalListStatus(snapshot.Status) {
		return nil
	}
	record.ListSnapshot = &snapshot
	saved, err := m.repository.Save(ctx, record, record.Revision)
	if err == nil {
		m.records[snapshot.TaskID] = saved
	}
	return err
}

func currentSummary(record persistedRecord, snapshot TaskSnapshot) bool {
	return summaryRuntimePresent(record) && record.ActiveExecutionGeneration == snapshot.ExecutionGeneration && record.RuntimeGeneration == snapshot.RuntimeGeneration
}

func summaryRuntimePresent(record persistedRecord) bool {
	return !record.Lost && !record.DeletionPending && !record.SandboxDeleted
}

func terminalListStatus(status TaskStatus) bool {
	return status == TaskCompleted || status == TaskFailed || status == TaskCanceled
}

// runSummaryRefresh 把实时状态刷新移出用户列表请求；四个 worker 限制探测并发和故障成本。
func (m *Manager) runSummaryRefresh(ctx context.Context) {
	defer m.wg.Done()
	m.summaryWorkerActive.Store(true)
	defer m.summaryWorkerActive.Store(false)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.refreshTaskSummaries(ctx)
			m.repairObservabilityIndex(ctx)
		}
	}
}

func (m *Manager) refreshableTasks() []string {
	m.mu.RLock()
	tasks := make([]string, 0, len(m.records))
	for id, record := range m.records {
		if isPersonalTask(record) {
			if record.FinalSnapshot == nil {
				tasks = append(tasks, id)
			}
			continue
		}
		if m.usesDurableTaskObservation(record) {
			continue
		}
		if record.Creation.Status == CreationSucceeded && record.TerminalAt == nil && summaryRuntimePresent(record) {
			tasks = append(tasks, id)
		}
	}
	m.mu.RUnlock()
	return tasks
}

func (m *Manager) refreshTaskSummaries(ctx context.Context) {
	m.refreshDurableTaskObservations(ctx)
	runTaskSummaryBatch(ctx, m.refreshableTasks(), m.refreshTaskSummary)
}

func runTaskSummaryBatch[T any](ctx context.Context, values []T, refresh func(context.Context, T)) {
	jobs := make(chan T)
	var workers sync.WaitGroup
	for range min(4, len(values)) {
		workers.Go(func() {
			for value := range jobs {
				refresh(ctx, value)
			}
		})
	}
	for _, value := range values {
		select {
		case jobs <- value:
		case <-ctx.Done():
			close(jobs)
			workers.Wait()
			return
		}
	}
	close(jobs)
	workers.Wait()
}

func (m *Manager) refreshTaskSummary(ctx context.Context, taskID string) {
	m.mu.RLock()
	record, exists := m.records[taskID]
	value := m.routes[taskID]
	m.mu.RUnlock()
	if exists && isPersonalTask(record) {
		if !m.now().Before(record.PersonalDeadline) {
			_, _ = m.personalSnapshot(ctx, record)
		}
		return
	}
	if value == nil {
		return
	}
	value.mu.RLock()
	ready := value.runner != nil && !value.deleting && !value.archived && !value.lost
	workspaceID := value.workspaceID
	value.mu.RUnlock()
	if !ready {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// 探测失败保留最后成功摘要；不删除任务，不将故障伪装为执行失败。
	_, _ = m.snapshot(ctx, value, workspaceID, taskID)
}

//go:embed migrations/010_task_active_observations.sql
var taskActiveObservationMigration string

func (r *PostgresRepository) migrateTaskObservation(ctx context.Context) error {
	if err := r.migrateTerminalNotifications(ctx); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, taskActiveObservationMigration); err != nil {
		return fmt.Errorf("migrate active Task observation index: %w", err)
	}
	return nil
}

const taskObservationBatchSize = 32

type activeTaskObservation struct {
	taskID      string
	workspaceID string
	revision    uint64
}

type activeTaskObservationSource interface {
	listActiveTaskObservations(context.Context, string, int) ([]activeTaskObservation, error)
}

const activeTaskObservationsSQL = `
SELECT task_id, workspace_id, revision
FROM task_orchestration_records
WHERE task_id > $1
  AND status = 'active'
  AND payload->>'terminalAt' IS NULL
  AND payload->'creation'->>'status' = 'succeeded'
  AND COALESCE(payload->'creation'->>'runId', '') <> ''
  AND COALESCE(payload->'request'->>'modelSource', '') NOT IN ('subscription', 'local_cli')
  AND COALESCE(payload->'sandbox'->>'id', '') <> ''
  AND payload->'sandbox'->>'taskId' = sandbox_id
ORDER BY task_id
LIMIT $2`

func (r *PostgresRepository) listActiveTaskObservations(ctx context.Context, afterID string, limit int) ([]activeTaskObservation, error) {
	rows, err := r.query.Query(ctx, activeTaskObservationsSQL, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var probes []activeTaskObservation
	for rows.Next() {
		var probe activeTaskObservation
		if err := rows.Scan(&probe.taskID, &probe.workspaceID, &probe.revision); err != nil {
			return nil, err
		}
		probes = append(probes, probe)
	}
	return probes, rows.Err()
}

func (m *Manager) usesDurableTaskObservation(record persistedRecord) bool {
	if !m.summaryWorkerActive.Load() {
		return false
	}
	_, durable := m.repository.(activeTaskObservationSource)
	return durable && hasDurableTaskRoute(record)
}

func hasDurableTaskRoute(record persistedRecord) bool {
	return record.Creation.RunID != "" && record.Creation.Status == CreationSucceeded && record.Sandbox.ID != "" &&
		record.SandboxID != "" && record.Sandbox.TaskID == record.SandboxID && boundTaskObservationHandle(record)
}

func boundTaskObservationHandle(record persistedRecord) bool {
	return (record.Sandbox.WorkspaceID == "" || record.Sandbox.WorkspaceID == record.WorkspaceID) &&
		(record.Sandbox.PublicTaskID == "" || record.Sandbox.PublicTaskID == record.TaskID)
}

func (m *Manager) refreshDurableTaskObservations(ctx context.Context) {
	source, ok := m.repository.(activeTaskObservationSource)
	if !ok || !m.summaryWorkerActive.Load() {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	probes, err := source.listActiveTaskObservations(probeCtx, m.activeObservationCursor, taskObservationBatchSize)
	cancel()
	if err != nil {
		return
	}
	m.activeObservationCursor = ""
	if len(probes) == taskObservationBatchSize {
		m.activeObservationCursor = probes[len(probes)-1].taskID
	}
	runTaskSummaryBatch(ctx, probes, m.refreshDurableTaskObservation)
}

func (m *Manager) loadTaskForObservation(ctx context.Context, hint activeTaskObservation) (persistedRecord, error) {
	m.mu.RLock()
	record, exists := m.records[hint.taskID]
	m.mu.RUnlock()
	if exists && record.Revision >= hint.revision && record.WorkspaceID == hint.workspaceID {
		return record, nil
	}
	record, err := m.repository.Get(ctx, hint.taskID)
	if err != nil {
		return persistedRecord{}, err
	}
	if record.WorkspaceID != hint.workspaceID {
		return persistedRecord{}, ErrTaskNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, exists := m.records[record.TaskID]
	if exists && current.Revision > record.Revision {
		return current, nil
	}
	if !exists {
		m.taskOrder = append(m.taskOrder, record.TaskID)
	}
	m.records[record.TaskID] = record
	return record, nil
}
