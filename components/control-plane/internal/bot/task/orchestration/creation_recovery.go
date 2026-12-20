package remotetask

import (
	"context"
	"errors"
	"fmt"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var errCreationRecoveryIndeterminate = errors.New("task creation recovery cannot establish whether the previous runner accepted execution")

// recoverCreationRuntime replaces only a bootstrap which cannot be reused. The
// old identity is journaled before any provider mutation; retries complete that
// retirement before provisioning the already-journaled replacement.
func (m *Manager) recoverCreationRuntime(ctx context.Context, lease *creationLease, record persistedRecord) (persistedRecord, error) {
	if err := rejectRetiredLocalRecord(record); err != nil {
		return record, err
	}
	record.CreationRuntimeHistory = append([]persistedCreationRuntime(nil), record.CreationRuntimeHistory...)
	if err := m.retireCreationRuntimes(ctx, lease, &record); err != nil {
		return record, err
	}
	handle := record.Sandbox
	if handle.ID == "" {
		handles, err := m.provider.List(ctx)
		if err != nil {
			return record, fmt.Errorf("locate frozen creation sandbox: %w", err)
		}
		for _, candidate := range handles {
			if candidate.TaskID == record.SandboxID {
				handle = candidate
				break
			}
		}
	}
	var observed sandbox.Status
	missing := handle.ID == ""
	if !missing {
		var err error
		observed, err = m.provider.Get(ctx, handle)
		if errors.Is(err, sandbox.ErrNotFound) {
			missing = true
		} else if err != nil {
			return record, fmt.Errorf("observe frozen creation sandbox: %w", err)
		}
	}
	runtime := record.Request.Runtime
	var err error
	if m.resolveRuntimeForRequest != nil {
		runtime, err = m.resolveRuntimeForRequest(ctx, record.Request)
	} else if m.resolveRuntime != nil {
		runtime, err = m.resolveRuntime(ctx)
	}
	if err != nil {
		return record, fmt.Errorf("resolve creation recovery runtime: %w", err)
	}
	imageChanged := runtime.RunnerImage != "" && runtime.RunnerImage != record.FrozenLifecycleSpec.Bootstrap.Runtime.Image
	expiry := creationBootstrapExpiry(record)
	expired := !expiry.IsZero() && !m.now().Before(expiry)
	// A healthy, initialized runner no longer needs its bootstrap leases. Token
	// expiry alone must never interrupt it or replace an accepted execution.
	reason := ""
	switch {
	case record.CreationStartRejected && (missing || !observed.Ready):
		reason = "rejected_bootstrap_unavailable"
	case imageChanged:
		reason = "managed_runtime_changed"
	case !missing && observed.Phase.Terminal():
		reason = "bootstrap_terminated"
	case expired && (missing || !observed.Ready):
		reason = "bootstrap_credentials_expired"
	case missing && handle.ID != "":
		reason = "bootstrap_missing"
	}
	if reason == "" {
		return record, nil
	}
	if record.Creation.Step == CreationStartingExecution || record.Creation.Step == CreationDone {
		if (missing || !observed.Ready) && !record.CreationStartRejected {
			return record, errCreationRecoveryIndeterminate
		}
		if !missing && observed.Ready {
			access, err := m.resolveRunnerAccess(ctx, handle, observed.RunnerAccess, observed.Endpoint)
			if err != nil {
				return record, fmt.Errorf("%w: resolve previous runner", errCreationRecoveryIndeterminate)
			}
			runner, err := m.dialRunnerAccess(access, m.runnerToken(record.SandboxID))
			if err != nil {
				return record, fmt.Errorf("%w: connect previous runner", errCreationRecoveryIndeterminate)
			}
			_, executionErr := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID})
			closeRunner(runner)
			if executionErr == nil {
				return record, nil
			}
			if !errors.Is(executionErr, runnerport.ErrTaskNotFound) || !record.CreationStartRejected {
				return record, errCreationRecoveryIndeterminate
			}
		}
	}
	if handle.ID != "" {
		if _, ok := m.provider.(sandbox.CreationRuntimeRetirer); !ok {
			return record, errors.New("creation recovery requires provider lifecycle retirement support")
		}
	}
	replacement, issued, err := m.prepareCreationReplacement(ctx, record, runtime)
	if err != nil {
		return record, err
	}
	replacement.CreationStartRejected = false
	replacement.CreationRuntimeHistory = append(append([]persistedCreationRuntime(nil), record.CreationRuntimeHistory...), persistedCreationRuntime{
		Sandbox: handle, Lifecycle: *record.FrozenLifecycleSpec, RuntimeGeneration: record.RuntimeGeneration,
		Retired: handle.ID == "", Reason: reason, ReplacedAt: m.now().UTC(),
	})
	if err := m.checkpointCreation(ctx, lease, &replacement, CreationProvisioning); err != nil {
		for _, ref := range issued {
			_ = m.secretLeases.Revoke(context.WithoutCancel(ctx), ref.LeaseID)
		}
		return record, err
	}
	if err := m.retireCreationRuntimes(ctx, lease, &replacement); err != nil {
		return replacement, err
	}
	return replacement, nil
}

func creationBootstrapExpiry(record persistedRecord) time.Time {
	expiry := record.CreationBootstrapExpiresAt
	if expiry.IsZero() && !record.Request.FrozenAt.IsZero() {
		expiry = record.Request.FrozenAt.Add(2 * time.Hour)
	}
	if record.FrozenLifecycleSpec != nil {
		for _, ref := range record.FrozenLifecycleSpec.Bootstrap.SecretLeases {
			if !ref.ExpiresAt.IsZero() && (expiry.IsZero() || ref.ExpiresAt.Before(expiry)) {
				expiry = ref.ExpiresAt
			}
		}
	}
	return expiry
}

func (m *Manager) retireCreationRuntimes(ctx context.Context, lease *creationLease, record *persistedRecord) error {
	for i := range record.CreationRuntimeHistory {
		previous := &record.CreationRuntimeHistory[i]
		if previous.Retired {
			continue
		}
		lifecycle, ok := m.provider.(sandbox.CreationRuntimeRetirer)
		if !ok {
			return errors.New("creation recovery requires provider lifecycle retirement support")
		}
		retireCtx, cancel := context.WithTimeout(ctx, m.readyTimeout)
		err := lifecycle.RetireRuntime(retireCtx, previous.Sandbox)
		cancel()
		if err != nil {
			return fmt.Errorf("retire previous creation runtime: %w", err)
		}
		if err := m.releaseFrozenSandbox(ctx, previous.Sandbox); err != nil {
			return fmt.Errorf("release retired creation runtime reservation: %w", err)
		}

		previous.Retired = true
		if err := m.checkpointCreation(ctx, lease, record, record.Creation.Step); err != nil {
			return err
		}
		for _, ref := range previous.Lifecycle.Bootstrap.SecretLeases {
			_ = m.secretLeases.Revoke(ctx, ref.LeaseID)
		}
	}
	return nil
}

// reconcileCreationExecution reads the previously addressed Runner before any
// bootstrap retry. An accepted execution only rebuilds the control-plane route;
// it never issues StartExecution again. NotFound is insufficient when a prior
// RPC could still be in flight; only a persisted pre-execution rejection permits
// another start attempt.
func (m *Manager) reconcileCreationExecution(ctx context.Context, record persistedRecord) (bool, error) {
	observed, err := m.provider.Get(ctx, record.Sandbox)
	if errors.Is(err, sandbox.ErrNotFound) || err == nil && !observed.Ready {
		if record.CreationStartRejected {
			return false, nil
		}
		return false, errCreationRecoveryIndeterminate
	}
	if err != nil {
		return false, errCreationRecoveryIndeterminate
	}
	access, err := m.resolveRunnerAccess(ctx, record.Sandbox, observed.RunnerAccess, observed.Endpoint)
	if err != nil {
		return false, errCreationRecoveryIndeterminate
	}
	runner, err := m.dialRunnerAccess(access, m.runnerToken(record.SandboxID))
	if err != nil {
		return false, errCreationRecoveryIndeterminate
	}
	execution, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID})
	if err != nil {
		closeRunner(runner)
		if errors.Is(err, runnerport.ErrTaskNotFound) && record.CreationStartRejected {
			return false, nil
		}
		return false, errCreationRecoveryIndeterminate
	}
	snapshot := hydrateRunnerSnapshot(initialSnapshot(record), executionSnapshot(execution))
	handle := record.Sandbox
	handle.RunnerAccess = access
	handle.PublicTaskID, handle.WorkspaceID = record.TaskID, record.WorkspaceID
	value := &route{workspaceID: record.WorkspaceID, sandbox: handle, runner: runner, last: snapshot,
		repositoryHost: record.Request.Git.RepositoryAuthority, gatewayHost: record.GatewayAuthority,
		dependencyHosts: dependencyAuthorities(record.ToolchainLock), publicFallback: record.ToolchainLock.SourceProfile.PublicFallback}
	m.mu.Lock()
	m.routes[record.TaskID] = value
	m.mu.Unlock()
	for _, ref := range record.FrozenLifecycleSpec.Bootstrap.SecretLeases {
		_ = m.secretLeases.Revoke(ctx, ref.LeaseID)
	}
	return true, nil
}

func (m *Manager) LookupChildTaskAcceptance(ctx context.Context, request taskcontract.CreateRequest) (string, error) {
	if m.creationRepository == nil || request.IdempotencyKey == "" || request.CreationSource != nil {
		return "", nil
	}
	intent, err := taskCreationIntent(request, false)
	if err != nil {
		return "", err
	}
	if err := normalizeCreationRequest(&intent); err != nil {
		return "", err
	}
	digest, err := creationRequestSHA256(intent)
	if err != nil {
		return "", err
	}
	accepted, err := m.creationRepository.LookupCreation(ctx, intent.WorkspaceID, intent.CreatedByUserID, intent.IdempotencyKey, digest)
	if errors.Is(err, errCreationJobUnavailable) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !matchesChildTaskAcceptance(accepted, intent) {
		return "", ErrTaskCreationConflict
	}
	return accepted.Record.TaskID, nil
}

func matchesChildTaskAcceptance(accepted creationAcceptance, intent CreateRequest) bool {
	rec, job := accepted.Record, accepted.Job
	return rec.Request.CreationSource == nil && rec.Request.CreatedByUserID == intent.CreatedByUserID &&
		matchesChildTaskRecord(rec, intent.WorkspaceID, job.TaskID, intent.IdempotencyKey)
}

func matchesChildTaskRecord(record persistedRecord, workspaceID, taskID, key string) bool {
	return record.WorkspaceID == workspaceID && record.TaskID == taskID && record.Creation.IdempotencyKey == key
}

func (m *Manager) LookupChildTaskTerminal(ctx context.Context, workspaceID, taskID, key string) (TaskStatus, string, error) {
	if m.repository == nil || workspaceID == "" || taskID == "" || key == "" {
		return "", "", nil
	}
	if pg, ok := m.repository.(*PostgresRepository); ok {
		return pg.lookupChildTaskTerminal(ctx, workspaceID, taskID, key)
	}
	record, err := m.repository.Get(ctx, taskID)
	if errors.Is(err, errRecordNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	status, title := childTaskTerminalEvidence(record, workspaceID, taskID, key)
	return status, title, nil
}

func childTaskTerminalEvidence(record persistedRecord, workspaceID, taskID, key string) (TaskStatus, string) {
	if !matchesChildTaskRecord(record, workspaceID, taskID, key) {
		return "", ""
	}
	if record.Creation.Status == CreationFailed && record.Creation.CompletedAt != nil {
		return TaskFailed, record.Request.Title
	}
	if snap := record.FinalSnapshot; snap != nil && snap.WorkspaceID == workspaceID &&
		snap.TaskID == taskID && snap.ExecutionGeneration == record.ActiveExecutionGeneration && terminalTask(snap.Status) {
		return snap.Status, snap.Title
	}
	return "", ""
}

func (r *PostgresRepository) lookupChildTaskTerminal(ctx context.Context, workspaceID, taskID, key string) (TaskStatus, string, error) {
	const sql = `
SELECT CASE
  WHEN j.state = 'failed' AND r.payload#>>'{creation,status}' = 'failed' THEN 'failed'
  WHEN j.state = 'canceled' THEN 'canceled'
  WHEN j.state = 'succeeded' THEN COALESCE(terminal.snapshot->>'status', '')
  ELSE '' END,
  COALESCE(terminal.snapshot->>'title', r.payload#>>'{request,title}', '')
FROM task_orchestration_records r
JOIN task_creation_jobs j USING (task_id, workspace_id)
LEFT JOIN LATERAL (
  SELECT evidence.snapshot FROM (
    SELECT s.snapshot, 1 AS priority FROM task_terminal_learning_snapshots s
    WHERE s.task_id = r.task_id AND s.execution_generation = r.active_execution_generation
    UNION ALL
    SELECT r.payload->'finalSnapshot', 2
    WHERE r.payload#>>'{finalSnapshot,executionGeneration}' = r.active_execution_generation::text
  ) evidence
  WHERE evidence.snapshot->>'workspaceId' = r.workspace_id AND evidence.snapshot->>'taskId' = r.task_id
    AND evidence.snapshot->>'createdByUserId' = j.created_by_user_id
    AND evidence.snapshot->>'status' IN ('completed', 'failed', 'canceled')
  ORDER BY evidence.priority LIMIT 1
) terminal ON j.state = 'succeeded'
WHERE r.workspace_id = $1 AND r.task_id = $2 AND j.idempotency_key = $3
  AND r.payload#>>'{creation,idempotencyKey}' = j.idempotency_key
  AND r.payload#>>'{request,createdByUserId}' = j.created_by_user_id`
	var status TaskStatus
	var title string
	err := r.query.QueryRow(ctx, sql, workspaceID, taskID, key).Scan(&status, &title)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return status, title, err
}

var ErrTaskAcceptanceUnknown = errors.New("task acceptance commit outcome unknown")

func creationCommitError(err error) error {
	var pgErr *pgconn.PgError
	if errors.Is(err, pgx.ErrTxCommitRollback) || (errors.As(err, &pgErr) && pgErr.Severity == "ERROR" && pgErr.Code != "40003" && pgErr.Code != "08007") {
		return fmt.Errorf("commit task creation acceptance: %w", err)
	}
	return fmt.Errorf("%w: %w", ErrTaskAcceptanceUnknown, err)
}
