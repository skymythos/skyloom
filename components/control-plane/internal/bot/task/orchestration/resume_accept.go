package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

func (m *Manager) acceptResumeCommand(ctx context.Context, key recovery.Key, input ResumeStageInput) (recovery.Command, error) {
	command, err := m.recoveries.Get(ctx, key)
	if !errors.Is(err, recovery.ErrNotFound) {
		return command, err
	}
	record, ok := m.resumeRecord(input)
	if !ok {
		return recovery.Command{}, ErrTaskNotFound
	}
	if m.authorizeCreation == nil {
		return recovery.Command{}, ErrStageNotResumable
	}
	authRequest := record.Request
	authRequest.CreatedByUserID = input.CreatedByUserID
	if record.Request.PersonalProviderModel {
		if err := m.authorizeResume(ctx, record, input.CreatedByUserID); err != nil {
			return recovery.Command{}, err
		}
	} else if _, err := m.authorizeCreation(ctx, authRequest); err != nil {
		return recovery.Command{}, err
	}
	payload, err := m.prepareResumePayload(ctx, input, record)
	if err != nil {
		return recovery.Command{}, err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return recovery.Command{}, err
	}
	command, err = m.recoveries.Accept(ctx, recovery.Command{Key: key, ActorID: input.CreatedByUserID, ExpectedGeneration: resumeGeneration(payload.Scope.ExecutionGeneration), Payload: encoded})
	if errors.Is(err, recovery.ErrConflict) {
		// 并发请求只沿用相同 key 的获胜者，正文在外层重新比较。
		command, err = m.recoveries.Get(ctx, key)
		if errors.Is(err, recovery.ErrNotFound) {
			return recovery.Command{}, ErrStageNotResumable
		}
	}
	return command, err
}

func (m *Manager) prepareResumePayload(ctx context.Context, input ResumeStageInput, record persistedRecord) (resumePayload, error) {
	repositoryURL, err := normalizeRepositoryURL(record.Request.Repository)
	if err != nil {
		return resumePayload{}, err
	}
	resolved, err := m.resolveGit(ctx, record.Request.CreatedByUserID, repositoryURL, nil)
	if err != nil {
		return resumePayload{}, err
	}
	// 固定连接器身份，凭据只在发送时解析当前版本。
	selection := GitSelection{ConnectorID: resolved.ConnectorID, ConnectorRevision: resolved.ConnectorRevision, Provider: string(resolved.Provider), RepositoryAuthority: resolved.RepositoryAuthority, BaseRevision: record.Request.Git.BaseRevision}
	directive, err := newResumeDirective(input)
	if err != nil {
		return resumePayload{}, err
	}
	scope, err := m.freezeResumeScope(ctx, input, record.RuntimeGeneration)
	if err != nil {
		return resumePayload{}, err
	}
	return resumePayload{Scope: &scope, Input: input, Directive: directive, Git: selection}, nil
}

func (m *Manager) resumeRecord(input ResumeStageInput) (persistedRecord, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	record, ok := m.records[input.TaskID]
	return record, ok && record.WorkspaceID == input.WorkspaceID && !record.SandboxDeleted && !record.Lost
}

// lookupResumeResult 在解析当前Git凭据前只读核对原命令；已提交结果不会被较新的Task代次遮挡。
// 返回handled=false仅表示源端明确not_found，可继续核对现场后派发；unknown/查询故障保持pending。
func (m *Manager) lookupResumeResult(ctx context.Context, runner runnerport.Client, record persistedRecord, payload resumePayload, command recovery.Command) (recovery.Outcome, bool, error) {
	reader, ok := runner.(runnerport.CommandResultReader)
	if !ok {
		if resumeGeneration(record.ActiveExecutionGeneration) > command.ExpectedGeneration {
			return recovery.Outcome{}, true, taskpolicy.ErrUnavailable
		}
		return recovery.Outcome{}, false, nil
	}
	result, err := reader.GetCommandResult(ctx, frozenResumeResultRequest(payload, command))
	if err != nil {
		return recovery.Outcome{}, true, mapRunnerPortError(err)
	}
	switch result.Status {
	case runnerport.CommandResultNotFound:
		return recovery.Outcome{}, false, nil
	case runnerport.CommandResultCompleted:
		outcome, err := m.completedResumeResult(record, payload, command, result.Execution)
		return outcome, true, err
	case runnerport.CommandResultConflict:
		return recovery.Outcome{Failure: "recovery_rejected"}, true, nil
	default:
		return recovery.Outcome{}, true, taskpolicy.ErrUnavailable
	}
}

func frozenResumeResultRequest(payload resumePayload, command recovery.Command) runnerport.ApplyCommandRequest {
	git := portGit(payload.Git)
	git.CredentialRevision = 0
	return runnerport.ApplyCommandRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: payload.Input.WorkspaceID, TaskID: payload.Input.TaskID}, RequestedByUserID: command.ActorID, IdempotencyKey: command.CommandID,
		Command: runnerport.ResumeStageCommand{WorkNodeID: payload.Input.WorkNodeID, ExpectedExecutionGeneration: command.ExpectedGeneration, ExpectedAttempt: payload.Scope.Attempt, ExpectedSessionID: payload.Scope.SessionID, ExpectedRuntimeGeneration: payload.Scope.RuntimeGeneration, Directive: portDirective(payload.Directive), Git: git, ConfirmSideEffects: payload.Input.ConfirmSideEffects},
	}
}

func (m *Manager) completedResumeResult(record persistedRecord, payload resumePayload, command recovery.Command, observed *runnerport.Execution) (recovery.Outcome, error) {
	if observed == nil || observed.WorkspaceID != payload.Input.WorkspaceID || observed.TaskID != payload.Input.TaskID || observed.ExecutionGeneration != command.ExpectedGeneration+1 {
		return recovery.Outcome{}, runnerport.ErrProtocolViolation
	}
	return m.recordResumeReceipt(record, *observed, payload)
}
