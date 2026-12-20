package remotetask

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	sandboxmodel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/model"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (m *Manager) ListRuntimeSnapshots(ctx context.Context, workspaceID, taskID string) ([]runtimesnapshot.SnapshotRecord, error) {
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || workspaceID == "" || record.WorkspaceID != workspaceID {
		return nil, ErrTaskNotFound
	}
	if retiredLocalRecord(record) || m.runtimeSnapshots == nil {
		return nil, ErrRestoreUnavailable
	}
	values, err := m.runtimeSnapshots.ListReady(ctx, workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	ready := make([]runtimesnapshot.SnapshotRecord, 0, len(values))
	for _, value := range values {
		if value.Status == runtimesnapshot.SnapshotReady && value.Manifest.TaskID == taskID && value.Manifest.RuntimeGeneration > 0 && value.Manifest.ExecutionGeneration > 0 {
			ready = append(ready, value.Clone())
		}
	}
	return ready, nil
}

func (m *Manager) RestoreRuntime(ctx context.Context, request RestoreTaskRequest) (TaskSnapshot, error) {
	if request.WorkspaceID == "" || request.TaskID == "" || request.SnapshotID == "" || request.RequestedByUserID == "" || request.IdempotencyKey == "" || m.runtimeSnapshots == nil {
		return TaskSnapshot{}, ErrRestoreUnavailable
	}
	value, err := m.route(request.WorkspaceID, request.TaskID)
	if err != nil {
		return TaskSnapshot{}, err
	}
	value.lifecycleMu.Lock()
	defer value.lifecycleMu.Unlock()

	m.mu.RLock()
	record, exists := m.records[request.TaskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != request.WorkspaceID {
		return TaskSnapshot{}, ErrTaskNotFound
	}
	if retiredLocalRecord(record) {
		return TaskSnapshot{}, ErrRestoreUnavailable
	}
	if record.Request.PersonalProviderModel {
		if request.RequestedByUserID != record.Request.CreatedByUserID || !personalProviderTaskOwner(ctx, record.Request.CreatedByUserID, record.WorkspaceID) {
			return TaskSnapshot{}, ErrTaskNotFound
		}
		ctx, err = m.authorizeCreationIntent(ctx, record.Request)
		if err != nil {
			return TaskSnapshot{}, err
		}
	}
	if record.Restore != nil && record.Restore.IdempotencyKey == request.IdempotencyKey {
		if record.Restore.SnapshotID != request.SnapshotID {
			return TaskSnapshot{}, ErrRestoreConflict
		}
		if record.Restore.State == RestoreReady {
			value.mu.RLock()
			defer value.mu.RUnlock()
			return value.last.Clone(), nil
		}
		return TaskSnapshot{}, ErrRestoreConflict
	}
	if record.Restore != nil && record.Restore.State == RestorePreparing {
		return TaskSnapshot{}, ErrRestoreConflict
	}
	reconcileGone, err := m.canRestoreCurrentSandbox(ctx, record)
	if err != nil {
		return TaskSnapshot{}, err
	}

	verified, err := m.runtimeSnapshots.VerifyReady(ctx, request.SnapshotID)
	if err != nil || verified.Status != runtimesnapshot.SnapshotReady || verified.Manifest.TaskID != request.TaskID || verified.Manifest.ExecutionGeneration < 1 {
		if err == nil {
			err = errors.New("selected runtime snapshot is not a compatible Ready snapshot")
		}
		return TaskSnapshot{}, err
	}
	if reconcileGone {
		m.reconcileExpiredSandboxForRestore(ctx, &record, value)
	}
	targetGeneration := record.RuntimeGeneration + 1
	if targetGeneration < 2 {
		targetGeneration = 2
	}
	record.Restore = &persistedRestore{IdempotencyKey: request.IdempotencyKey, SnapshotID: request.SnapshotID, TargetRuntimeGeneration: targetGeneration, State: RestorePreparing}
	if err := m.updateRecord(&record); err != nil {
		return TaskSnapshot{}, err
	}

	newHandle, runner, refreshed, restoreErr := m.prepareRestoredRuntime(ctx, record, verified, targetGeneration)
	if restoreErr != nil {
		closeRunner(runner)
		m.recordRestoreFailure(ctx, record.TaskID, newHandle, restoreErr)
		return TaskSnapshot{}, restoreErr
	}

	var restored TaskSnapshot
	execution, verifyErr := runner.VerifyRuntimeRestore(ctx, runnerport.VerifyRuntimeRestoreRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: request.WorkspaceID, TaskID: request.TaskID}, SnapshotID: request.SnapshotID, RuntimeGeneration: uint64(targetGeneration), ExecutionGeneration: uint64(verified.Manifest.ExecutionGeneration)})
	restoreErr = mapRunnerPortError(verifyErr)
	if restoreErr == nil {
		restored = hydrateRunnerSnapshot(initialSnapshot(refreshed), executionSnapshot(execution))
		if restoreErr == nil && (restored.TaskID != request.TaskID || restored.WorkspaceID != request.WorkspaceID || restored.ExecutionGeneration != verified.Manifest.ExecutionGeneration) {
			restoreErr = errors.New("restored Runner preflight identity or generation mismatch")
		}
		if restoreErr == nil {
			restored.RuntimeAvailable = true
			restored.RuntimeGeneration = targetGeneration
			if err := m.provider.Bind(ctx, newHandle, request.TaskID, request.WorkspaceID); err != nil {
				restoreErr = fmt.Errorf("bind restored task sandbox route: %w", err)
			}
		}
		if restoreErr == nil {
			if sealer, sealable := m.provider.(sandbox.SecretSealer); sealable {
				restoreErr = sealer.SealSecrets(ctx, newHandle)
			}
		}
		if restoreErr == nil {
			newHandle.PublicTaskID = request.TaskID
			newHandle.WorkspaceID = request.WorkspaceID
			refreshed.Sandbox = newHandle
			refreshed.SandboxID = newHandle.TaskID
			refreshed.RuntimeGeneration = targetGeneration
			refreshed.ActiveExecutionGeneration = restored.ExecutionGeneration
			refreshed.FinalSnapshot = nil
			refreshed.ListSnapshot = &restored
			refreshed.SandboxDeleted = false
			refreshed.Lost = false
			refreshed.DeletionPending = false
			refreshed.TerminalAt = nil
			refreshed.RetainUntil = nil
			refreshed.RetentionExecutionGeneration = 0
			refreshed.Restore = &persistedRestore{IdempotencyKey: request.IdempotencyKey, SnapshotID: request.SnapshotID, TargetRuntimeGeneration: targetGeneration, State: RestoreReady, NewSandbox: newHandle}
			if err := m.updateRecord(&refreshed); err != nil {
				restoreErr = err
			} else {
				value.mu.Lock()
				value.sandbox = newHandle
				value.runner = runner
				value.last = restored
				value.archived = false
				value.lost = false
				value.mu.Unlock()
				return restored.Clone(), nil
			}
		}
	}

	closeRunner(runner)
	m.recordRestoreFailure(ctx, record.TaskID, newHandle, restoreErr)
	return TaskSnapshot{}, restoreErr
}

func (m *Manager) canRestoreCurrentSandbox(ctx context.Context, record persistedRecord) (bool, error) {
	if record.SandboxDeleted {
		return false, nil
	}
	if m.provider == nil {
		return false, ErrRestoreConflict
	}
	status, err := m.provider.Get(ctx, record.Sandbox)
	if errors.Is(err, sandbox.ErrNotFound) || (err == nil && status.Phase.Terminal()) {
		return true, nil
	}
	return false, ErrRestoreConflict
}

func (m *Manager) reconcileExpiredSandboxForRestore(ctx context.Context, record *persistedRecord, value *route) {
	_ = m.releaseFrozenSandbox(ctx, record.Sandbox)
	record.SandboxDeleted = true
	record.DeletionPending = false
	record.Lost = false
	value.mu.Lock()
	staleRunner := value.runner
	value.runner = nil
	value.archived = true
	value.lost = false
	value.mu.Unlock()
	closeRunner(staleRunner)
}

func (m *Manager) recordRestoreFailure(ctx context.Context, taskID string, handle sandbox.Handle, cause error) {
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || record.Restore == nil {
		return
	}
	restore := *record.Restore
	restore.State = RestoreFailed
	restore.NewSandbox = handle
	restore.Failure = cause.Error()
	if handle.TaskID != "" && record.Request.Runtime.MaxRetentionSeconds > 0 {
		terminalAt := m.now().UTC()
		retainUntil := terminalAt.Add(time.Duration(record.Request.Runtime.MaxRetentionSeconds) * time.Second)
		restore.TerminalAt = &terminalAt
		restore.RetainUntil = &retainUntil
	}
	record.Restore = &restore
	if err := m.updateRecord(&record); err != nil || restore.RetainUntil == nil {
		return
	}
	if marker, ok := m.provider.(sandbox.RetentionMarker); ok {
		_ = marker.MarkRetention(ctx, handle, *restore.TerminalAt, *restore.RetainUntil)
	}
}

func (m *Manager) expireFailedRestore(record persistedRecord) {
	if retiredLocalRecord(record) {
		return
	}
	if record.Restore == nil || record.Restore.State != RestoreFailed || record.Restore.SandboxDeleted || record.Restore.RetainUntil == nil || m.now().UTC().Before(*record.Restore.RetainUntil) {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	err := m.deleteSandbox(cleanupCtx, record.Restore.NewSandbox, sandboxDeletionLifecycleExpired)
	cancel()
	if err != nil {
		return
	}
	restore := *record.Restore
	restore.SandboxDeleted = true
	record.Restore = &restore
	_ = m.updateRecord(&record)
}

func (m *Manager) prepareRestoredRuntime(ctx context.Context, record persistedRecord, snapshot runtimesnapshot.SnapshotRecord, runtimeGeneration int) (sandbox.Handle, runnerport.Client, persistedRecord, error) {
	if err := rejectRetiredLocalRecord(record); err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	request := record.Request
	resolvedModel, err := m.resolveRecordModel(ctx, record)
	if err != nil {
		return sandbox.Handle{}, nil, record, fmt.Errorf("resolve restored task model: %w", err)
	}
	resolvedModel = refreshedFrozenModel(record.Model, resolvedModel)
	if err := validateReplacementModel(record, resolvedModel); err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	gatewayURL, err := url.Parse(resolvedModel.BaseURL)
	if err != nil {
		return sandbox.Handle{}, nil, record, fmt.Errorf("parse restored task LLM gateway URL: %w", err)
	}
	repositoryURL, err := normalizeRepositoryURL(request.Repository)
	if err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	resolvedGit, err := m.resolveGit(ctx, request.CreatedByUserID, repositoryURL, nil)
	if err != nil {
		return sandbox.Handle{}, nil, record, fmt.Errorf("resolve restored task Git credential: %w", err)
	}
	request.Git = GitSelection{ConnectorID: resolvedGit.ConnectorID, ConnectorRevision: resolvedGit.ConnectorRevision, CredentialRevision: resolvedGit.CredentialRevision, Provider: string(resolvedGit.Provider), RepositoryAuthority: resolvedGit.RepositoryAuthority, BaseRevision: record.Request.Git.BaseRevision}
	if m.resolveRuntime == nil && m.resolveRuntimeForRequest == nil {
		return sandbox.Handle{}, nil, record, errors.New("restored task Runtime Profile resolution is unavailable")
	}
	var runtime RuntimeSelection
	if m.resolveRuntimeForRequest != nil {
		runtime, err = m.resolveRuntimeForRequest(ctx, request)
	} else {
		runtime, err = m.resolveRuntime(ctx)
	}
	if err != nil {
		return sandbox.Handle{}, nil, record, fmt.Errorf("resolve restored Sandbox Runtime Profile: %w", err)
	}
	if strings.TrimSpace(runtime.RunnerImage) == "" || runtime.CPURequestMillis <= 0 || runtime.MemoryRequestMiB <= 0 || runtime.CPULimitMillis < runtime.CPURequestMillis || runtime.MemoryLimitMiB < runtime.MemoryRequestMiB {
		return sandbox.Handle{}, nil, record, errors.New("resolved restored Sandbox Runtime Profile is invalid")
	}
	request.Runtime = runtime
	capabilities, artifactConfigurationPayload, err := m.prepareFrozenCapabilities(ctx, request, record)
	if err != nil {
		return sandbox.Handle{}, nil, record, fmt.Errorf("renew restored task capabilities: %w", err)
	}
	knowledge := KnowledgeResolution{}
	if request.KnowledgeSnapshotID != "" {
		if m.resolveKnowledge == nil {
			return sandbox.Handle{}, nil, record, errors.New("restored project knowledge resolution is unavailable")
		}
		knowledge, err = m.resolveKnowledge(ctx, request, record.TaskID)
		expectedScopeID := request.ProjectID
		if expectedScopeID == "" {
			expectedScopeID = request.WorkspaceID
		}
		if err != nil || knowledge.ProjectID != expectedScopeID || knowledge.SnapshotID == "" || knowledge.SnapshotSHA256 == "" || knowledge.AccessToken == "" {
			return sandbox.Handle{}, nil, record, errors.New("restored project knowledge resolution is incomplete")
		}
		request.KnowledgeSnapshotID = knowledge.SnapshotID
		request.KnowledgeSnapshotSHA256 = knowledge.SnapshotSHA256
	}

	sandboxID, err := randomID("sandbox-")
	if err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	runnerToken := m.runnerToken(sandboxID)
	toolchainLock := record.ToolchainLock
	if toolchainLock.SchemaVersion != "" {
		if err := toolchainLock.Validate(); err != nil {
			return sandbox.Handle{}, nil, record, fmt.Errorf("validate restored toolchain lock: %w", err)
		}
		if digest := runtimeImageDigest(runtime.RunnerImage); digest == "" || !toolchainRuntimeMatches(toolchainLock, digest) {
			return sandbox.Handle{}, nil, record, errors.New("restored Runtime Profile does not contain the frozen toolchain")
		}
	}

	workloadKind, workloadID := observabilityWorkload(record.Request)
	observabilityRunID := ""
	if m.observabilityRuns != nil {
		run, runErr := m.ensureObservabilityRun(ctx, record)
		if runErr != nil {
			return sandbox.Handle{}, nil, record, fmt.Errorf("resolve restored observability run: %w", runErr)
		}
		observabilityRunID = run.RunID
	}
	bootstrap, err := m.runtimeBootstrap(record.WorkspaceID, record.TaskID, sandboxID, runtimeGeneration, runnerToken, resolvedModel, resolvedGit, knowledge, capabilities, toolchainLock, workloadKind, workloadID, observabilityRunID)
	if err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	if err := m.attachPlatformCLIBootstrap(ctx, request, record.TaskID, runtimeGeneration, knowledge, &bootstrap); err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	bootstrap.environment = append(bootstrap.environment, m.taskCLIEnvironment(record.Request)...)
	leasing := func(audience string, material sandbox.SecretMaterial) (sandbox.SecretLeaseRef, error) {
		return m.secretLeases.Issue(ctx, audience, m.secretLeaseTTL, true, material)
	}
	runnerLease, err := leasing("runner:"+sandboxID+":control", bootstrap.runner)
	if err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	modelLease, err := leasing("runner:"+sandboxID+":model", bootstrap.model)
	if err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	leases := []sandbox.SecretLeaseRef{runnerLease, modelLease}
	var gitLease *sandbox.SecretLeaseRef
	if len(bootstrap.git) > 0 {
		lease, issueErr := leasing("git:"+sandboxID, bootstrap.git)
		if issueErr != nil {
			return sandbox.Handle{}, nil, record, issueErr
		}
		gitLease = &lease
		leases = append(leases, lease)
	}
	if len(artifactConfigurationPayload) > 0 {
		lease, issueErr := leasing("runner:"+sandboxID+":artifact-config", sandbox.SecretMaterial{artifactruntime.SecretEnvironment: artifactConfigurationPayload})
		if issueErr != nil {
			return sandbox.Handle{}, nil, record, issueErr
		}
		leases = append(leases, lease)
	}
	if knowledge.SnapshotID != "" {
		lease, issueErr := leasing("runner:"+sandboxID+":knowledge", bootstrap.knowledge)
		if issueErr != nil {
			return sandbox.Handle{}, nil, record, issueErr
		}
		leases = append(leases, lease)
	}
	if len(capabilities.Lock.Skills) > 0 {
		if capabilities.DownloadToken == "" || !sandbox.DigestPinnedImage(m.capabilityMaterializerImage) {
			return sandbox.Handle{}, nil, record, errors.New("restored Skill capabilities require a task-scoped download token and digest-pinned materializer image")
		}
		lease, issueErr := leasing("materializer:"+sandboxID, bootstrap.capabilities)
		if issueErr != nil {
			return sandbox.Handle{}, nil, record, issueErr
		}
		leases = append(leases, lease)
	}
	for _, capabilityID := range sortedMCPSecretIDs(capabilities.MCPSecrets) {
		if !capabilityLocked(capabilities.Lock, capabilityID) {
			return sandbox.Handle{}, nil, record, fmt.Errorf("restored MCP capability %q is not locked", capabilityID)
		}
		material := make(sandbox.SecretMaterial, len(capabilities.MCPSecrets[capabilityID])+1)
		for name, value := range capabilities.MCPSecrets[capabilityID] {
			material[name] = append([]byte(nil), value...)
		}
		material["FUSION_MCP_EGRESS_TOKEN"] = []byte(m.mcpEgressToken(sandboxID, capabilityID))
		lease, issueErr := leasing("mcp:"+capabilityID, material)
		if issueErr != nil {
			return sandbox.Handle{}, nil, record, issueErr
		}
		leases = append(leases, lease)
	}
	materializerImage := ""
	if len(capabilities.Lock.Skills) > 0 {
		materializerImage = m.capabilityMaterializerImage
	}
	templateRef := m.templateRef
	if record.SandboxSelection != nil {
		templateRef = record.SandboxSelection.Template.ID + "@" + record.SandboxSelection.Template.Version
	}
	spec := sandbox.SandboxSpec{
		InstallationID: m.installationID, SandboxID: sandboxID, TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, RuntimeRevision: runtime.Revision, TemplateRef: templateRef,
		Resources:        sandbox.ResourceRequirements{Requests: map[string]string{"cpu": strconv.Itoa(runtime.CPURequestMillis) + "m", "memory": strconv.Itoa(runtime.MemoryRequestMiB) + "Mi"}, Limits: map[string]string{"cpu": strconv.Itoa(runtime.CPULimitMillis) + "m", "memory": strconv.Itoa(runtime.MemoryLimitMiB) + "Mi"}},
		Bootstrap:        sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: runtime.RunnerImage, Env: bootstrap.environment}, Repository: sandbox.RepositoryPlan{URL: repositoryURL, BaseBranch: request.BaseBranch, BaseRevision: request.Git.BaseRevision, GitLease: gitLease}, Capabilities: capabilities.Lock, CapabilityMaterializerImage: materializerImage, Toolchain: toolchainLock.ToRunnerLock(), SecretLeases: leases, AccessPorts: diagnosticAccessPorts(m.diagnostics != nil), Network: taskNetworkIntent(), Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: m.readyTimeout}},
		RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap, sandbox.FeatureRunnerAccess, sandbox.FeatureSecretLease},
	}
	if err := spec.Validate(); err != nil {
		return sandbox.Handle{}, nil, record, err
	}
	var handle sandbox.Handle
	if record.SandboxSelection != nil {
		if m.portableProvider == nil {
			return sandbox.Handle{}, nil, record, errors.New("restored task requires its frozen portable Sandbox provider")
		}
		frozen := sandboxmodel.Spec{Selection: *record.SandboxSelection, PolicyRevision: record.SandboxSelection.PolicyRevision, Lifecycle: spec}
		if _, digestErr := frozen.Digest(); digestErr != nil {
			return sandbox.Handle{}, nil, record, fmt.Errorf("freeze restored SandboxSpec: %w", digestErr)
		}
		handle, err = m.portableProvider.Create(ctx, frozen)
	} else {
		handle, err = m.provider.Create(ctx, spec)
	}
	if err != nil {
		return handle, nil, record, fmt.Errorf("create restored task sandbox: %w", err)
	}
	instanceID := ""
	if record.SandboxSelection != nil {
		instanceID = record.SandboxSelection.InstanceID
	}
	handle = assignFrozenHandle(handle, sandboxID, instanceID)
	// Persist the newly allocated Runtime before materialization. A control-plane
	// crash can then deterministically find and clean the preparing Sandbox
	// instead of leaking an untracked provider resource.
	if record.Restore == nil || record.Restore.State != RestorePreparing {
		return handle, nil, record, ErrRestoreConflict
	}
	record.Restore.NewSandbox = handle
	if err := m.updateRecord(&record); err != nil {
		return handle, nil, record, fmt.Errorf("persist restored Sandbox allocation: %w", err)
	}
	if err := m.reserveFrozenSandbox(ctx, handle, sandboxID, spec.Resources); err != nil {
		return handle, nil, record, fmt.Errorf("record restored sandbox resource reservation: %w", err)
	}
	access, err := m.waitReady(ctx, handle, runnerToken)
	if err != nil {
		return handle, nil, record, err
	}
	handle.RunnerAccess = access
	runner, err := m.dialRunnerAccess(access, runnerToken)
	if err != nil {
		return handle, nil, record, err
	}
	if err := m.runtimeSnapshots.Restore(ctx, RestoreRuntimeMaterialRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, SnapshotID: snapshot.ID, RuntimeGeneration: runtimeGeneration, Sandbox: handle, Runner: runner, Snapshot: snapshot}); err != nil {
		return handle, nil, record, fmt.Errorf("materialize restored runtime: %w", err)
	}
	request.Runtime = runtime
	record.Request = request
	record.Model = modelSelection(resolvedModel)
	record.ModelBaseURL = resolvedModel.BaseURL
	record.CapabilityLock = capabilities.Lock
	record.GatewayAuthority = canonicalAuthority(gatewayURL)
	return handle, runner, record, nil
}
