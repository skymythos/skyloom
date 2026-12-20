package remotetask

import (
	"context"
	"crypto/hmac"
	"strings"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (m *Manager) taskCLIEnvironment(request CreateRequest) []sandbox.EnvVar {
	if m.taskCLIURL == "" {
		return nil
	}
	return []sandbox.EnvVar{{Name: "FUSION_TASK_CLI_ENDPOINT", Value: m.taskCLIURL}, {Name: "FUSION_TASK_CLI_CONNECTION_ID", Value: request.LarkConnectionID}}
}

// AuthorizeTaskCLI 将 Runner 身份、当前执行代次和原创建者的实时权限绑定；旧 Pod/Attempt 不能重放。
func (m *Manager) AuthorizeTaskCLI(ctx context.Context, bearer string, request runnerv1.TaskCLIRequest) (iam.Principal, string, error) {
	if !request.Valid() || strings.TrimSpace(bearer) == "" {
		return iam.Principal{}, "", ErrTaskNotFound
	}
	record, err := m.repository.Get(ctx, request.TaskID)
	if err != nil || !m.validTaskCLIRecord(record, bearer, request) {
		return iam.Principal{}, "", ErrTaskNotFound
	}
	authorized, err := m.authorizeCreation(ctx, record.Request)
	if err != nil {
		return iam.Principal{}, "", err
	}
	principal, ok := taskCLIPrincipal(authorized, record.Request.CreatedByUserID)
	if !ok {
		return iam.Principal{}, "", ErrTaskNotFound
	}
	snapshot, err := m.taskCLISnapshot(authorized, record)
	if err != nil || !validTaskCLIAttempt(snapshot, request) {
		return iam.Principal{}, "", ErrTaskNotFound
	}
	if err := m.authorizeTaskCLIMessage(authorized, principal, request); err != nil {
		return iam.Principal{}, "", err
	}
	return principal, record.Request.LarkConnectionID, nil
}

// StartExecution 可先派发节点再返回；创建回执未落地时仍以已冻结 Runner 的实际执行为准。
func (m *Manager) taskCLISnapshot(ctx context.Context, record persistedRecord) (TaskSnapshot, error) {
	if record.Creation.Status != CreationRunning || record.Creation.Step != CreationStartingExecution {
		return m.Snapshot(ctx, record.WorkspaceID, record.TaskID)
	}
	if m.dialRunnerAccess == nil {
		return TaskSnapshot{}, ErrTaskNotFound
	}
	runner, err := m.dialRunnerAccess(record.Sandbox.RunnerAccess, m.runnerToken(record.SandboxID))
	if err != nil {
		return TaskSnapshot{}, err
	}
	defer closeRunner(runner)
	execution, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID})
	if err != nil || execution.TaskID != record.TaskID || execution.WorkspaceID != record.WorkspaceID {
		return TaskSnapshot{}, ErrTaskNotFound
	}
	return executionSnapshot(execution), nil
}

func (m *Manager) validTaskCLIRecord(record persistedRecord, bearer string, request runnerv1.TaskCLIRequest) bool {
	return record.WorkspaceID == request.WorkspaceID && record.TaskID == request.TaskID &&
		!record.SandboxDeleted && !record.Lost && !record.DeletionPending &&
		record.RuntimeGeneration == request.RuntimeGeneration && record.ActiveExecutionGeneration == request.ExecutionGeneration &&
		hmac.Equal([]byte(bearer), []byte(m.runnerToken(record.SandboxID)))
}

func validTaskCLIAttempt(snapshot TaskSnapshot, request runnerv1.TaskCLIRequest) bool {
	if !snapshot.RuntimeAvailable || snapshot.RuntimeGeneration != request.RuntimeGeneration || snapshot.ExecutionGeneration != request.ExecutionGeneration {
		return false
	}
	for _, node := range snapshot.WorkNodes {
		if node.ID == request.WorkNodeID {
			return validTaskCLIStage(snapshot.Status, node, request)
		}
	}
	return false
}

func validTaskCLIStage(status TaskStatus, node StageSnapshot, request runnerv1.TaskCLIRequest) bool {
	if node.Attempt != request.Attempt {
		return false
	}
	if request.SessionID != "" {
		return (status == TaskCompleted || status == TaskFailed) && (node.Status == StageCompleted || node.Status == StageFailed)
	}
	return status == TaskRunning && node.Status == StageRunning
}

// 终态 Attempt 只允许当前原生会话中正在处理的消息换租约；排队、暂停或已完成消息不能重放。
func (m *Manager) authorizeTaskCLIMessage(ctx context.Context, principal iam.Principal, request runnerv1.TaskCLIRequest) error {
	if request.SessionID == "" {
		return nil
	}
	state, err := m.readComposerQueue(ctx, principal, request.WorkspaceID, request.TaskID, request.WorkNodeID)
	if err != nil {
		return err
	}
	if validTaskCLIMessageScope(state, request) {
		for _, item := range state.Items {
			if item.ID == request.MessageID && item.Status == "running" {
				return nil
			}
		}
	}
	return ErrTaskNotFound
}

func validTaskCLIMessageScope(state runnerv1.SessionQueue, request runnerv1.TaskCLIRequest) bool {
	return state.WorkspaceID == request.WorkspaceID && state.TaskID == request.TaskID &&
		state.WorkNodeID == request.WorkNodeID && state.SessionID == request.SessionID && !state.Paused
}

func taskCLIPrincipal(ctx context.Context, owner string) (iam.Principal, bool) {
	principal, ok := iam.PrincipalFromContext(ctx)
	return principal, ok && principal.SubjectID == owner && !principal.IsService()
}
