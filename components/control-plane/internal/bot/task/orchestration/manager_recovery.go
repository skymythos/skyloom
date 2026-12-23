package remotetask

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (m *Manager) cacheRecoveredRoute(taskID string, recovered *route) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.routes[taskID] != nil {
		closeRunner(recovered.runner)
		return
	}
	m.routes[taskID] = recovered
}

func (m *Manager) runRecovery() {
	defer m.wg.Done()
	for {
		requestCtx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
		err := m.recover(requestCtx)
		cancel()
		if err == nil {
			return
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-m.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

var repositorySlug = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func (m *Manager) runRetentionSweep() {
	defer m.wg.Done()
	ticker := time.NewTicker(m.retentionSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.sweepRetention()
		}
	}
}

func (m *Manager) recordSnapshotFailure(taskID string, generation int, snapshotID string, cause error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, exists := m.records[taskID]
	if !exists || record.ActiveExecutionGeneration != generation || snapshotID != "" && record.SnapshotID != snapshotID {
		return
	}
	record.SnapshotStatus = string(runtimesnapshot.SnapshotFailed)
	record.SnapshotFailure = cause.Error()
	record.SnapshotRetryCount++
	retryAt := m.now().UTC().Add(time.Minute)
	record.SnapshotRetryAt = &retryAt
	if saved, err := m.repository.Save(m.ctx, record, record.Revision); err == nil {
		m.records[taskID] = saved
	}
}

func (m *Manager) recover(ctx context.Context) error {
	sandboxes, err := m.provider.List(ctx)
	if err != nil {
		return fmt.Errorf("discover task sandboxes: %w", err)
	}
	bySandboxID := make(map[string]sandbox.Handle, len(sandboxes))
	for _, handle := range sandboxes {
		bySandboxID[handle.TaskID] = handle
	}
	var deferred error
	for _, record := range m.recordsInOrder() {
		if !m.requiresRouteRecovery(record) {
			continue
		}
		handle, exists := bySandboxID[record.SandboxID]
		recovered, err := m.recoverTaskRoute(ctx, record, handle, exists)
		if err != nil {
			deferred = fmt.Errorf("recover Task %s route: %w", record.TaskID, err)
			continue
		}
		m.cacheRecoveredRoute(record.TaskID, recovered)
	}
	return deferred
}

func (m *Manager) requiresRouteRecovery(record persistedRecord) bool {
	if isPersonalTask(record) || retiredLocalRecord(record) || record.Creation.Status != CreationSucceeded {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.routes[record.TaskID] == nil
}

func (m *Manager) recoverTaskRoute(ctx context.Context, record persistedRecord, handle sandbox.Handle, exists bool) (*route, error) {
	if record.Restore != nil && record.Restore.State == RestorePreparing {
		restore := *record.Restore
		restore.State = RestoreFailed
		restore.Failure = "restore was interrupted before route publication"
		record.Restore = &restore
		if err := m.updateRecord(&record); err != nil {
			return nil, fmt.Errorf("persist interrupted restore recovery: %w", err)
		}
	}
	repositoryURL, _ := normalizeRepositoryURL(record.Request.Repository)
	repositoryParsed, _ := url.Parse(repositoryURL)
	recovered := &route{
		workspaceID: record.WorkspaceID, sandbox: record.Sandbox, last: cachedTaskSnapshot(record),
		repositoryHost: canonicalAuthority(repositoryParsed), gatewayHost: record.GatewayAuthority,
	}
	if record.SandboxDeleted && record.FinalSnapshot != nil {
		recovered.archived = true
		return recovered, nil
	}
	if !exists || record.Lost || !compatibleHandleFence(record.Sandbox, handle) {
		m.recoverMissingRunnerSnapshot(ctx, record, recovered)
		return recovered, nil
	}
	return m.reconnectTaskRunner(ctx, record, recovered, handle, repositoryURL)
}

func (m *Manager) recoverMissingRunnerSnapshot(ctx context.Context, record persistedRecord, recovered *route) {
	if durableTaskTerminal(record, recovered.last) {
		recovered.last.RuntimeAvailable = false
		recovered.archived = true
		return
	}
	if m.isInProcessRunnerRecord(record) {
		recovered.last.RuntimeAvailable = false
		if snapshot, ok := m.recoverInProcessSnapshot(ctx, record); ok {
			recovered.last = snapshot
			recovered.archived = snapshot.Status == TaskCompleted || snapshot.Status == TaskCanceled
			recovered.lost = snapshot.Status == TaskFailed
		}
		return
	}
	recovered.lost = true
	recovered.last = failedSandboxSnapshot(recovered.last, record.WorkspaceID, record.TaskID)
}

func (m *Manager) reconnectTaskRunner(ctx context.Context, record persistedRecord, recovered *route, handle sandbox.Handle, repositoryURL string) (*route, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	access, err := m.resolveRunnerAccess(requestCtx, handle, handle.RunnerAccess, handle.Endpoint)
	if err != nil {
		return nil, err
	}
	runner, err := m.dialRunnerAccess(access, m.runnerToken(record.SandboxID))
	if err != nil {
		return nil, err
	}
	execution, err := m.recoverRunnerExecution(requestCtx, runner, record, repositoryURL)
	if err != nil {
		closeRunner(runner)
		return nil, err
	}
	snapshot := executionSnapshot(execution)
	if !matchesTaskObservation(record, snapshot) {
		closeRunner(runner)
		return nil, errTaskObservationMismatch
	}
	recovered.last = hydrateRunnerSnapshot(initialSnapshot(record), snapshot)
	recovered.runner = runner
	recovered.sandbox = handle
	return recovered, nil
}

func (m *Manager) recoverRunnerExecution(ctx context.Context, runner runnerport.Client, record persistedRecord, repositoryURL string) (runnerport.Execution, error) {
	scope := runnerport.ExecutionScope{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID}
	if record.Restore != nil && record.Restore.State == RestoreReady {
		return verifyRecoveredRunner(ctx, runner, scope, record)
	}
	execution, err := runner.GetExecution(ctx, scope)
	if err == nil || !errors.Is(err, runnerport.ErrTaskNotFound) || record.Request.PersonalProviderModel {
		return execution, err
	}
	if err := m.recoverMissingRunnerExecution(ctx, runner, record, repositoryURL); err != nil {
		return runnerport.Execution{}, err
	}
	return runner.GetExecution(ctx, scope)
}

func (m *Manager) recoverMissingRunnerExecution(ctx context.Context, runner runnerport.Client, record persistedRecord, repositoryURL string) error {
	var selection *gitconnector.Selection
	if record.Request.Git.ConnectorID != "" {
		selection = &gitconnector.Selection{
			ConnectorID: record.Request.Git.ConnectorID, ConnectorRevision: record.Request.Git.ConnectorRevision,
			CredentialRevision: record.Request.Git.CredentialRevision, Provider: gitconnector.Provider(record.Request.Git.Provider),
			RepositoryAuthority: record.Request.Git.RepositoryAuthority,
		}
	}
	resolvedGit, err := m.resolveGit(ctx, record.Request.CreatedByUserID, repositoryURL, selection)
	if err != nil {
		return err
	}
	_, _, err = m.startRunner(ctx, runner, record, m.publishConfig(resolvedGit), "")
	return err
}

func verifyRecoveredRunner(ctx context.Context, runner runnerport.Client, scope runnerport.ExecutionScope, record persistedRecord) (runnerport.Execution, error) {
	runtimeGeneration, validRuntime := positiveDiagnosticGeneration(record.Restore.TargetRuntimeGeneration)
	executionGeneration, validExecution := positiveDiagnosticGeneration(record.ActiveExecutionGeneration)
	if !validRuntime || !validExecution {
		return runnerport.Execution{}, errTaskObservationMismatch
	}
	return runner.VerifyRuntimeRestore(ctx, runnerport.VerifyRuntimeRestoreRequest{
		ExecutionScope: scope, SnapshotID: record.Restore.SnapshotID,
		RuntimeGeneration: runtimeGeneration, ExecutionGeneration: executionGeneration,
	})
}

func compatibleHandleFence(persisted, discovered sandbox.Handle) bool {
	for _, binding := range [][2]string{
		{string(persisted.InstallationID), string(discovered.InstallationID)},
		{persisted.ProviderID, discovered.ProviderID},
		{persisted.ProviderInstanceID, discovered.ProviderInstanceID},
		{persisted.ProtocolVersion, discovered.ProtocolVersion},
		{string(persisted.SpecDigest), string(discovered.SpecDigest)},
	} {
		if binding[0] != "" && binding[0] != binding[1] {
			return false
		}
	}
	return true
}

func durableTaskTerminal(record persistedRecord, snapshot TaskSnapshot) bool {
	return record.TerminalAt != nil && terminalListStatus(snapshot.Status)
}

var errTaskObservationMismatch = errors.New("observed task route or generation does not match the active record")

func matchesTaskObservation(record persistedRecord, snapshot TaskSnapshot) bool {
	return snapshot.TaskID == record.TaskID && snapshot.WorkspaceID == record.WorkspaceID &&
		max(1, snapshot.RuntimeGeneration) == max(1, record.RuntimeGeneration) &&
		max(1, snapshot.ExecutionGeneration) == max(1, record.ActiveExecutionGeneration)
}

func matchesTerminalTask(record persistedRecord, handle sandbox.Handle, snapshot TaskSnapshot) bool {
	if retiredLocalRecord(record) || record.Lost || record.SandboxDeleted || record.DeletionPending {
		return false
	}
	if handle.TaskID != "" && record.SandboxID != "" && handle.TaskID != record.SandboxID {
		return false
	}
	return matchesTaskObservation(record, snapshot)
}

func (m *Manager) refreshDurableTaskObservation(ctx context.Context, hint activeTaskObservation) {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	record, err := m.loadTaskForObservation(probeCtx, hint)
	if err != nil || !pollableTaskObservation(record) {
		return
	}
	if m.observeInProcessTerminal(probeCtx, record) {
		return
	}
	value, runner, execution, err := m.observeActiveTask(probeCtx, record)
	if err != nil || probeCtx.Err() != nil {
		return
	}
	_ = m.applyRunnerObservation(probeCtx, record, value, runner, execution, false)
}

func (m *Manager) observeInProcessTerminal(ctx context.Context, record persistedRecord) bool {
	m.mu.RLock()
	prior := m.routes[record.TaskID]
	m.mu.RUnlock()
	if currentObservationRunner(prior, record) != nil {
		return false
	}
	runner := m.openInProcessHistoryRunner(record)
	if runner == nil {
		return false
	}
	defer closeRunner(runner)
	execution, err := readActiveTaskExecution(ctx, runner, record)
	if err != nil || !terminalListStatus(taskStatus(execution.Status)) || ctx.Err() != nil {
		return false
	}
	_ = m.applyRunnerObservation(ctx, record, prior, runner, execution, true)
	return true
}

func pollableTaskObservation(record persistedRecord) bool {
	return hasDurableTaskRoute(record) && record.TerminalAt == nil && summaryRuntimePresent(record) &&
		!isPersonalTask(record) && !retiredLocalRecord(record) &&
		(record.Restore == nil || record.Restore.State != RestorePreparing)
}

func (m *Manager) observeActiveTask(ctx context.Context, record persistedRecord) (*route, runnerport.Client, runnerport.Execution, error) {
	m.mu.RLock()
	prior := m.routes[record.TaskID]
	m.mu.RUnlock()
	if runner := currentObservationRunner(prior, record); runner != nil {
		execution, err := readActiveTaskExecution(ctx, runner, record)
		if err == nil {
			return prior, runner, execution, nil
		}
	}
	return m.reconnectObservationRoute(ctx, record, prior)
}

func (m *Manager) reconnectObservationRoute(ctx context.Context, record persistedRecord, prior *route) (*route, runnerport.Client, runnerport.Execution, error) {
	candidate, runner, err := m.dialObservationRunner(ctx, record)
	if err != nil {
		return nil, nil, runnerport.Execution{}, err
	}
	execution, err := readActiveTaskExecution(ctx, runner, record)
	if err != nil {
		closeRunner(runner)
		return nil, nil, runnerport.Execution{}, err
	}
	if err := m.publishObservationRoute(record, prior, candidate); err != nil {
		closeRunner(runner)
		return nil, nil, runnerport.Execution{}, err
	}
	return candidate, runner, execution, nil
}

func readActiveTaskExecution(ctx context.Context, runner runnerport.Client, record persistedRecord) (runnerport.Execution, error) {
	execution, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID})
	if err != nil {
		return runnerport.Execution{}, err
	}
	if !matchesTaskObservation(record, executionSnapshot(execution)) {
		return runnerport.Execution{}, errTaskObservationMismatch
	}
	return execution, nil
}

func currentObservationRunner(value *route, record persistedRecord) runnerport.Client {
	if value == nil {
		return nil
	}
	value.mu.RLock()
	defer value.mu.RUnlock()
	if value.deleting || value.lost || value.archived || value.workspaceID != record.WorkspaceID {
		return nil
	}
	if value.sandbox.ID != record.Sandbox.ID || value.sandbox.TaskID != record.SandboxID || !compatibleHandleFence(record.Sandbox, value.sandbox) {
		return nil
	}
	return value.runner
}

func (m *Manager) dialObservationRunner(ctx context.Context, record persistedRecord) (*route, runnerport.Client, error) {
	handle := record.Sandbox
	status, err := m.provider.Get(ctx, handle)
	if err != nil {
		return nil, nil, err
	}
	if !status.Ready || status.Phase.Terminal() {
		return nil, nil, errRunnerNotPublished
	}
	if status.RunnerAccess.Mode == "" && status.Endpoint == "" {
		status.RunnerAccess = handle.RunnerAccess
		status.Endpoint = handle.Endpoint
	}
	access, err := m.resolveRunnerAccess(ctx, handle, status.RunnerAccess, status.Endpoint)
	if err != nil {
		return nil, nil, err
	}
	runner, err := m.dialRunnerAccess(access, m.runnerToken(record.SandboxID))
	if err != nil {
		return nil, nil, err
	}
	repositoryURL, _ := normalizeRepositoryURL(record.Request.Repository)
	repositoryParsed, _ := url.Parse(repositoryURL)
	value := &route{
		workspaceID: record.WorkspaceID, sandbox: handle, runner: runner, last: cachedTaskSnapshot(record),
		repositoryHost: canonicalAuthority(repositoryParsed), gatewayHost: record.GatewayAuthority,
	}
	return value, runner, nil
}

func (m *Manager) publishObservationRoute(record persistedRecord, prior, candidate *route) error {
	m.mu.Lock()
	current, exists := m.records[record.TaskID]
	value := m.routes[record.TaskID]
	if !exists || current.Revision != record.Revision || value != prior || observationRouteDeleting(prior) {
		m.mu.Unlock()
		return errTaskObservationMismatch
	}
	m.routes[record.TaskID] = candidate
	m.mu.Unlock()
	retireObservationRoute(prior)
	return nil
}

func observationRouteDeleting(value *route) bool {
	if value == nil {
		return false
	}
	value.mu.RLock()
	defer value.mu.RUnlock()
	return value.deleting
}

func retireObservationRoute(value *route) {
	if value == nil {
		return
	}
	value.mu.Lock()
	runner := value.runner
	value.runner = nil
	value.mu.Unlock()
	closeRunner(runner)
}

func (m *Manager) applyRunnerObservation(ctx context.Context, record persistedRecord, value *route, runner runnerport.Client, execution runnerport.Execution, historyOnly bool) error {
	snapshot := executionSnapshot(execution)
	if !m.currentTaskObservation(record, value, snapshot) {
		return errTaskObservationMismatch
	}
	snapshot = hydrateRunnerSnapshot(initialSnapshot(record), snapshot)
	snapshot.RuntimeAvailable = !historyOnly
	if err := m.persistListSnapshot(ctx, snapshot); err != nil {
		return err
	}
	if !m.currentTaskObservation(record, value, snapshot) {
		return errTaskObservationMismatch
	}
	handle := record.Sandbox
	if value != nil {
		value.mu.Lock()
		value.last = snapshot
		handle = value.sandbox
		value.mu.Unlock()
	}
	if err := m.persistTaskObservationFacts(ctx, snapshot, execution); err != nil {
		return err
	}
	m.observeTerminal(ctx, record.TaskID, handle, runner, snapshot)
	return nil
}

func (m *Manager) currentTaskObservation(record persistedRecord, value *route, snapshot TaskSnapshot) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	current, ok := m.records[record.TaskID]
	return ok && m.routes[record.TaskID] == value && pollableTaskObservation(current) &&
		!observationRouteDeleting(value) && matchesTaskObservation(current, snapshot)
}

func (m *Manager) persistTaskObservationFacts(ctx context.Context, snapshot TaskSnapshot, execution runnerport.Execution) error {
	if m.observabilityRuns == nil || m.observabilityRuns.Facts == nil {
		return nil
	}
	if err := m.observabilityRuns.ObserveExecution(ctx, snapshot.WorkspaceID, snapshot.TaskID, string(snapshot.Status), execution.ExecutionGeneration); err != nil {
		return err
	}
	if !m.syncObservationFacts(ctx, snapshot.WorkspaceID, snapshot.TaskID, execution.ObservationFacts) {
		return errors.New("persist Task observation facts")
	}
	return nil
}
