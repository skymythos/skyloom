package remotetask

import (
	"context"
	"errors"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"log/slog"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// flushSandboxFacts 只核对当前业务 Sandbox；临时恢复候选和已丢失的环境不伪造完整统计。
func (m *Manager) flushSandboxFacts(ctx context.Context, handle sandbox.Handle) error {
	if m.observabilityRuns == nil || m.observabilityRuns.Facts == nil {
		return nil
	}
	workspace, runner, last := m.sandboxFactSource(handle)
	if runner == nil {
		return nil
	}
	values, err := m.observabilityRuns.Facts.Read(ctx, workspace, []string{handle.TaskID})
	if err != nil {
		return err
	}
	known := values[handle.TaskID]
	if confirmedSandboxFacts(known, last) {
		return nil
	}
	execution, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: workspace, TaskID: handle.TaskID})
	if err != nil {
		return err
	}
	if !finalObservation(execution) {
		return errors.New("runner has not exported final observation facts for this execution generation")
	}
	return m.observabilityRuns.WriteFacts(ctx, workspace, handle.TaskID, execution.ObservationFacts)
}

func finalObservation(execution runnerport.Execution) bool {
	return terminalTask(TaskStatus(execution.Status)) && hasFinalObservation(execution.ObservationFacts, execution.ExecutionGeneration)
}

func hasFinalObservation(facts []observation.Fact, generation uint64) bool {
	for _, fact := range facts {
		if fact.Kind == "timing" && fact.Complete && fact.Generation == max(generation, 1) {
			return true
		}
	}
	return false
}

func (m *Manager) sandboxFactSource(handle sandbox.Handle) (string, runnerport.Client, TaskSnapshot) {
	m.mu.RLock()
	value := m.routes[handle.TaskID]
	m.mu.RUnlock()
	if value == nil {
		return "", nil, TaskSnapshot{}
	}
	value.mu.RLock()
	defer value.mu.RUnlock()
	if value.sandbox.ID != handle.ID || value.lost {
		return "", nil, TaskSnapshot{}
	}
	return value.workspaceID, value.runner, value.last.Clone()
}
func confirmedSandboxFacts(known observability.FactSummary, last TaskSnapshot) bool {
	return known.Complete && known.Generation == uint64(max(last.ExecutionGeneration, 1)) && terminalTask(last.Status)
}
func terminalTask(status TaskStatus) bool {
	switch status {
	case TaskCompleted, TaskFailed, TaskCanceled:
		return true
	default:
		return false
	}
}
func (m *Manager) syncObservationFacts(ctx context.Context, workspace, execution string, facts []observation.Fact) bool {
	if err := m.observabilityRuns.WriteFacts(ctx, workspace, execution, facts); err != nil {
		slog.Warn("execution statistics export deferred; sandbox retained", "task_id", execution)
		return false
	}
	return true
}
