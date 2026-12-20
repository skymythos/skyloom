package agentsandbox

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const agentRunID = "automation-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func agentRunSpec() sandbox.SandboxSpec {
	return sandbox.SandboxSpec{
		Purpose: sandbox.PurposeAgentRun, InstallationID: "fusion-local", SandboxID: agentRunID + "-2", TaskID: agentRunID + "-2",
		WorkspaceID: "ws-1", RuntimeRevision: 1, TemplateRef: "fusion-agents-worker",
		AgentRun: &sandbox.AgentRunBinding{RunID: agentRunID, Incarnation: 2},
		Bootstrap: sandbox.BootstrapPlan{
			Runtime:     sandbox.RuntimePlan{Image: "registry.example/fusion@sha256:" + strings.Repeat("b", 64), Command: []string{"/app/fusion-harness", "workflow"}},
			Network:     sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll},
			Readiness:   sandbox.Readiness{HTTPPath: "/automation/healthz", Port: 8081, Timeout: time.Minute},
			AccessPorts: []sandbox.AccessPort{{Name: "worker", Port: 8081, Exposure: sandbox.AccessInternal}},
		},
		RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap},
	}
}

// TestCreateAgentRunSandbox 检查 agent-run Sandbox：没有仓库克隆，只有 Worker 端口，
// 带 Run 标签，只允许控制面访问 Worker，并创建 ClusterIP Service。
func TestCreateAgentRunSandbox(t *testing.T) {
	bodies := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		writer.Header().Set("Content-Type", "application/json")
		if request.Method == http.MethodGet {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		bodies[request.URL.Path] = body
		_, _ = writer.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	handle, err := newAdapter(t, server.URL).Create(t.Context(), agentRunSpec())
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if handle.Properties["accessService"] != "true" || handle.Properties["sandbox"] != "fusion-task-"+agentRunID+"-2" {
		t.Fatalf("handle = %#v", handle)
	}
	var cr map[string]any
	if err := json.Unmarshal(bodies["/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes"], &cr); err != nil {
		t.Fatal(err)
	}
	labels := cr["metadata"].(map[string]any)["labels"].(map[string]any)
	if labels["fusion.io/run-id"] != agentRunID || labels["fusion.io/sandbox-incarnation"] != "2" || labels["fusion.io/sandbox-purpose"] != "agent-run" || labels["fusion.io/workspace-id"] != "ws-1" {
		t.Fatalf("labels = %#v", labels)
	}
	podSpec := cr["spec"].(map[string]any)["podTemplate"].(map[string]any)["spec"].(map[string]any)
	if len(podSpec["initContainers"].([]any)) != 0 || podSpec["enableServiceLinks"] != false || podSpec["automountServiceAccountToken"] != false {
		t.Fatalf("pod spec = %#v", podSpec)
	}
	runner := podSpec["containers"].([]any)[0].(map[string]any)
	ports := runner["ports"].([]any)
	if len(ports) != 1 || ports[0].(map[string]any)["name"] != "worker" {
		t.Fatalf("ports = %#v", ports)
	}
	if runner["readinessProbe"].(map[string]any)["httpGet"].(map[string]any)["path"] != "/automation/healthz" {
		t.Fatalf("readiness = %#v", runner["readinessProbe"])
	}
	policy := string(bodies["/apis/networking.k8s.io/v1/namespaces/fusion/networkpolicies"])
	if strings.Contains(policy, "fusion-sandbox-gateway") || !strings.Contains(policy, "fusion-control-plane") {
		t.Fatalf("NetworkPolicy = %s", policy)
	}
	if bodies["/api/v1/namespaces/fusion/services"] == nil {
		t.Fatal("access Service was not created")
	}
}

func TestListMarksAgentRunSandboxes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"items":[{"metadata":{"name":"fusion-task-run-2","labels":{"fusion.io/task-id":"run-2","fusion.io/installation-id":"fusion-local","fusion.io/sandbox-purpose":"agent-run","fusion.io/run-id":"` + agentRunID + `","fusion.io/sandbox-incarnation":"2","fusion.io/workspace-id":"ws-1"}}},{"metadata":{"name":"fusion-task-other","labels":{"fusion.io/task-id":"other","fusion.io/installation-id":"fusion-local"}}}]}`))
	}))
	t.Cleanup(server.Close)
	handles, err := newAdapter(t, server.URL).List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(handles) != 2 || handles[0].Properties[AgentRunIDProperty] != agentRunID || handles[0].Properties[AgentRunIncarnationProperty] != "2" || handles[0].Properties["accessService"] != "true" || handles[0].WorkspaceID != "ws-1" {
		t.Fatalf("agent-run handle = %#v", handles[0])
	}
	if handles[1].Properties[AgentRunIDProperty] != "" || handles[1].Properties["accessService"] != "" {
		t.Fatalf("task handle = %#v", handles[1])
	}
}
