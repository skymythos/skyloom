package remotetask

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const maxCreationAttempts = 8

func normalizeCreateKnowledgeBaseIDs(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

// RetryTaskCreation requeues the same durable creation run. The frozen input,
// SandboxID and Runner idempotency key are deliberately preserved so a lost
// Provider response is reconciled instead of provisioning a duplicate.
func (m *Manager) RetryCreation(ctx context.Context, workspaceID, taskID string) error {
	taskID, workspaceID = strings.TrimSpace(taskID), strings.TrimSpace(workspaceID)
	if m.repository != nil {
		record, err := m.repository.Get(ctx, taskID)
		if err != nil && !errors.Is(err, errRecordNotFound) {
			return err
		}
		if record.Request.PersonalProviderModel {
			if record.WorkspaceID != workspaceID || !personalProviderTaskOwner(ctx, record.Request.CreatedByUserID, workspaceID) {
				return ErrTaskNotFound
			}
			authorized, err := m.authorizeCreationIntent(ctx, record.Request)
			if err != nil {
				return err
			}
			if err := m.checkFrozenPersonalProviderTask(authorized, record); err != nil {
				return err
			}
		}
	}
	accepted, err := m.creationRepository.RetryCreation(ctx, creationRetryRequest{WorkspaceID: workspaceID, TaskID: taskID})
	if errors.Is(err, errRecordNotFound) {
		return ErrTaskNotFound
	}
	if errors.Is(err, errCreationNotRetryable) {
		return ErrTaskCreationNotRetryable
	}
	if err != nil {
		return fmt.Errorf("retry task creation: %w", err)
	}
	m.cacheCreationRecord(accepted.Record)
	select {
	case m.creationWake <- struct{}{}:
	default:
	}
	return nil
}

func (m *Manager) cacheCreationRecord(record persistedRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.records[record.TaskID]; !exists {
		m.taskOrder = append([]string{record.TaskID}, m.taskOrder...)
	}
	m.records[record.TaskID] = record
}

func (m *Manager) runCreationWorker() {
	defer m.wg.Done()
	backoff := pollbackoff.NewIdle(m.creationPollInterval)
	for {
		worked := false
		for {
			lease, err := m.creationRepository.ClaimCreation(m.ctx, creationClaimRequest{WorkerID: m.creationWorkerID, LeaseTTL: m.creationLeaseTTL})
			if errors.Is(err, errCreationJobUnavailable) {
				break
			}
			if err != nil {
				break
			}
			worked = true
			m.processCreation(lease)
		}
		if worked {
			backoff.Reset()
		}
		if _, stopped := backoff.Wait(m.ctx, m.creationWake); stopped {
			return
		}
	}
}

func (m *Manager) processCreation(lease creationLease) {
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	prepared, err := m.authorizeCreationIntent(ctx, lease.Record.Request)
	if err != nil {
		m.finishCreationFailure(ctx, lease, creationFailureCode(err), err)
		return
	}
	ctx = prepared
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		interval := m.creationLeaseTTL / 3
		if interval < time.Second {
			interval = time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := m.creationRepository.RenewCreation(ctx, lease, m.creationLeaseTTL); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	record := lease.Record
	var checkpointErr error
	if record.FrozenLifecycleSpec == nil && !record.LocalFrozen {
		checkpointErr = m.checkpointCreation(ctx, &lease, &record, CreationFreezing)
	}
	if checkpointErr == nil {
		_, err := m.createTaskPipeline(ctx, &lease, record)
		if err == nil {
			m.finishCreationSuccess(ctx, lease)
		} else if ctx.Err() == nil {
			m.finishCreationFailure(ctx, lease, creationFailureCode(err), err)
		}
	}
	cancel()
	<-heartbeatDone
}

func creationFailureCode(err error) string {
	switch {
	case errors.Is(err, toolchain.ErrNoMatch):
		return "toolchain_incompatible"
	case errors.Is(err, toolchain.ErrInvalid):
		return "toolchain_invalid"
	case errors.Is(err, toolchain.ErrForbidden):
		return "toolchain_forbidden"
	case errors.Is(err, taskpolicy.ErrForbidden):
		return "actor_not_authorized"
	case errors.Is(err, taskpolicy.ErrOrganizationInactive):
		return "organization_inactive"
	case errors.Is(err, taskpolicy.ErrDisabled):
		return "model_disabled"
	case errors.Is(err, taskpolicy.ErrTokenExhausted):
		return "model_token_quota_exhausted"
	case errors.Is(err, taskpolicy.ErrCostExhausted):
		return "model_cost_quota_exhausted"
	case errors.Is(err, taskpolicy.ErrUnavailable):
		return "model_policy_unavailable"
	case errors.Is(err, errCreationRecoveryIndeterminate):
		return "creation_recovery_indeterminate"
	case errors.Is(err, runnerport.ErrExecutionManifestInvalid):
		return "execution_manifest_invalid"
	case errors.Is(err, llmgateway.ErrSecretUnavailable):
		return "personal_credential_required"
	case errors.Is(err, flowplanner.ErrPlanningFailed):
		return "planning_failed"
	case errors.Is(err, capabilityprovisioner.ErrCapabilityGap), errors.Is(err, capabilityprovisioner.ErrCapabilityDigest):
		return "capability_gap"
	default:
		return "creation_step_failed"
	}
}

func (m *Manager) checkpointCreation(ctx context.Context, lease *creationLease, record *persistedRecord, step CreationStep) error {
	now := m.now().UTC()
	record.Creation.Status = CreationRunning
	record.Creation.Step = step
	record.Creation.Attempts = lease.Job.Attempts
	record.Creation.Failure = nil
	record.Creation.RetryAt = nil
	record.Creation.UpdatedAt = now
	result, err := m.creationRepository.ApplyCreation(ctx, *lease, creationUpdate{Disposition: creationCheckpoint, Step: string(step), Record: record, ExpectedRevision: record.Revision})
	if err != nil {
		return err
	}
	*record = result.Record
	lease.Record = result.Record
	lease.Job = result.Job
	m.cacheCreationRecord(result.Record)
	return nil
}

func (m *Manager) finishCreationSuccess(ctx context.Context, lease creationLease) {
	m.mu.RLock()
	record, exists := m.records[lease.Job.TaskID]
	m.mu.RUnlock()
	if !exists {
		return
	}
	now := m.now().UTC()
	record.Creation.Status = CreationSucceeded
	record.Creation.Step = CreationDone
	record.Creation.Failure = nil
	record.Creation.RetryAt = nil
	record.Creation.UpdatedAt = now
	record.Creation.CompletedAt = &now
	result, err := m.creationRepository.ApplyCreation(ctx, lease, creationUpdate{Disposition: creationComplete, Step: string(CreationDone), Record: &record, ExpectedRevision: record.Revision})
	if err == nil {
		m.cacheCreationRecord(result.Record)
	}
}

func (m *Manager) finishCreationFailure(ctx context.Context, lease creationLease, code string, cause error) {
	if errors.Is(cause, errCreationLeaseLost) || errors.Is(cause, context.Canceled) {
		return
	}
	record := lease.Record
	m.mu.RLock()
	if current, exists := m.records[record.TaskID]; exists {
		record = current
	}
	m.mu.RUnlock()
	now := m.now().UTC()
	retryable := lease.Job.Attempts < maxCreationAttempts && !creationPolicyRejected(cause) && !errors.Is(cause, gitconnector.ErrNotFound)
	record.Creation.Attempts = lease.Job.Attempts
	record.Creation.UpdatedAt = now
	record.Creation.Failure = &persistedCreationFailure{Code: code, Step: record.Creation.Step, Message: cause.Error(), Retryable: retryable}
	disposition := creationFail
	retryAt := time.Time{}
	if retryable {
		record.Creation.Status = CreationRetrying
		disposition = creationRetry
		retryAt = now.Add(creationRetryDelay(lease.Job.Attempts))
		record.Creation.RetryAt = &retryAt
	} else {
		record.Creation.Status = CreationFailed
		record.Creation.RetryAt = nil
		record.Creation.CompletedAt = &now
	}
	result, err := m.creationRepository.ApplyCreation(ctx, lease, creationUpdate{Disposition: disposition, Step: string(record.Creation.Step), Record: &record, ExpectedRevision: record.Revision, RetryAt: retryAt, FailureCode: code, FailureMessage: cause.Error()})
	if err == nil {
		m.cacheCreationRecord(result.Record)
		if result.Record.Creation.Status == CreationFailed {
			_ = m.markObservabilityRunTerminal(context.WithoutCancel(ctx), result.Record, TaskFailed, now)
		}
	}
}

func creationRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := time.Second << min(attempt-1, 6)
	if delay > time.Minute {
		return time.Minute
	}
	return delay
}

// resumeFrozenCreation is the crash-recovery path after the immutable
// SandboxSpec has been checkpointed. It deliberately reuses the exact lease
// references and spec digest; a lost Provider/Runner response is reconciled by
// their stable SandboxID and idempotency key contracts.
func (m *Manager) resumeFrozenCreation(ctx context.Context, lease *creationLease, record persistedRecord) (string, error) {
	if err := rejectRetiredLocalRecord(record); err != nil {
		return "", err
	}
	if record.Creation.Step == CreationStartingExecution {
		accepted, err := m.reconcileCreationExecution(ctx, record)
		if err != nil {
			return "", err
		}
		if accepted {
			return record.TaskID, nil
		}
	}
	if err := m.checkFrozenPersonalProviderTask(ctx, record); err != nil {
		return "", err
	}
	var recoveryErr error
	record, recoveryErr = m.recoverCreationRuntime(ctx, lease, record)
	if recoveryErr != nil {
		return "", recoveryErr
	}
	spec := *record.FrozenLifecycleSpec
	if err := spec.Validate(); err != nil {
		return "", fmt.Errorf("validate frozen task SandboxSpec: %w", err)
	}
	repositoryURL, err := normalizeRepositoryURL(record.Request.Repository)
	if err != nil {
		return "", err
	}
	selection := &gitconnector.Selection{
		ConnectorID: record.Request.Git.ConnectorID, ConnectorRevision: record.Request.Git.ConnectorRevision,
		CredentialRevision: record.Request.Git.CredentialRevision, Provider: gitconnector.Provider(record.Request.Git.Provider),
		RepositoryAuthority: record.Request.Git.RepositoryAuthority,
	}
	resolvedGit, err := m.resolveGit(ctx, record.Request.CreatedByUserID, repositoryURL, selection)
	if err != nil {
		return "", fmt.Errorf("resolve frozen task Git credential: %w", err)
	}
	provisioningRoute := &route{
		workspaceID: record.WorkspaceID, sandbox: sandbox.Handle{TaskID: record.SandboxID},
		repositoryHost: record.Request.Git.RepositoryAuthority, gatewayHost: record.GatewayAuthority,
		dependencyHosts: dependencyAuthorities(record.ToolchainLock), publicFallback: record.ToolchainLock.SourceProfile.PublicFallback,
	}
	m.mu.Lock()
	m.routes[record.TaskID] = provisioningRoute
	m.mu.Unlock()
	published := false
	defer func() {
		if !published {
			m.mu.Lock()
			delete(m.routes, record.TaskID)
			m.mu.Unlock()
		}
	}()
	record.FrozenLifecycleSpec = &spec
	var handle sandbox.Handle
	reused := false
	if record.Sandbox.ID != "" {
		_, observeErr := m.provider.Get(ctx, record.Sandbox)
		if observeErr == nil {
			handle = record.Sandbox
			reused = true
		} else if !errors.Is(observeErr, sandbox.ErrNotFound) {
			return "", fmt.Errorf("observe frozen creation sandbox: %w", observeErr)
		}
	}
	if !reused {
		if record.FrozenSandboxSpec != nil {
			portable := *record.FrozenSandboxSpec
			portable.Lifecycle = spec
			record.FrozenSandboxSpec = &portable
			handle, err = m.portableProvider.Create(ctx, portable)
		} else {
			handle, err = m.provider.Create(ctx, spec)
		}
		if err != nil {
			return "", fmt.Errorf("create task sandbox: %w", err)
		}
	}
	instanceID := ""
	if record.FrozenSandboxSpec != nil {
		instanceID = record.FrozenSandboxSpec.Selection.InstanceID
	}
	handle = assignFrozenHandle(handle, spec.SandboxID, instanceID)
	record.Sandbox = handle
	if err := m.checkpointCreation(ctx, lease, &record, CreationProvisioning); err != nil {
		return "", err
	}
	if err := m.reserveFrozenSandbox(ctx, handle, spec.SandboxID, spec.Resources); err != nil {
		return "", fmt.Errorf("record sandbox resource reservation: %w", err)
	}
	if err := m.checkpointCreation(ctx, lease, &record, CreationWaitingRunner); err != nil {
		return "", err
	}
	runnerToken := m.runnerToken(record.SandboxID)
	access, err := m.waitReady(ctx, handle, runnerToken)
	if err != nil {
		return "", err
	}
	handle.RunnerAccess = access
	record.Sandbox = handle
	record.CreationStartRejected = false
	if err := m.checkpointCreation(ctx, lease, &record, CreationStartingExecution); err != nil {
		return "", err
	}
	runner, err := m.dialRunnerAccess(access, runnerToken)
	if err != nil {
		return "", fmt.Errorf("connect sandbox runner: %w", err)
	}
	runnerPublished := false
	defer func() {
		if !runnerPublished {
			closeRunner(runner)
		}
	}()
	if sealer, ok := m.provider.(sandbox.SecretSealer); ok {
		if err := sealer.SealSecrets(ctx, handle); err != nil {
			return "", fmt.Errorf("seal task sandbox credentials: %w", err)
		}
	}
	if err := m.provider.Bind(ctx, handle, record.TaskID, record.WorkspaceID); err != nil {
		return "", fmt.Errorf("bind task sandbox route: %w", err)
	}
	createdTaskID, _, err := m.startRunner(ctx, runner, record, m.publishConfig(resolvedGit), "")
	if err != nil {
		if errors.Is(err, runnerport.ErrExecutionManifestInvalid) {
			record.CreationStartRejected = true
			if checkpointErr := m.checkpointCreation(ctx, lease, &record, CreationStartingExecution); checkpointErr != nil {
				return "", checkpointErr
			}
		}
		return "", fmt.Errorf("start task in sandbox: %w", err)
	}
	if createdTaskID != record.TaskID {
		return "", errors.New("sandbox runner returned a different assigned task ID")
	}
	execution, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID})
	if err != nil {
		return "", fmt.Errorf("read initial task snapshot: %w", err)
	}
	handle.PublicTaskID = record.TaskID
	handle.WorkspaceID = record.WorkspaceID
	snapshot := hydrateRunnerSnapshot(initialSnapshot(record), executionSnapshot(execution))
	provisioningRoute.mu.Lock()
	provisioningRoute.sandbox = handle
	provisioningRoute.runner = runner
	provisioningRoute.last = snapshot
	provisioningRoute.mu.Unlock()
	runnerPublished = true
	published = true
	for _, reference := range spec.Bootstrap.SecretLeases {
		_ = m.secretLeases.Revoke(context.WithoutCancel(ctx), reference.LeaseID)
	}
	return record.TaskID, nil
}

// authorizeCreationIntent 是普通创建、重建、工具调用和队列恢复共同的策略入口。
// 接受前拒绝不产生 Task；已接受后撤权会让持久作业失败，不再进入 Provider。
func (m *Manager) authorizeCreationIntent(ctx context.Context, request CreateRequest) (context.Context, error) {
	if m.authorizeCreation == nil || request.ModelSource != "local_cli" && m.modelPolicies == nil {
		return nil, taskpolicy.ErrUnavailable
	}
	prepared, err := m.authorizeCreation(ctx, request)
	if err != nil {
		return nil, err
	}
	if prepared == nil {
		return nil, taskpolicy.ErrUnavailable
	}
	principal, ok := iam.PrincipalFromContext(prepared)
	if !ok || principal.SubjectID != request.CreatedByUserID || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return nil, taskpolicy.ErrForbidden
	}
	if llmgateway.IsPersonalProviderGateway(request.ModelRef.GatewayID) &&
		(!request.PersonalProviderModel || !personalProviderTaskOwner(prepared, request.CreatedByUserID, request.WorkspaceID) || request.WorkloadID != "") {
		return nil, taskpolicy.ErrForbidden
	}
	if request.ModelSource != "local_cli" {
		authorizer := taskpolicy.ModelAuthorizer{Policies: m.modelPolicies, Runs: m, Now: m.now}
		if err := authorizer.AuthorizeTaskModel(prepared, principal, request.WorkspaceID, request.ModelRef.GatewayID, request.ModelRef.Model); err != nil {
			return nil, err
		}
	}
	if request.WorkspaceID != "" {
		prepared = llmgateway.WithWorkspaceModelScope(prepared, request.WorkspaceID)
	}
	return prepared, nil
}
