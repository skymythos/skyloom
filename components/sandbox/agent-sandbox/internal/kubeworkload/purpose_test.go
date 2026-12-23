package kubeworkload

import (
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestTranslateAgentRunSandbox(t *testing.T) {
	run := "automation-" + strings.Repeat("a", 32)
	spec := sandbox.SandboxSpec{Purpose: sandbox.PurposeAgentRun, InstallationID: "fusion-local", SandboxID: run + "-1", TaskID: run + "-1", WorkspaceID: "ws-1", RuntimeRevision: 3, TemplateRef: "fusion-agents-worker", AgentRun: &sandbox.AgentRunBinding{RunID: run, Incarnation: 1}, Bootstrap: sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: "registry.example/fusion@sha256:" + strings.Repeat("a", 64)}, Network: sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll}, Readiness: sandbox.Readiness{HTTPPath: "/automation/healthz", Port: 8081, Timeout: time.Minute}, AccessPorts: []sandbox.AccessPort{{Name: "worker", Port: 8081, Exposure: sandbox.AccessInternal}}}, RequiredFeatures: []sandbox.Feature{sandbox.FeatureBootstrap}}
	task, err := TranslateTopology(spec)
	if err != nil {
		t.Fatal(err)
	}
	if task.InitializeRepository || task.Labels[PurposeLabel] != "agent-run" || task.Labels[RunIDLabel] != run || task.Labels[IncarnationLabel] != "1" || task.Labels[workspaceLabel] != "ws-1" {
		t.Fatalf("task = %#v", task)
	}
	ports := containerPorts(task, 8081, 8082)
	if len(ports) != 1 || ports[0].(map[string]any)["name"] != "worker" {
		t.Fatalf("ports = %#v", ports)
	}
	if len(gatewayIngress(task.Labels)) != 0 {
		t.Fatal("agent-run Sandbox must not admit the Sandbox Gateway")
	}
	policy := NetworkPolicyObject("n", TaskLabels(task.Labels, "id", "fusion-local"), task.Network, task.AccessPorts...)
	ingress := policy["spec"].(map[string]any)["ingress"].([]any)
	if len(ingress) != 1 {
		t.Fatalf("ingress = %#v", ingress)
	}
}

func TestTaskRunnerKeepsRunnerPortsAndGatewayIngress(t *testing.T) {
	ports := containerPorts(Task{AccessPorts: []sandbox.AccessPort{{Name: "app", Port: 9090}}}, 8081, 8082)
	if len(ports) != 3 {
		t.Fatalf("ports = %#v", ports)
	}
	if len(gatewayIngress(map[string]string{})) != 1 || !taskRunner(sandbox.PurposeTask) || taskRunner(sandbox.PurposeAgentRun) {
		t.Fatal("task runner ingress or purpose changed")
	}
}
