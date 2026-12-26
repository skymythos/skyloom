package remotetask

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
)

type interactionTaskPager interface {
	ListInteractionTasks(context.Context, string, int) (taskcontract.InteractionTaskPage, error)
}

// ListInteractionTasks 读取全部持久 Task 的稳定 keyset 页；不使用 recent 列表或进程缓存。
func (m *Manager) ListInteractionTasks(ctx context.Context, cursor string, limit int) (taskcontract.InteractionTaskPage, error) {
	pager, ok := m.repository.(interactionTaskPager)
	if !ok {
		return taskcontract.InteractionTaskPage{}, errors.New("persistent task pagination unavailable")
	}
	return pager.ListInteractionTasks(ctx, cursor, limit)
}
func (r *PostgresRepository) ListInteractionTasks(ctx context.Context, cursor string, limit int) (taskcontract.InteractionTaskPage, error) {
	if limit < 1 || limit > 100 {
		return taskcontract.InteractionTaskPage{}, errors.New("invalid task page size")
	}
	after := ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return taskcontract.InteractionTaskPage{}, err
		}
		after = string(raw)
	}
	rows, err := r.query.Query(ctx, "SELECT "+taskRecordColumns+" FROM task_orchestration_records WHERE task_id>$1 ORDER BY task_id LIMIT $2", after, limit+1)
	if err != nil {
		return taskcontract.InteractionTaskPage{}, err
	}
	defer rows.Close()
	page := taskcontract.InteractionTaskPage{Tasks: []taskcontract.InteractionTask{}}
	for rows.Next() {
		record, err := scanTaskRecord(rows)
		if err != nil {
			return taskcontract.InteractionTaskPage{}, err
		}
		page.Tasks = append(page.Tasks, interactionTask(record))
	}
	if err = rows.Err(); err != nil {
		return taskcontract.InteractionTaskPage{}, err
	}
	if len(page.Tasks) > limit {
		page.Tasks = page.Tasks[:limit]
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(page.Tasks[limit-1].TaskID))
	}
	return page, nil
}
func interactionTask(record persistedRecord) taskcontract.InteractionTask {
	return taskcontract.InteractionTask{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Title: record.Request.Title, CreatedByUserID: record.Request.CreatedByUserID}
}
func (m *Manager) GetInteractionTask(ctx context.Context, workspaceID, taskID string) (taskcontract.InteractionTask, error) {
	record, err := m.repository.Get(ctx, taskID)
	if errors.Is(err, errRecordNotFound) || err == nil && record.WorkspaceID != workspaceID {
		return taskcontract.InteractionTask{}, ErrTaskNotFound
	}
	if err != nil {
		return taskcontract.InteractionTask{}, err
	}
	return interactionTask(record), nil
}

// GetApprovalExecution 只读取真实 Runner 审批事实，绝不把降级快照当成 fresh。
func (m *Manager) GetApprovalExecution(ctx context.Context, workspaceID, taskID string) (runnerport.Execution, error) {
	record, err := m.repository.Get(ctx, taskID)
	if errors.Is(err, errRecordNotFound) || err == nil && record.WorkspaceID != workspaceID {
		return runnerport.Execution{}, ErrTaskNotFound
	}
	if err != nil {
		return runnerport.Execution{}, err
	}
	if record.Creation.Status != CreationSucceeded {
		return runnerport.Execution{WorkspaceID: workspaceID, TaskID: taskID}, nil
	}
	isClosed := record.TerminalAt != nil || record.SandboxDeleted || retiredLocalRecord(record)
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		if isClosed && (errors.Is(err, ErrTaskNotFound) || errors.Is(err, executioncore.ErrTargetUnavailable)) {
			return runnerport.Execution{WorkspaceID: workspaceID, TaskID: taskID}, nil
		}
		return runnerport.Execution{}, err
	}
	route.mu.RLock()
	runner := route.runner
	unavailable := route.archived || route.lost || route.deleting
	route.mu.RUnlock()
	if unavailable || runner == nil {
		if isClosed {
			return runnerport.Execution{WorkspaceID: workspaceID, TaskID: taskID}, nil
		}
		return runnerport.Execution{}, fmt.Errorf("%w: approval source unavailable", runnerport.ErrRemoteFailure)
	}
	result, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID})
	if err != nil {
		return runnerport.Execution{}, err
	}
	if result.TaskID != taskID || result.WorkspaceID != workspaceID {
		return runnerport.Execution{}, runnerport.ErrProtocolViolation
	}
	return result, nil
}

// SetTaskDeletedHook 注册 Task 删除完成后的回调，用于同步失效关联交互事项投影。
func (m *Manager) SetTaskDeletedHook(fn func(context.Context, string, string) error) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onTaskDeleted = fn
	m.mu.Unlock()
}

func (m *Manager) finalizeTaskDeletion(ctx context.Context, workspaceID, taskID string) error {
	if m.observabilityRuns != nil {
		if err := m.observabilityRuns.MarkTaskDeleted(ctx, workspaceID, taskID); err != nil {
			return fmt.Errorf("mark observability run task deleted: %w", err)
		}
	}
	m.mu.RLock()
	hook := m.onTaskDeleted
	m.mu.RUnlock()
	if hook != nil {
		return hook(ctx, workspaceID, taskID)
	}
	return nil
}

func (m *Manager) InteractionTaskViewRevision(ctx context.Context, owner, workspace string) (string, error) {
	repo, ok := m.repository.(*PostgresRepository)
	if !ok || repo.pool == nil {
		return "", nil
	}
	return notification.TaskViewRevision(ctx, repo.pool, owner, workspace)
}

func (m *Manager) InteractionTaskGenerations(ctx context.Context, owner, workspace string, ids []string) (map[string]uint64, error) {
	if owner == "" || workspace == "" || len(ids) > 100 {
		return nil, errors.New("invalid interaction task page")
	}
	records, err := m.interactionRecords(ctx, workspace, owner, ids)
	if err != nil {
		return nil, err
	}
	generations := make(map[string]uint64, len(records))
	for _, record := range records {
		if record.ActiveExecutionGeneration > 0 && currentApprovalTask(record, owner, workspace) {
			generations[record.TaskID] = uint64(record.ActiveExecutionGeneration)
		}
	}
	return generations, nil
}

func currentApprovalTask(record persistedRecord, owner, workspace string) bool {
	return record.WorkspaceID == workspace && summaryRuntimePresent(record) && record.Creation.Status == CreationSucceeded &&
		!retiredLocalRecord(record) && (record.Restore == nil || record.Restore.State != RestorePreparing) &&
		(!isPersonalTask(record) || record.Request.CreatedByUserID == owner)
}

func (m *Manager) interactionRecords(ctx context.Context, workspace, owner string, ids []string) ([]persistedRecord, error) {
	if repo, ok := m.repository.(*PostgresRepository); ok {
		return readQueueObservations(ctx, repo.query.Query, workspace, owner, ids, nil, false)
	}
	records := make([]persistedRecord, 0, len(ids))
	for _, id := range ids {
		record, err := m.repository.Get(ctx, id)
		if errors.Is(err, errRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}
