package remotetask

import (
	"context"
	"errors"
	"fmt"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"strings"
	"time"
)

// The terminal Task record, immutable learning snapshot, and reference-only
// employee work item must commit together. Other repository implementations
// retain their existing terminal Save behavior.
type terminalLearningRepository interface {
	SaveTerminalWithLearning(context.Context, persistedRecord, uint64, TaskSnapshot, *TaskMemoryContributionDelivery) (persistedRecord, error)
	TaskLearningSnapshot(context.Context, string, string, int) (TaskSnapshot, error)
}

// LearningSnapshot reads the immutable terminal generation rather than a
// possibly restored or rerun live route. Authorization remains with caller.
func (m *Manager) LearningSnapshot(ctx context.Context, workspaceID, taskID string, generation int) (TaskSnapshot, error) {
	if m == nil || workspaceID == "" || taskID == "" || generation < 1 {
		return TaskSnapshot{}, ErrTaskNotFound
	}
	reader, ok := m.repository.(interface {
		TaskLearningSnapshot(context.Context, string, string, int) (TaskSnapshot, error)
	})
	if !ok {
		return TaskSnapshot{}, ErrTaskNotFound
	}
	return reader.TaskLearningSnapshot(ctx, workspaceID, taskID, generation)
}

// HistoricalLearningSnapshots 返回 Task 历史扫描的完整性信号。
// List 的展示合同会跳过依赖失败；学习不能把漏扫说成空历史，因此读取失败直接返回错误。
func (m *Manager) HistoricalLearningSnapshots(ctx context.Context, workspaceID string) ([]TaskSnapshot, error) {
	if m == nil || workspaceID == "" {
		return nil, errors.New("invalid Task learning workspace")
	}
	records, err := m.repository.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Task learning history: %w", err)
	}
	results, frozenTasks, err := m.frozenLearningSnapshots(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		snapshot, include, err := m.historicalRecordSnapshot(ctx, workspaceID, record, frozenTasks)
		if err != nil {
			return nil, err
		}
		if include {
			results = append(results, snapshot)
		}
	}
	return results, nil
}

func (m *Manager) frozenLearningSnapshots(ctx context.Context, workspaceID string) ([]TaskSnapshot, map[string]bool, error) {
	frozenTasks := map[string]bool{}
	reader, ok := m.repository.(interface {
		HistoricalTaskLearningSnapshots(context.Context, string) ([]TaskSnapshot, error)
	})
	if !ok {
		return nil, frozenTasks, nil
	}
	frozen, readErr := reader.HistoricalTaskLearningSnapshots(ctx, workspaceID)
	if readErr != nil {
		return nil, nil, fmt.Errorf("read terminal Task learning history: %w", readErr)
	}
	for _, snapshot := range frozen {
		frozenTasks[snapshot.TaskID] = true
	}
	return frozen, frozenTasks, nil
}

func (m *Manager) historicalRecordSnapshot(ctx context.Context, workspaceID string, record persistedRecord, frozenTasks map[string]bool) (TaskSnapshot, bool, error) {
	if record.WorkspaceID != workspaceID || (record.TerminalAt != nil && frozenTasks[record.TaskID]) {
		return TaskSnapshot{}, false, nil
	}
	m.cacheCreationRecord(record)
	if record.Creation.Status != CreationSucceeded {
		return initialSnapshot(record), true, nil
	}
	route, err := m.route(workspaceID, record.TaskID)
	if err != nil {
		return TaskSnapshot{}, false, fmt.Errorf("resolve Task %s learning route: %w", record.TaskID, err)
	}
	requestCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	snapshot, err := m.snapshot(requestCtx, route, workspaceID, record.TaskID)
	if err != nil {
		return TaskSnapshot{}, false, fmt.Errorf("read Task %s learning snapshot: %w", record.TaskID, err)
	}
	return snapshot, true, nil
}

type failedTaskMemoryRetryRepository interface {
	RetryFailedTaskMemoryContribution(context.Context, string, int, string, time.Time) error
}

// RetryTaskLearning 只重排当前执行代失败的 outbox；输入的用户必须是 Task 创建者，
// 同一 key 重放保持成功，不触发 Runner、Workflow 或新的任务执行。
func (m *Manager) RetryTaskLearning(ctx context.Context, workspaceID, taskID, userID, key string) error {
	workspaceID, taskID, userID, key = strings.TrimSpace(workspaceID), strings.TrimSpace(taskID), strings.TrimSpace(userID), strings.TrimSpace(key)
	if workspaceID == "" || taskID == "" || userID == "" || key == "" {
		return taskcontract.ErrTaskLearningNotRetryable
	}
	record, err := m.loadOwnedRetryRecord(ctx, workspaceID, taskID, userID)
	if err != nil {
		return err
	}
	repository, ok := m.repository.(failedTaskMemoryRetryRepository)
	if !ok || record.ActiveExecutionGeneration < 1 {
		return taskcontract.ErrTaskLearningNotRetryable
	}
	err = repository.RetryFailedTaskMemoryContribution(ctx, taskID, record.ActiveExecutionGeneration, key, time.Now().UTC())
	if errors.Is(err, errRecordConflict) {
		return taskcontract.ErrTaskLearningNotRetryable
	}
	return err
}

func (m *Manager) loadOwnedRetryRecord(ctx context.Context, workspaceID, taskID, userID string) (persistedRecord, error) {
	record, err := m.repository.Get(ctx, taskID)
	if errors.Is(err, errRecordNotFound) {
		return persistedRecord{}, taskcontract.ErrTaskNotFound
	}
	if err != nil {
		return persistedRecord{}, err
	}
	if record.WorkspaceID != workspaceID || record.Request.CreatedByUserID != userID {
		return persistedRecord{}, taskcontract.ErrTaskNotFound
	}
	return record, nil
}
