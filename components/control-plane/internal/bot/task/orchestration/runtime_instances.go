package remotetask

import (
	"context"
	"sort"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// AgentRuntimeInstance is the product projection of a Task-owned execution
// environment. The Task record remains authoritative; provider observations
// enrich it with actual lifecycle state and never manufacture Ready state.
type AgentRuntimeInstance = taskcontract.RuntimeInstance
type AgentRuntimeStage = taskcontract.RuntimeStage

func (m *Manager) ListRuntimeInstances(ctx context.Context, workspaceID string) ([]AgentRuntimeInstance, error) {
	m.mu.RLock()
	records := make([]persistedRecord, 0, len(m.records))
	for _, record := range m.records {
		if record.WorkspaceID == workspaceID && !isPersonalTask(record) {
			records = append(records, record)
		}
	}
	m.mu.RUnlock()

	handles, providerErr := m.provider.List(ctx)
	observed := make(map[string]sandbox.Handle, len(handles))
	for _, handle := range handles {
		observed[handle.TaskID] = handle
	}
	results := make([]AgentRuntimeInstance, 0, len(records)+len(observed))
	knownTasks := make(map[string]struct{}, len(records))
	for _, record := range records {
		knownTasks[record.TaskID] = struct{}{}
		if record.SandboxID != "" {
			knownTasks[record.SandboxID] = struct{}{}
		}
		handle, found := observed[record.SandboxID]
		if !found {
			handle, found = observed[record.TaskID]
		}
		results = append(results, m.runtimeInstance(ctx, record, handle, found, providerErr))
	}
	if providerErr == nil {
		for _, handle := range observed {
			if handle.WorkspaceID != workspaceID {
				continue
			}
			if _, exists := knownTasks[handle.PublicTaskID]; exists {
				continue
			}
			if _, exists := knownTasks[handle.TaskID]; exists {
				continue
			}
			status, _ := m.provider.Get(ctx, handle)
			results = append(results, AgentRuntimeInstance{
				RuntimeID: handle.TaskID, TaskID: handle.PublicTaskID, WorkspaceID: workspaceID,
				State: "orphan", ProviderPhase: status.Phase, Ready: status.Ready,
				ReasonCode: status.ReasonCode, ProviderID: handle.ProviderID,
				ProviderInstanceID: handle.ProviderInstanceID, SpecDigest: handle.SpecDigest,
			})
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].CreatedAt.After(results[j].CreatedAt) })
	return results, nil
}

func (m *Manager) GetRuntimeInstance(ctx context.Context, workspaceID, taskID string) (AgentRuntimeInstance, error) {
	values, err := m.ListRuntimeInstances(ctx, workspaceID)
	if err != nil {
		return AgentRuntimeInstance{}, err
	}
	for _, value := range values {
		if value.TaskID == taskID || value.RuntimeID == taskID {
			return value, nil
		}
	}
	return AgentRuntimeInstance{}, ErrTaskNotFound
}

func (m *Manager) runtimeInstance(ctx context.Context, record persistedRecord, handle sandbox.Handle, observed bool, providerErr error) AgentRuntimeInstance {
	value := AgentRuntimeInstance{
		RuntimeID: record.SandboxID, TaskID: record.TaskID, WorkspaceID: record.WorkspaceID,
		TaskTitle: record.Request.Title, RuntimeGeneration: record.RuntimeGeneration,
		ExecutionGeneration: record.ActiveExecutionGeneration, Runtime: record.Request.Runtime,
		TerminalAt: record.TerminalAt, RetainUntil: record.RetainUntil,
		ProviderID: record.Sandbox.ProviderID, ProviderInstanceID: record.Sandbox.ProviderInstanceID,
		OwnerUserID: record.Request.CreatedByUserID, SpecDigest: record.Sandbox.SpecDigest,
	}
	if retiredLocalRecord(record) {
		value.State, value.ReasonCode = "unavailable", "native_machine_disabled"
		return value
	}
	if record.SandboxSelection != nil {
		value.SandboxType = record.SandboxSelection.Template.ID
		value.SandboxTypeVersion = record.SandboxSelection.Template.Version
	}
	snapshot := initialSnapshot(record)
	if record.Creation.Status == CreationSucceeded {
		if route, err := m.route(record.WorkspaceID, record.TaskID); err == nil {
			requestCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			liveSnapshot, snapshotErr := m.snapshot(requestCtx, route, record.WorkspaceID, record.TaskID)
			cancel()
			if snapshotErr == nil {
				snapshot = liveSnapshot
			}
		}
	}
	if snapshot.Title != "" {
		value.TaskTitle = snapshot.Title
	}
	value.TaskStatus = snapshot.Status
	value.CreatedAt = record.Creation.AcceptedAt
	if value.CreatedAt.IsZero() {
		value.CreatedAt = snapshot.Context.FrozenAt
	}
	if snapshot.ExecutionGeneration > 0 {
		value.ExecutionGeneration = snapshot.ExecutionGeneration
	}
	for index := range snapshot.WorkNodes {
		worknode := snapshot.WorkNodes[index]
		if worknode.Status == StageRunning || value.CurrentStage == nil && worknode.Status == StagePending {
			value.CurrentStage = &AgentRuntimeStage{ID: worknode.ID, Title: worknode.Title, Status: worknode.Status, Attempt: worknode.Attempt}
			if worknode.Status == StageRunning {
				break
			}
		}
	}
	if value.CreatedAt.IsZero() {
		value.CreatedAt = m.now().UTC()
	}
	if record.SandboxDeleted {
		value.State = "archived"
		return value
	}
	if record.Lost || providerErr == nil && !observed {
		value.State = "lost"
		return value
	}
	if providerErr != nil {
		value.State = "unknown"
		return value
	}
	status, err := m.provider.Get(ctx, handle)
	if err != nil {
		value.State = "lost"
		return value
	}
	value.ProviderPhase, value.Ready, value.ReasonCode = status.Phase, status.Ready, status.ReasonCode
	value.ProviderID, value.ProviderInstanceID, value.SpecDigest = handle.ProviderID, handle.ProviderInstanceID, handle.SpecDigest
	switch {
	case status.Ready && value.TaskStatus == TaskRunning:
		value.State = "running"
	case status.Ready:
		value.State = "retained"
	case status.Phase == sandbox.PhasePending:
		value.State = "provisioning"
	case status.Phase == sandbox.PhaseFailed:
		value.State = "failed"
	default:
		value.State = "unavailable"
	}
	return value
}
