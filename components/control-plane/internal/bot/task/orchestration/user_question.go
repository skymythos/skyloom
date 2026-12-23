package remotetask

import (
	"context"
	"fmt"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

var _ taskcontract.TaskQuestionService = (*Manager)(nil)

// ListTaskQuestions 从受 Workspace/Task 路由约束的运行端读真实快照；运行端不可达返回错误而非空列表。
func (m *Manager) ListTaskQuestions(ctx context.Context, workspaceID, taskID string) ([]uq.Question, error) {
	if workspaceID == "" || taskID == "" {
		return nil, uq.ErrInvalid
	}
	creating := m.hasCreatingRecord(workspaceID, taskID)
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		if creating {
			return []uq.Question{}, nil
		}
		return nil, err
	}
	route.mu.RLock()
	archived := route.archived
	runner := route.runner
	lost := route.lost
	status := route.last.Status
	fallback := append([]uq.Question{}, route.last.Clone().Questions...)
	route.mu.RUnlock()
	terminal := status == TaskCompleted || status == TaskFailed || status == TaskCanceled
	if archived || (terminal && (runner == nil || lost)) || (!lost && runner == nil && (creating || status == TaskCreating || status == "")) {
		return fallback, nil
	}
	if runner == nil || lost {
		return nil, errRunnerNotPublished
	}
	value, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID})
	if err != nil {
		if terminal {
			return fallback, nil
		}
		return nil, mapRunnerPortError(err)
	}
	return append([]uq.Question{}, value.Questions...), nil
}

func (m *Manager) hasCreatingRecord(workspaceID, taskID string) bool {
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != workspaceID || retiredLocalRecord(record) {
		return false
	}
	return record.Creation.Status != "" && record.Creation.Status != CreationSucceeded && record.Creation.Status != CreationFailed
}

// RespondTaskQuestion 将同一幂等意图交给 Runner 校验版本与执行代次。返回 answered 只说明保存成功，不能据此宣称节点运行。
func (m *Manager) RespondTaskQuestion(ctx context.Context, input taskcontract.TaskQuestionResponse) (uq.Question, error) {
	if input.WorkspaceID == "" || input.TaskID == "" || input.RequestedByUserID == "" || input.WorkNodeID == "" || input.Attempt == 0 || input.ExpectedExecutionGeneration == 0 || uq.ValidateRespond(input.RespondRequest) != nil {
		return uq.Question{}, uq.ErrInvalid
	}
	route, err := m.route(input.WorkspaceID, input.TaskID)
	if err != nil {
		return uq.Question{}, err
	}
	route.lifecycleMu.Lock()
	defer route.lifecycleMu.Unlock()
	route.mu.RLock()
	runner := route.runner
	unavailable := route.archived || route.lost || route.deleting || runner == nil
	route.mu.RUnlock()
	if unavailable {
		return uq.Question{}, runnerport.ErrQuestionConflict
	}
	if err := m.authorizePersonalTaskContinuation(ctx, input.WorkspaceID, input.TaskID); err != nil {
		return uq.Question{}, err
	}
	value, err := runner.ApplyCommand(ctx, runnerport.ApplyCommandRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: input.WorkspaceID, TaskID: input.TaskID}, RequestedByUserID: input.RequestedByUserID, IdempotencyKey: input.IdempotencyKey,
		Command: runnerport.RespondQuestionCommand{QuestionID: input.QuestionID, Action: input.Action, Answers: input.Answers, ExpectedRevision: input.ExpectedRevision, WorkNodeID: input.WorkNodeID, Attempt: input.Attempt, ExpectedExecutionGeneration: input.ExpectedExecutionGeneration},
	})
	if err != nil {
		return uq.Question{}, mapRunnerPortError(err)
	}
	for _, question := range value.Questions {
		if question.ID == input.QuestionID {
			scope := question.TaskScope
			if question.WorkspaceID != input.WorkspaceID || scope == nil || scope.TaskID != input.TaskID || scope.WorkNodeID != input.WorkNodeID || scope.Attempt != int(input.Attempt) || scope.ExecutionGeneration != int(input.ExpectedExecutionGeneration) {
				return uq.Question{}, fmt.Errorf("%w: mismatched responded question scope", runnerport.ErrProtocolViolation)
			}
			return question, nil
		}
	}
	return uq.Question{}, fmt.Errorf("%w: missing responded question", runnerport.ErrProtocolViolation)
}
