package kubeworkload_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
)

func TestPodTemplatePreservesCapabilitySecretRecipients(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	lock := kubeworkload.CapabilityLock{
		Version:           "fusion.io/v1alpha1",
		Skills:            []kubeworkload.SkillBundleLock{{ID: "tidemind/tdd", SkillName: "tdd", Version: "1.0.0", Digest: digest, BlobRef: "skills/tdd/1.0.0", DownloadURL: "http://registry.fusion.svc/blobs/tdd", EntryPoint: "SKILL.md", Required: true}},
		LocalMCP:          []kubeworkload.LocalMCPLock{{ID: "tidemind/jira", ServerName: "jira", Version: "1.0.0", Image: "registry.example/jira@" + digest, Transport: "streamable-http", Port: 18081, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, ConnectorSlots: []string{"jira"}}},
		RemoteMCP:         []kubeworkload.RemoteMCPLock{{ID: "tidemind/git", ServerName: "git", Version: "1.0.0", URL: "https://git.example.com", Transport: "streamable-http", ProxyPort: 18082, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, ConnectorSlots: []string{"git"}, CredentialHeaders: map[string]string{"Authorization": "FUSION_MCP_GIT_AUTH"}, EgressProxyURL: "http://control-plane.fusion.svc:8082", EgressProxyTaskID: "task-42", EgressProxyTokenEnv: "FUSION_MCP_EGRESS_TOKEN"}},
		ConnectorBindings: []kubeworkload.ConnectorBindingLock{{CapabilityID: "tidemind/jira", Slot: "jira", ConnectorID: "jira-prod", Revision: 1}, {CapabilityID: "tidemind/git", Slot: "git", ConnectorID: "git-prod", Revision: 1}},
		StageProfiles:     []kubeworkload.StageCapabilityProfile{{WorkNodeID: "code", Skills: []string{"tidemind/tdd"}, MCP: []string{"tidemind/jira", "tidemind/git"}}},
	}
	task := kubeworkload.Task{
		ID: "task-42", RepositoryURL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", GitProxyAddress: "control-plane:8082", GitProxyTaskID: "task-42",
		SecretData:     map[string]string{"runner": "runner-value", "download": "download-value", "jira": "jira-value", "git": "git-value", "egress": "egress-value"},
		SecretEnv:      []kubeworkload.SecretEnvVar{{Name: "FUSION_RUNNER_TOKEN", SecretKey: "runner"}},
		CapabilityLock: lock, CapabilityMaterializerImage: "registry.example/fusion@" + digest,
		CapabilityMaterializerSecretEnv: []kubeworkload.SecretEnvVar{{Name: "FUSION_CAPABILITY_DOWNLOAD_TOKEN", SecretKey: "download"}},
		MCPSecretEnv: map[string][]kubeworkload.SecretEnvVar{
			"tidemind/jira": {{Name: "JIRA_TOKEN", SecretKey: "jira"}},
			"tidemind/git":  {{Name: "FUSION_MCP_GIT_AUTH", SecretKey: "git"}, {Name: "FUSION_MCP_EGRESS_TOKEN", SecretKey: "egress"}},
		},
	}
	pod := kubeworkload.PodTemplate(map[string]string{}, task, "runner:latest", "fusion-runner", 8081, 8082, "task-secret")
	podBody, err := json.Marshal(pod)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"runner-value", "download-value", "jira-value", "git-value", "egress-value"} {
		if strings.Contains(string(podBody), secret) {
			t.Fatalf("Pod JSON leaked secret %q: %s", secret, podBody)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal(podBody, &decoded); err != nil {
		t.Fatal(err)
	}
	spec := decoded["spec"].(map[string]any)
	containers := spec["containers"].([]any)
	if len(containers) != 3 {
		t.Fatalf("containers = %#v", containers)
	}
	runner := containers[0].(map[string]any)
	local := containers[1].(map[string]any)
	proxy := containers[2].(map[string]any)
	if hasEnv(runner, "JIRA_TOKEN") || hasEnv(runner, "FUSION_MCP_GIT_AUTH") || !hasEnv(runner, "FUSION_RUNNER_TOKEN") {
		t.Fatalf("runner secret recipients = %#v", runner["env"])
	}
	if local["image"] != "registry.example/jira@"+digest || !hasEnv(local, "JIRA_TOKEN") || hasEnv(local, "FUSION_MCP_GIT_AUTH") {
		t.Fatalf("local MCP = %#v", local)
	}
	if !hasEnv(proxy, "FUSION_MCP_GIT_AUTH") || !hasEnv(proxy, "FUSION_MCP_EGRESS_TOKEN") || hasEnv(proxy, "JIRA_TOKEN") {
		t.Fatalf("remote proxy secret recipients = %#v", proxy["env"])
	}
	if proxy["startupProbe"].(map[string]any)["exec"] == nil {
		t.Fatalf("remote proxy must use a loopback exec probe: %#v", proxy["startupProbe"])
	}
	if !readOnlyCapabilityMount(runner) || !readOnlyCapabilityMount(local) {
		t.Fatalf("capability mounts must be read-only: runner=%#v local=%#v", runner["volumeMounts"], local["volumeMounts"])
	}
	initContainers := spec["initContainers"].([]any)
	if len(initContainers) != 2 || initContainers[1].(map[string]any)["image"] != "registry.example/fusion@"+digest || !hasEnv(initContainers[1].(map[string]any), "FUSION_CAPABILITY_DOWNLOAD_TOKEN") {
		t.Fatalf("materializer init = %#v", initContainers)
	}
}

func hasEnv(container map[string]any, name string) bool {
	values, _ := container["env"].([]any)
	for _, raw := range values {
		if raw.(map[string]any)["name"] == name {
			return true
		}
	}
	return false
}

func readOnlyCapabilityMount(container map[string]any) bool {
	values, _ := container["volumeMounts"].([]any)
	for _, raw := range values {
		mount := raw.(map[string]any)
		if mount["name"] == "capabilities" {
			return mount["readOnly"] == true
		}
	}
	return false
}
