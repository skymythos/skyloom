package remotetask

import (
	"context"
	"errors"
	"fmt"

	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type sandboxDeletionReason string

const (
	sandboxDeletionTaskDeleted      sandboxDeletionReason = "task_deleted"
	sandboxDeletionLifecycleExpired sandboxDeletionReason = "lifecycle_expired"
)

func (m *Manager) deleteSandbox(ctx context.Context, handle sandbox.Handle, reason sandboxDeletionReason) error {
	if reason != sandboxDeletionTaskDeleted && reason != sandboxDeletionLifecycleExpired {
		return fmt.Errorf("unsupported Sandbox deletion reason %q", reason)
	}
	if err := m.flushSandboxFacts(ctx, handle); err != nil {
		return err
	}
	if err := m.provider.Delete(ctx, handle); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		return err
	}
	if err := m.releaseFrozenSandbox(ctx, handle); err != nil {
		return fmt.Errorf("release sandbox resource reservation: %w", err)
	}
	return nil
}

func resetRouteDeleting(value *route) {
	if value == nil {
		return
	}
	value.mu.Lock()
	value.deleting = false
	value.mu.Unlock()
}

func (m *Manager) Observability(ctx context.Context, workspaceID, taskID string) (observability.Report, error) {
	if err := m.ensureObservabilityTask(ctx, workspaceID, taskID); err != nil {
		return observability.Report{}, err
	}
	if m.observabilityBackend == nil {
		return observability.Report{}, errors.New("task observability is unavailable")
	}
	report, err := m.observabilityBackend.QueryTask(ctx, observability.TaskQuery{WorkspaceID: workspaceID, TaskID: taskID})
	if errors.Is(err, observability.ErrTelemetryNotFound) && m.observabilityRuns != nil {
		run, runErr := m.observabilityRuns.GetByTask(ctx, workspaceID, taskID)
		if runErr == nil {
			return reportFromObservabilityRunIndex(run), nil
		}
	}
	if err != nil {
		return observability.Report{}, fmt.Errorf("query task observability backend: %w", err)
	}
	if m.observabilityRuns != nil {
		run, runErr := m.observabilityRuns.GetByTask(ctx, workspaceID, taskID)
		if runErr != nil {
			return observability.Report{}, runErr
		}
		report = reportWithRunLifecycle(run, report)
	}
	return report, nil
}

func (m *Manager) route(workspaceID, taskID string) (*route, error) {
	m.mu.RLock()
	value, exists := m.routes[taskID]
	record, recorded := m.records[taskID]
	m.mu.RUnlock()
	if !exists || workspaceID != "" && value.workspaceID != workspaceID {
		return nil, ErrTaskNotFound
	}
	if recorded && retiredLocalRecord(record) {
		return nil, executioncore.ErrTargetUnavailable
	}
	value.mu.RLock()
	deleting := value.deleting
	offlinePending := value.runner == nil && !value.archived && !value.lost
	value.mu.RUnlock()
	if deleting {
		return nil, ErrTaskNotFound
	}
	if offlinePending && recorded && record.Creation.Status == CreationSucceeded && m.isInProcessRunnerRecord(record) {
		return nil, errRunnerNotPublished
	}
	return value, nil
}

func failedSandboxSnapshot(snapshot TaskSnapshot, workspaceID, taskID string) TaskSnapshot {
	if snapshot.TaskID == "" {
		snapshot.TaskID = taskID
		snapshot.WorkspaceID = workspaceID
	}
	snapshot.Status = TaskFailed
	snapshot.RuntimeAvailable = false
	return snapshot
}

func (m *Manager) resolveRunnerAccess(ctx context.Context, handle sandbox.Handle, access sandbox.RunnerAccess, fallbackEndpoint string) (sandbox.RunnerAccess, error) {
	resolved := access
	if resolver, ok := m.provider.(sandbox.RunnerAccessResolver); ok {
		var err error
		resolved, err = resolver.ResolveRunnerAccess(ctx, handle)
		if err != nil {
			return sandbox.RunnerAccess{}, err
		}
		fallbackEndpoint = ""
	}
	validated, err := runnerAccess(resolved, fallbackEndpoint)
	if err != nil {
		return sandbox.RunnerAccess{}, err
	}
	// 进程内 Runner 的端点是拨号器的路由标识，Sandbox Gateway 无法代理它。
	if m.usesInProcessRunner != nil && m.usesInProcessRunner(handle, validated) {
		return validated, nil
	}
	if m.runnerRelayEndpoint != "" {
		return sandbox.RunnerAccess{
			Mode:       sandbox.RunnerAccessRelay,
			Endpoint:   m.runnerRelayEndpoint,
			RouteID:    handle.TaskID,
			Generation: validated.Generation,
		}, nil
	}
	return validated, nil
}

// resolveRunnerObservation reads the provider's current status for server-side
// route resolution. Direct observations are dialed only by Sandbox Gateway;
// relay observations are nested through Gateway with the provider RouteID.
func (m *Manager) resolveRunnerObservation(ctx context.Context, handle sandbox.Handle, access sandbox.RunnerAccess, fallbackEndpoint string) (sandbox.RunnerAccess, error) {
	if resolver, ok := m.provider.(sandbox.RunnerAccessResolver); ok {
		resolved, err := resolver.ResolveRunnerAccess(ctx, handle)
		if err != nil {
			return sandbox.RunnerAccess{}, err
		}
		access, fallbackEndpoint = resolved, ""
	}
	return runnerAccess(access, fallbackEndpoint)
}

func runnerAccess(access sandbox.RunnerAccess, fallbackEndpoint string) (sandbox.RunnerAccess, error) {
	if access.Mode == "" {
		access = sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: fallbackEndpoint, Generation: 1}
	}
	if err := access.Validate(); err != nil {
		return sandbox.RunnerAccess{}, err
	}
	return access, nil
}
