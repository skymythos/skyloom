package remotetask

import (
	"context"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"math"
	"time"
)

func (m *Manager) TaskWorkspace(ctx context.Context, principal iam.Principal, request taskworkspace.Request) (taskworkspace.Response, error) {
	if !request.Valid() {
		return taskworkspace.Response{}, runnerport.ErrInvalidRequest
	}
	client, intent, err := m.composerRoute(ctx, principal, request.Target.WorkspaceID, request.Target.TaskID)
	if err != nil {
		return taskworkspace.Response{}, err
	}
	workspace, ok := client.(runnerport.TaskWorkspaceClient)
	if !ok || m.authorizeCreation == nil {
		return taskworkspace.Response{}, taskpolicy.ErrUnavailable
	}
	value, err := m.route(request.Target.WorkspaceID, request.Target.TaskID)
	if err != nil {
		return taskworkspace.Response{}, err
	}
	value.lifecycleMu.Lock()
	defer value.lifecycleMu.Unlock()
	m.mu.RLock()
	record, exists := m.records[request.Target.TaskID]
	m.mu.RUnlock()
	if err = ownedLiveWorkspaceTask(record, exists, principal, request.Target.WorkspaceID); err != nil {
		return taskworkspace.Response{}, err
	}
	intent.CreatedByUserID = principal.SubjectID
	if _, err = m.authorizeCreation(ctx, intent); err != nil {
		return taskworkspace.Response{}, err
	}
	return workspace.TaskWorkspace(ctx, request, principal.SubjectID)
}

func ownedLiveWorkspaceTask(record persistedRecord, exists bool, principal iam.Principal, workspaceID string) error {
	if err := ownedComposerTask(record, exists, principal, workspaceID); err != nil {
		return err
	}
	if record.SandboxDeleted || record.Lost || record.DeletionPending {
		return ErrTaskNotFound
	}
	return nil
}

func (m *Manager) repositoryCloneBudget() clonebudget.Budget {
	if m.cloneBudget.Total <= 0 {
		return clonebudget.DefaultBudget()
	}
	return m.cloneBudget
}

// bootstrapWaitTimeout 区分仓库准备与 Runner 探测；能力物化另有五分钟上限。
// 已初始化的 Manager 的等待覆盖全部准备步骤，Runner 自身 readiness 仍使用较短探测预算。
func (m *Manager) bootstrapWaitTimeout() time.Duration {
	if m.cloneBudget.Total <= 0 {
		return m.readyTimeout
	}
	return m.cloneBudget.BootstrapTimeout(m.readyTimeout)
}

func validTaskWorkspaceReferences(message taskcontract.SessionComposerMessage) bool {
	if message.Composer == nil || len(message.Composer.WorkspaceReferences) == 0 {
		return true
	}
	if message.ExpectedExecutionGeneration > math.MaxInt {
		return false
	}
	scope := taskworkspace.Scope{WorkspaceID: message.WorkspaceID, TaskID: message.TaskID, WorkNodeID: message.WorkNodeID, SessionID: message.SessionID, Attempt: message.ExpectedAttempt, ExecutionGeneration: int(message.ExpectedExecutionGeneration), RuntimeGeneration: message.ExpectedRuntimeGeneration}
	return taskworkspace.ValidateReferences(message.Composer.WorkspaceReferences, scope)
}
