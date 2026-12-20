package remotetask

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func diagnosticAccessPorts(enabled bool) []sandbox.AccessPort {
	if !enabled {
		return nil
	}
	return []sandbox.AccessPort{{Name: "diagnostics", Port: 17690, Exposure: sandbox.AccessInternal}}
}

// DiagnosticTarget 只观察既有 Task；不存在的运行时不会因诊断恢复或创建。
// endpoint 为空时 evidence 仅代表已保存的状态，不能视为现场读取结果。
func (m *Manager) DiagnosticTarget(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(target.WorkspaceID) || target.Kind != "task" {
		return target, diagnostics.Endpoint{}, nil, ErrTaskNotFound
	}
	snapshot, err := m.Snapshot(iam.WithPrincipal(ctx, p), target.WorkspaceID, target.ID)
	if err != nil {
		return target, diagnostics.Endpoint{}, nil, err
	}
	target, current := selectTaskDiagnosticTarget(snapshot, target)
	evidence := taskDiagnosticEvidence(snapshot, target)
	if !current || m.diagnostics == nil {
		return target, diagnostics.Endpoint{}, evidence, nil
	}
	endpoint := m.liveDiagnosticEndpoint(ctx, target)
	return target, endpoint, evidence, nil
}

func selectTaskDiagnosticTarget(snapshot TaskSnapshot, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, bool) {
	generation, valid := positiveDiagnosticGeneration(snapshot.RuntimeGeneration)
	if !valid || snapshot.ExecutionGeneration < 1 {
		return target, false
	}
	if target.Generation == 0 {
		target.Generation = generation
	}
	if target.ExecutionGeneration == 0 {
		target.ExecutionGeneration = snapshot.ExecutionGeneration
	}
	if target.Generation != generation || target.ExecutionGeneration != snapshot.ExecutionGeneration {
		return target, false
	}
	node, found := selectTaskDiagnosticNode(snapshot.WorkNodes, target.WorkNodeID)
	if !found {
		return target, false
	}
	target.WorkNodeID = node.ID
	if target.Attempt == 0 {
		target.Attempt = node.Attempt
	}
	return target, target.Attempt > 0 && target.Attempt == node.Attempt
}

func selectTaskDiagnosticNode(nodes []StageSnapshot, id string) (StageSnapshot, bool) {
	if id == "" && len(nodes) == 1 {
		return nodes[0], true
	}
	for _, node := range nodes {
		if node.ID == id {
			return node, true
		}
	}
	return StageSnapshot{}, false
}

func positiveDiagnosticGeneration(generation int) (uint64, bool) {
	if generation < 1 {
		return 0, false
	}
	return uint64(generation), true
}

func taskDiagnosticEvidence(snapshot TaskSnapshot, target sandboxdiagnostic.Target) []sandboxdiagnostic.Evidence {
	evidence := []sandboxdiagnostic.Evidence{{Source: "persisted_task_state", Text: fmt.Sprintf("Task status: %s; current runtime generation: %d; current execution generation: %d", snapshot.Status, snapshot.RuntimeGeneration, snapshot.ExecutionGeneration)}}
	if target.ExecutionGeneration != snapshot.ExecutionGeneration {
		return evidence
	}
	for _, node := range snapshot.WorkNodes {
		if node.ID != target.WorkNodeID {
			continue
		}
		var selected any
		if node.Attempt == target.Attempt {
			selected = map[string]any{"workNodeId": node.ID, "attempt": node.Attempt, "status": node.Status, "failure": node.Failure, "result": node.Result}
		} else {
			selected = taskDiagnosticAttempt(node, target.Attempt)
		}
		if selected != nil {
			text, _ := json.Marshal(selected)
			evidence = append(evidence, sandboxdiagnostic.Evidence{Source: "persisted_worknode_attempt", Text: string(text)})
		}
	}
	return evidence
}

func taskDiagnosticAttempt(node StageSnapshot, attempt int) any {
	for _, item := range node.Attempts {
		if item.Attempt == attempt {
			return map[string]any{"workNodeId": node.ID, "attempt": item.Attempt, "generation": item.Generation, "status": item.Status, "failure": item.Failure, "result": item.Result}
		}
	}
	return nil
}

// liveDiagnosticEndpoint 仅暴露运行实例与执行代次同时匹配的活动路由。
// Provider 查询期间发生切代或销毁时，再次核对权威记录并返回空 endpoint，不复用旧 IP。
func (m *Manager) liveDiagnosticEndpoint(ctx context.Context, target sandboxdiagnostic.Target) diagnostics.Endpoint {
	value, valid := m.diagnosticRoute(target)
	if !valid {
		return diagnostics.Endpoint{}
	}
	handle, valid := diagnosticSandbox(value)
	if !valid {
		return diagnostics.Endpoint{}
	}
	status, err := m.provider.Get(ctx, handle)
	if err != nil || !status.Ready || net.ParseIP(status.PodIP) == nil {
		return diagnostics.Endpoint{}
	}
	if !m.diagnosticRouteUnchanged(target, value, handle.ID) {
		return diagnostics.Endpoint{}
	}
	return diagnostics.Endpoint{ManagementURL: (&url.URL{Scheme: "http", Host: net.JoinHostPort(status.PodIP, "8081")}).String(), Identity: sandboxidentity.Identity{Kind: "task", ID: target.ID, Generation: target.Generation}}
}

func (m *Manager) diagnosticRoute(target sandboxdiagnostic.Target) (*route, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	record, exists := m.records[target.ID]
	value := m.routes[target.ID]
	if !exists || value == nil || !diagnosticRecordCurrent(record, target) {
		return nil, false
	}
	return value, true
}

func diagnosticRecordCurrent(record persistedRecord, target sandboxdiagnostic.Target) bool {
	generation, valid := positiveDiagnosticGeneration(record.RuntimeGeneration)
	return valid && !record.Lost && !record.SandboxDeleted && generation == target.Generation &&
		record.ActiveExecutionGeneration > 0 && record.ActiveExecutionGeneration == target.ExecutionGeneration
}

func diagnosticSandbox(value *route) (sandbox.Handle, bool) {
	value.mu.RLock()
	defer value.mu.RUnlock()
	return value.sandbox, !value.lost && !value.archived && !value.deleting
}

func (m *Manager) diagnosticRouteUnchanged(target sandboxdiagnostic.Target, expected *route, sandboxID string) bool {
	current, valid := m.diagnosticRoute(target)
	if !valid || current != expected {
		return false
	}
	handle, valid := diagnosticSandbox(current)
	return valid && handle.ID == sandboxID
}
