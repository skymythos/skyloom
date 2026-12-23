package remotetask

import (
	"context"
	"errors"
	"strings"

	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxmodel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/model"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func ledgerIdentity(handle sandbox.Handle, sandboxID string) string {
	if id := strings.TrimSpace(handle.TaskID); id != "" {
		return id
	}
	return strings.TrimSpace(sandboxID)
}

func (m *Manager) reserveFrozenSandbox(ctx context.Context, handle sandbox.Handle, sandboxID string, resources sandbox.ResourceRequirements) error {
	if m == nil || m.reserveResources == nil {
		return nil
	}
	instanceID := strings.TrimSpace(handle.ProviderInstanceID)
	identity := ledgerIdentity(handle, sandboxID)
	if instanceID == "" || identity == "" {
		return errors.New("sandbox resource reservation is missing its instance or identity")
	}
	cpuMillis, memoryMiB, err := sandbox.ConfirmedAllocation(resources)
	if err != nil {
		return err
	}
	return m.reserveResources(ctx, instanceID, identity, cpuMillis, memoryMiB)
}

func (m *Manager) releaseFrozenSandbox(ctx context.Context, handle sandbox.Handle) error {
	if m == nil || m.releaseResources == nil || strings.TrimSpace(handle.ProviderInstanceID) == "" {
		return nil
	}
	identity := ledgerIdentity(handle, "")
	if identity == "" {
		return errors.New("sandbox resource release is missing its identity")
	}
	return m.releaseResources(ctx, strings.TrimSpace(handle.ProviderInstanceID), identity)
}

func assignFrozenHandle(handle sandbox.Handle, sandboxID, instanceID string) sandbox.Handle {
	if strings.TrimSpace(handle.TaskID) == "" {
		handle.TaskID = strings.TrimSpace(sandboxID)
	}
	if strings.TrimSpace(handle.ProviderInstanceID) == "" {
		handle.ProviderInstanceID = strings.TrimSpace(instanceID)
	}
	return handle
}

// ActiveResourceAllocations 列出仍占用容量的任务沙箱。无法证明归属或数量时返回 Unattributed。
func (m *Manager) ActiveResourceAllocations(ctx context.Context) ([]sandboxcatalog.ActiveAllocation, error) {
	if m == nil || m.repository == nil {
		return nil, errors.New("task allocation witness is unavailable")
	}
	records, err := m.repository.List(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]sandboxcatalog.ActiveAllocation, 0)
	for _, record := range records {
		values = append(values, taskAllocations(record)...)
	}
	return values, nil
}

func taskAllocations(record persistedRecord) []sandboxcatalog.ActiveAllocation {
	if isPersonalTask(record) || retiredLocalRecord(record) || record.SandboxDeleted {
		return nil
	}
	var values []sandboxcatalog.ActiveAllocation
	if allocation, ok := confirmedTaskAllocation(record.Sandbox, record.SandboxID, record.FrozenSandboxSpec, record.FrozenLifecycleSpec); ok {
		values = append(values, allocation)
	} else if taskCreationMayOwnSandbox(record) {
		values = append(values, sandboxcatalog.ActiveAllocation{Unattributed: true})
	}
	if record.Restore != nil && !record.Restore.SandboxDeleted {
		if allocation, ok := confirmedTaskAllocation(record.Restore.NewSandbox, record.Restore.NewSandbox.TaskID, record.FrozenSandboxSpec, record.FrozenLifecycleSpec); ok {
			values = append(values, allocation)
		} else if record.Restore.NewSandbox.ID != "" {
			values = append(values, sandboxcatalog.ActiveAllocation{Unattributed: true})
		}
	}
	return values
}

func confirmedTaskAllocation(handle sandbox.Handle, sandboxID string, frozen *sandboxmodel.Spec, lifecycle *sandbox.SandboxSpec) (sandboxcatalog.ActiveAllocation, bool) {
	if handle.ID == "" && strings.TrimSpace(handle.TaskID) == "" {
		return sandboxcatalog.ActiveAllocation{}, false
	}
	instanceID := strings.TrimSpace(handle.ProviderInstanceID)
	if instanceID == "" && frozen != nil {
		instanceID = strings.TrimSpace(frozen.Selection.InstanceID)
	}
	identity := ledgerIdentity(handle, sandboxID)
	if instanceID == "" || identity == "" || lifecycle == nil {
		return sandboxcatalog.ActiveAllocation{Unattributed: true}, true
	}
	cpuMillis, memoryMiB, err := sandbox.ConfirmedAllocation(lifecycle.Resources)
	if err != nil {
		return sandboxcatalog.ActiveAllocation{ProviderInstanceID: instanceID, Identity: identity, CPUMillis: -1, MemoryMiB: -1}, true
	}
	return sandboxcatalog.ActiveAllocation{ProviderInstanceID: instanceID, Identity: identity, CPUMillis: cpuMillis, MemoryMiB: memoryMiB}, true
}

func taskCreationMayOwnSandbox(record persistedRecord) bool {
	if record.FrozenLifecycleSpec == nil || record.Sandbox.ID != "" {
		return false
	}
	switch record.Creation.Step {
	case CreationProvisioning, CreationWaitingRunner, CreationStartingExecution, CreationDone:
		return record.Creation.Status == CreationRunning || record.Creation.Status == CreationRetrying || record.Creation.Status == CreationFailed || record.Creation.Status == CreationSucceeded
	default:
		return false
	}
}
