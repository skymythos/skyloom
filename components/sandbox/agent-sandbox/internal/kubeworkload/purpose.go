package kubeworkload

import (
	"strconv"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// agent-run Sandbox 的标签。用途标签让 Chart 的 NetworkPolicy 区分 agent-run Pod 和任务 Pod；
// Run 和实例标签让控制面在重启后找到每个 Run 的 Sandbox。
const (
	PurposeLabel     = "fusion.io/sandbox-purpose"
	RunIDLabel       = "fusion.io/run-id"
	IncarnationLabel = "fusion.io/sandbox-incarnation"
	workspaceLabel   = "fusion.io/workspace-id"
)

// identityLabels 返回 Sandbox 的身份标签：开发机带用户，其他用途带工作区；agent-run 还带用途、Run 和实例。
func identityLabels(spec sandbox.SandboxSpec) map[string]string {
	labels := map[string]string{"fusion.io/runtime-profile-revision": strconv.FormatUint(spec.RuntimeRevision, 10)}
	if spec.Purpose == sandbox.PurposeGroup {
		labels[PurposeLabel] = string(sandbox.PurposeGroup)
		labels["fusion.io/group-id"] = spec.OwnerID
		return labels
	}
	if spec.Purpose == sandbox.PurposeDevelopment {
		labels["fusion.io/user-id"] = spec.OwnerID
		return labels
	}
	labels[workspaceLabel] = spec.WorkspaceID
	if spec.Purpose == sandbox.PurposeAgentRun && spec.AgentRun != nil {
		labels[PurposeLabel] = string(sandbox.PurposeAgentRun)
		labels[RunIDLabel] = spec.AgentRun.RunID
		labels[IncarnationLabel] = strconv.FormatUint(spec.AgentRun.Incarnation, 10)
	}
	return labels
}

// taskRunner 报告这个用途的 Pod 是否运行任务 Runner：Runner 的控制和 Web 端口经 Sandbox Gateway 访问。
func taskRunner(purpose sandbox.Purpose) bool {
	return purpose == "" || purpose == sandbox.PurposeTask
}

// containerPorts 返回 Runner 容器的端口。任务 Runner 有控制和 Web 端口，再加上访问端口。
// 开发机和 agent-run Sandbox 只声明访问端口：同时声明会让 8081/TCP 在 Sandbox CRD 的端口中重复，
// Kubernetes 准入失败。
func containerPorts(task Task, controlPort, webPort int) []any {
	ports := []any{}
	if taskRunner(task.Purpose) {
		ports = append(ports,
			map[string]any{"name": "runner-control", "containerPort": controlPort},
			map[string]any{"name": "runner-web", "containerPort": webPort})
	}
	for _, access := range task.AccessPorts {
		ports = append(ports, map[string]any{"name": access.Name, "containerPort": access.Port})
	}
	return ports
}

// gatewayIngress 返回 Sandbox Gateway 到 Runner 端口的入站规则。agent-run Sandbox 不经过
// Sandbox Gateway，只有控制面能访问它的 Worker，所以没有这条规则。
func gatewayIngress(labels map[string]string) []any {
	if labels[PurposeLabel] == string(sandbox.PurposeAgentRun) {
		return []any{}
	}
	return []any{map[string]any{
		"from":  []any{map[string]any{"podSelector": map[string]any{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-sandbox-gateway"}}}},
		"ports": []any{map[string]any{"protocol": "TCP", "port": 8081}, map[string]any{"protocol": "TCP", "port": 8082}},
	}}
}
