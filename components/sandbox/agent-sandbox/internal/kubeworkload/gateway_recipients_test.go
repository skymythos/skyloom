package kubeworkload_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
)

func TestGatewayLoweringKeepsOriginAndLeaseInItsSidecar(t *testing.T) {
	const gatewayLease = "FUSION_ARTIFACT_MCP_0123456789ABCDEF"
	endpoint := "http://mcp-gateway.fusion.svc:8080/mcp/" + strings.Repeat("a", 64)
	task := kubeworkload.Task{
		ID: "task-gateway", RepositoryURL: "https://github.com/example/repository.git", BaseBranch: "main",
		SecretData: map[string]string{"gateway": "gateway-lease-value", "upstream": "upstream-credential-value"},
		CapabilityLock: kubeworkload.CapabilityLock{Version: "fusion.io/v1alpha1", RemoteMCP: []kubeworkload.RemoteMCPLock{
			{MCPGateway: true, ID: "marketplace-tools", ServerName: "tickets", Version: "1.0.0", URL: endpoint, Transport: "streamable-http", ProxyPort: 18100, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, CredentialHeaders: map[string]string{"Authorization": gatewayLease}},
			{ID: "ordinary-tools", ServerName: "ordinary", Version: "1.0.0", URL: endpoint, Transport: "streamable-http", ProxyPort: 18101, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, CredentialHeaders: map[string]string{"X-Upstream-Key": "UPSTREAM_TOKEN"}, EgressProxyURL: "http://control-plane.fusion.svc:8082", EgressProxyTaskID: "task-gateway", EgressProxyTokenEnv: "EGRESS_TOKEN"},
		}},
		MCPSecretEnv: map[string][]kubeworkload.SecretEnvVar{
			"marketplace-tools": {{Name: gatewayLease, SecretKey: "gateway"}},
			"ordinary-tools":    {{Name: "UPSTREAM_TOKEN", SecretKey: "upstream"}},
		},
	}
	pod := kubeworkload.PodTemplate(map[string]string{}, task, "runner:latest", "fusion-runner", 8081, 8082, "task-secret")
	body, err := json.Marshal(pod)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "gateway-lease-value") || strings.Contains(string(body), "upstream-credential-value") {
		t.Fatal("Pod leaked credential values")
	}
	containers := pod["spec"].(map[string]any)["containers"].([]any)
	if len(containers) != 3 {
		t.Fatal("wrong number of sidecars", len(containers))
	}
	runner, gateway, ordinary := containers[0].(map[string]any), containers[1].(map[string]any), containers[2].(map[string]any)
	if hasEnv(runner, gatewayLease) || hasEnv(runner, "UPSTREAM_TOKEN") || hasEnv(runner, "FUSION_MCP_PROXY_GATEWAY_ORIGIN") {
		t.Fatal("Agent received sidecar authority")
	}
	if !hasEnv(gateway, gatewayLease) || hasEnv(gateway, "UPSTREAM_TOKEN") {
		t.Fatal("Gateway lease recipient changed")
	}
	if hasEnv(ordinary, gatewayLease) || !hasEnv(ordinary, "UPSTREAM_TOKEN") || hasEnv(ordinary, "FUSION_MCP_PROXY_GATEWAY_ORIGIN") {
		t.Fatal("ordinary source gained Gateway authority")
	}
	if got := plainEnvironmentValue(gateway, "FUSION_MCP_PROXY_GATEWAY_ORIGIN"); got != "http://mcp-gateway.fusion.svc:8080" {
		t.Fatal("Gateway origin lost service port", got)
	}
	if got := plainEnvironmentValue(gateway, "FUSION_MCP_PROXY_UPSTREAM"); got != endpoint {
		t.Fatal("Gateway binding endpoint changed", got)
	}
	if got := plainEnvironmentValue(gateway, "FUSION_MCP_PROXY_CREDENTIAL_HEADERS"); got != `{"Authorization":"`+gatewayLease+`"}` {
		t.Fatal("Gateway injected upstream header mapping", got)
	}
	if got := plainEnvironmentValue(gateway, "FUSION_MCP_PROXY_EGRESS_URL"); got != "" {
		t.Fatal("Gateway retained external CONNECT proxy", got)
	}
	if gateway["startupProbe"].(map[string]any)["exec"] == nil || gateway["readinessProbe"].(map[string]any)["exec"] == nil {
		t.Fatal("Gateway sidecar must probe via its loopback listener")
	}
}

func plainEnvironmentValue(container map[string]any, name string) string {
	for _, raw := range container["env"].([]any) {
		value := raw.(map[string]any)
		if value["name"] == name {
			text, _ := value["value"].(string)
			return text
		}
	}
	return ""
}
