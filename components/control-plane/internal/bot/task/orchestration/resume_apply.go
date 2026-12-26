package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"math"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func (m *Manager) applyResumeRecovery(ctx context.Context, command recovery.Command) (recovery.Outcome, error) {
	var payload resumePayload
	if json.Unmarshal(command.Payload, &payload) != nil {
		return recovery.Outcome{Failure: "invalid"}, nil
	}
	if !validStoredResumeScope(payload, command) {
		return recovery.Outcome{Failure: "resume_scope_missing_or_invalid"}, nil
	}
	payload.Input.CreatedByUserID = command.ActorID
	if _, known := m.resumeRecord(payload.Input); !known {
		return recovery.Outcome{Failure: "not_found"}, nil
	}
	value, err := m.route(payload.Input.WorkspaceID, payload.Input.TaskID)
	if err != nil {
		return recovery.Outcome{}, err
	}
	if value.runner == nil {
		return recovery.Outcome{}, taskpolicy.ErrUnavailable
	}
	value.lifecycleMu.Lock()
	defer value.lifecycleMu.Unlock()
	return m.applyLockedResumeRecovery(ctx, value.runner, payload, command)
}

func (m *Manager) applyLockedResumeRecovery(ctx context.Context, runner runnerport.Client, payload resumePayload, command recovery.Command) (recovery.Outcome, error) {
	record, exists := m.resumeRecord(payload.Input)
	if !exists || record.Request.CreatedByUserID == "" {
		return recovery.Outcome{Failure: "not_found"}, nil
	}
	if err := m.authorizeResume(ctx, record, command.ActorID); err != nil {
		return resumeAuthorizationOutcome(err)
	}
	outcome, handled, err := m.lookupResumeResult(ctx, runner, record, payload, command)
	if handled || err != nil {
		return outcome, err
	}
	if resumeGeneration(record.ActiveExecutionGeneration) > command.ExpectedGeneration {
		return recovery.Outcome{Failure: "generation_conflict"}, nil
	}
	return m.dispatchResumeRecovery(ctx, runner, record, payload, command)
}

func (m *Manager) dispatchResumeRecovery(ctx context.Context, runner runnerport.Client, record persistedRecord, payload resumePayload, command recovery.Command) (recovery.Outcome, error) {
	if err := m.authorizeResume(ctx, record, command.ActorID); err != nil {
		return resumeAuthorizationOutcome(err)
	}
	resolvedGit, err := m.resolveResumeGit(ctx, record, payload.Git)
	if err != nil {
		return resumeGitOutcome(err)
	}
	selection := GitSelection{ConnectorID: resolvedGit.ConnectorID, ConnectorRevision: resolvedGit.ConnectorRevision, CredentialRevision: resolvedGit.CredentialRevision, Provider: string(resolvedGit.Provider), RepositoryAuthority: resolvedGit.RepositoryAuthority, BaseRevision: payload.Git.BaseRevision}
	request := runnerport.ApplyCommandRequest{
		ExecutionScope:    runnerport.ExecutionScope{WorkspaceID: payload.Input.WorkspaceID, TaskID: payload.Input.TaskID},
		RequestedByUserID: command.ActorID, IdempotencyKey: command.CommandID,
		Command: runnerport.ResumeStageCommand{WorkNodeID: payload.Input.WorkNodeID, ExpectedExecutionGeneration: command.ExpectedGeneration, ExpectedAttempt: payload.Scope.Attempt, ExpectedSessionID: payload.Scope.SessionID, ExpectedRuntimeGeneration: payload.Scope.RuntimeGeneration, Directive: portDirective(payload.Directive), Git: portGit(selection), Publish: portPublish(m.publishConfig(resolvedGit)), ConfirmSideEffects: payload.Input.ConfirmSideEffects},
	}
	observed, err := m.applyResumeWithMaterial(ctx, runner, record, request)
	if err != nil {
		return resumeRunnerOutcome(err)
	}
	if observed.TaskID != payload.Input.TaskID || observed.WorkspaceID != payload.Input.WorkspaceID || observed.ExecutionGeneration != command.ExpectedGeneration+1 {
		return recovery.Outcome{Failure: "generation_conflict"}, nil
	}
	return m.recordResumeReceipt(record, observed, payload)
}

func (m *Manager) authorizeResume(ctx context.Context, record persistedRecord, actorID string) error {
	if record.Request.PersonalProviderModel {
		if actorID != record.Request.CreatedByUserID {
			return taskpolicy.ErrForbidden
		}
		authorized, err := m.authorizeCreationIntent(ctx, record.Request)
		if err != nil {
			return err
		}
		return m.checkFrozenPersonalProviderTask(authorized, record)
	}
	if m.authorizeCreation == nil {
		return taskpolicy.ErrUnavailable
	}
	// 操作者与凭据所有者分别实时授权，接受意图不授予永久权限。
	for _, actor := range []string{actorID, record.Request.CreatedByUserID} {
		request := record.Request
		request.CreatedByUserID = actor
		if _, err := m.authorizeCreation(ctx, request); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) resolveResumeGit(ctx context.Context, record persistedRecord, selection GitSelection) (gitconnector.ResolvedCredential, error) {
	repositoryURL, err := normalizeRepositoryURL(record.Request.Repository)
	if err != nil {
		return gitconnector.ResolvedCredential{}, err
	}
	return m.resolveGit(ctx, record.Request.CreatedByUserID, repositoryURL, &gitconnector.Selection{ConnectorID: selection.ConnectorID, ConnectorRevision: selection.ConnectorRevision, Provider: gitconnector.Provider(selection.Provider), RepositoryAuthority: selection.RepositoryAuthority})
}

func resumeAuthorizationOutcome(err error) (recovery.Outcome, error) {
	if errors.Is(err, llmgateway.ErrSecretUnavailable) {
		return recovery.Outcome{Failure: "personal_credential_required"}, nil
	}
	if errors.Is(err, taskpolicy.ErrForbidden) || errors.Is(err, taskpolicy.ErrOrganizationInactive) {
		return recovery.Outcome{Failure: "forbidden"}, nil
	}
	return recovery.Outcome{}, err
}

func resumeGitOutcome(err error) (recovery.Outcome, error) {
	if errors.Is(err, gitconnector.ErrRevisionConflict) || errors.Is(err, gitconnector.ErrNotFound) {
		return recovery.Outcome{Failure: "git_selection_changed"}, nil
	}
	return recovery.Outcome{}, err
}

func resumeRunnerOutcome(err error) (recovery.Outcome, error) {
	mapped := mapRunnerPortError(err)
	switch {
	case errors.Is(mapped, ErrSideEffectConfirmationRequired):
		return recovery.Outcome{Failure: "side_effect_confirmation_required"}, nil
	case errors.Is(mapped, ErrResumeBlocked):
		return recovery.Outcome{Failure: "resume_blocked"}, nil
	case errors.Is(mapped, ErrStageNotResumable), errors.Is(mapped, ErrStageNotRestartable):
		return recovery.Outcome{Failure: "recovery_rejected"}, nil
	}
	return recovery.Outcome{}, mapped
}

func (m *Manager) recordResumeReceipt(record persistedRecord, observed runnerport.Execution, payload resumePayload) (recovery.Outcome, error) {
	if observed.ExecutionGeneration > math.MaxInt {
		return recovery.Outcome{Failure: "generation_conflict"}, nil
	}
	receipt, err := resumeCheckpointReceipt(observed, *payload.Scope)
	if err != nil {
		return recovery.Outcome{}, err
	}
	current, exists := m.resumeRecord(payload.Input)
	if !exists {
		return recovery.Outcome{Failure: "not_found"}, nil
	}
	record = current
	if resumeGeneration(record.ActiveExecutionGeneration) >= observed.ExecutionGeneration {
		return recovery.Outcome{Receipt: receipt}, nil
	}
	if resumeGeneration(record.RetentionExecutionGeneration) < observed.ExecutionGeneration {
		clearResumeRetention(&record)
	}
	record.ActiveExecutionGeneration = int(observed.ExecutionGeneration)
	if err = m.updateRecord(&record); err != nil {
		return recovery.Outcome{}, err
	}
	return recovery.Outcome{Receipt: receipt}, nil
}

func (m *Manager) applyResumeWithMaterial(ctx context.Context, runner runnerport.Client, record persistedRecord, request runnerport.ApplyCommandRequest) (runnerport.Execution, error) {
	materialRunner, ok := runner.(interface {
		RequiresResumeMaterial(context.Context, string, string) (bool, error)
		ApplyResumeWithTaskMaterial(context.Context, runnerport.ApplyCommandRequest, runnerport.StartExecutionRequest, string) (runnerport.Execution, error)
	})
	if !ok {
		if record.Request.CreationSource != nil {
			return runnerport.Execution{}, errors.New("task runner cannot restore approved requirement")
		}
		return runner.ApplyCommand(ctx, request)
	}
	needed, err := materialRunner.RequiresResumeMaterial(ctx, record.WorkspaceID, record.TaskID)
	if err != nil {
		return runnerport.Execution{}, err
	}
	if !needed && record.Request.CreationSource == nil {
		return runner.ApplyCommand(ctx, request)
	}
	spec, err := frozenRunnerV1Spec(m.proxyRecordModelBaseURL(record), m.knowledgeBaseURL)
	if err != nil {
		return runnerport.Execution{}, err
	}
	key, err := m.managedTaskModelKey(ctx, record, "")
	if err != nil {
		return runnerport.Execution{}, err
	}
	input, err := taskProposalRequirement(record)
	if err != nil {
		return runnerport.Execution{}, err
	}
	start := runnerport.StartExecutionRequest{Spec: spec, IdempotencyKey: "start:" + record.TaskID, ModelAPIKey: key}
	return materialRunner.ApplyResumeWithTaskMaterial(ctx, request, start, input)
}
