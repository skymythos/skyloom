package remotetask

import (
	"context"
	"fmt"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

// DecideCompletionApproval 保留原 HTTP error-only 合同；实际结果由结果接口读取。
func (m *Manager) DecideCompletionApproval(ctx context.Context, input taskcontract.CompletionApprovalInput) error {
	_, err := m.DecideCompletionApprovalWithResult(ctx, input)
	return err
}

// DecideCompletionApprovalWithResult 返回真实 Runner 快照；即使本地代次保存失败，
// 已产生的远端结果仍随 error 返回，调用方应核对原命令而不是重新派发。
func (m *Manager) DecideCompletionApprovalWithResult(ctx context.Context, input taskcontract.CompletionApprovalInput) (runnerport.Execution, error) {
	return m.DecideCompletionApprovalAuthorized(ctx, input, nil)
}

// DecideCompletionApprovalAuthorized 重读实时资格后立即派发；后台不能沿用受理时身份。
func (m *Manager) DecideCompletionApprovalAuthorized(ctx context.Context, input taskcontract.CompletionApprovalInput, authorize func(context.Context) error) (runnerport.Execution, error) {
	request, err := completionApprovalCommand(input)
	if err != nil {
		return runnerport.Execution{}, err
	}
	value, err := m.route(input.WorkspaceID, input.TaskID)
	if err != nil {
		return runnerport.Execution{}, err
	}
	value.lifecycleMu.Lock()
	defer value.lifecycleMu.Unlock()
	if authorize != nil {
		if err = authorize(ctx); err != nil {
			return runnerport.Execution{}, err
		}
	}
	result, err := value.runner.ApplyCommand(ctx, m.withApprovalPublish(ctx, input, request))
	if err != nil {
		return result, mapRunnerPortError(err)
	}
	return result, m.persistApprovalGeneration(input, result)
}

// withApprovalPublish 为可能让任务继续完成的决定附上当前 Git 发布凭据。Runner
// 重启后内存凭据丢失，批准后的 MR 发布依赖这里的凭据。凭据只随本次请求发送，
// 不进入命令指纹、任务记录或快照；解析失败时不阻止审批，Runner 沿用已有凭据，
// 没有凭据时按现有规则失败并要求重新授权。
func (m *Manager) withApprovalPublish(ctx context.Context, input taskcontract.CompletionApprovalInput, request runnerport.ApplyCommandRequest) runnerport.ApplyCommandRequest {
	command, ok := request.Command.(runnerport.ApprovalDecisionCommand)
	if !ok || command.Decision == runnerport.ApprovalReject || m.resolveGit == nil {
		return request
	}
	m.mu.RLock()
	record, exists := m.records[input.TaskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != input.WorkspaceID || strings.TrimSpace(record.Request.Repository) == "" {
		return request
	}
	repositoryURL, err := normalizeRepositoryURL(record.Request.Repository)
	if err != nil {
		return request
	}
	frozen := record.Request.Git
	resolved, err := m.resolveGit(ctx, record.Request.CreatedByUserID, repositoryURL, &gitconnector.Selection{ConnectorID: frozen.ConnectorID, ConnectorRevision: frozen.ConnectorRevision, Provider: gitconnector.Provider(frozen.Provider), RepositoryAuthority: frozen.RepositoryAuthority})
	if err != nil {
		return request
	}
	command.Publish = portPublish(m.publishConfig(resolved))
	request.Command = command
	return request
}

// GetCompletionApprovalResult 只读取源端回执，不修改 Task、调用 Apply 或推测决定。
// 旧 Runner 没有该能力时明确失败，不能退化为重放命令。
func (m *Manager) GetCompletionApprovalResult(ctx context.Context, input taskcontract.CompletionApprovalInput) (runnerport.CommandResult, error) {
	request, err := completionApprovalCommand(input)
	if err != nil {
		return runnerport.CommandResult{}, err
	}
	value, err := m.route(input.WorkspaceID, input.TaskID)
	if err != nil {
		return runnerport.CommandResult{}, err
	}
	reader, ok := value.runner.(runnerport.CommandResultReader)
	if !ok {
		return runnerport.CommandResult{}, fmt.Errorf("%w: command result lookup unavailable", runnerport.ErrRemoteFailure)
	}
	result, err := reader.GetCommandResult(ctx, request)
	return result, mapRunnerPortError(err)
}

// ReconcileCompletionApproval 只读核对 Runner 后修复本地代次，适用于响应丢失或
// Runner 成功但 Task 保存失败；不会再次执行审批。未知结果保持未知。
func (m *Manager) ReconcileCompletionApproval(ctx context.Context, input taskcontract.CompletionApprovalInput) (runnerport.CommandResult, error) {
	result, err := m.GetCompletionApprovalResult(ctx, input)
	if err != nil || result.Status != runnerport.CommandResultCompleted {
		return result, err
	}
	if result.Execution == nil {
		return result, runnerport.ErrProtocolViolation
	}
	value, err := m.route(input.WorkspaceID, input.TaskID)
	if err != nil {
		return result, err
	}
	value.lifecycleMu.Lock()
	defer value.lifecycleMu.Unlock()
	return result, m.persistApprovalGeneration(input, *result.Execution)
}

func completionApprovalCommand(input taskcontract.CompletionApprovalInput) (runnerport.ApplyCommandRequest, error) {
	if input.WorkspaceID == "" || input.TaskID == "" || input.ApprovalID == "" || input.RequestedByUserID == "" || input.IdempotencyKey == "" || input.ExpectedExecutionGeneration == 0 {
		return runnerport.ApplyCommandRequest{}, ErrStageNotResumable
	}
	var decision runnerport.ApprovalDecision
	switch input.Decision {
	case taskcontract.CompletionApprovalApprove:
		decision = runnerport.ApprovalApprove
	case taskcontract.CompletionApprovalRequestChanges:
		decision = runnerport.ApprovalRequestChanges
	case taskcontract.CompletionApprovalReject:
		decision = runnerport.ApprovalReject
	default:
		return runnerport.ApplyCommandRequest{}, ErrStageNotResumable
	}
	if decision != runnerport.ApprovalApprove && strings.TrimSpace(input.Reason) == "" {
		return runnerport.ApplyCommandRequest{}, ErrStageNotResumable
	}
	return runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: input.WorkspaceID, TaskID: input.TaskID}, RequestedByUserID: input.RequestedByUserID, IdempotencyKey: input.IdempotencyKey, Command: runnerport.ApprovalDecisionCommand{ExpectedArtifactDigest: input.ExpectedArtifactDigest, ExpectedRequestedAt: input.ExpectedRequestedAt, ExpectedWorkNodeID: input.ExpectedWorkNodeID, ApprovalID: input.ApprovalID, ExpectedExecutionGeneration: input.ExpectedExecutionGeneration, Decision: decision, Reason: strings.TrimSpace(input.Reason)}}, nil
}

func (m *Manager) persistApprovalGeneration(input taskcontract.CompletionApprovalInput, result runnerport.Execution) error {
	if result.WorkspaceID != input.WorkspaceID || result.TaskID != input.TaskID || result.ExecutionGeneration == 0 || result.ExecutionGeneration > uint64(^uint(0)>>1) {
		return runnerport.ErrProtocolViolation
	}
	// 不根据点击动作加一：request_changes 也可能因过期实际成为 timeout。
	if input.Decision != taskcontract.CompletionApprovalRequestChanges {
		return nil
	}
	m.mu.RLock()
	record, exists := m.records[input.TaskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != input.WorkspaceID {
		return ErrTaskNotFound
	}
	if record.ActiveExecutionGeneration >= int(result.ExecutionGeneration) {
		return nil
	}
	record.ActiveExecutionGeneration = int(result.ExecutionGeneration)
	return m.updateRecord(&record)
}
