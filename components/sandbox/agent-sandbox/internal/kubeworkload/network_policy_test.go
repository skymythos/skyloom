package kubeworkload

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestNetworkPolicyAllowsOnlyGatewayRunnerIngress(t *testing.T) {
	object := NetworkPolicyObject("sandbox-a", TaskLabels(nil, "sandbox-a", "fusion-local"), sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll})
	spec := object["spec"].(map[string]any)
	ingress := spec["ingress"].([]any)
	if len(ingress) != 1 {
		t.Fatalf("ingress = %#v; want one Sandbox Gateway rule", ingress)
	}
	rule := ingress[0].(map[string]any)
	from := rule["from"].([]any)[0].(map[string]any)["podSelector"].(map[string]any)["matchLabels"].(map[string]string)
	if from["app.kubernetes.io/name"] != "fusion-sandbox-gateway" {
		t.Fatalf("ingress source = %#v", from)
	}
	ports := rule["ports"].([]any)
	if len(ports) != 2 || ports[0].(map[string]any)["port"] != 8081 || ports[1].(map[string]any)["port"] != 8082 {
		t.Fatalf("Gateway ingress ports = %#v", ports)
	}
	egress := spec["egress"].([]any)
	if len(egress) != 1 || len(egress[0].(map[string]any)) != 0 {
		t.Fatalf("egress = %#v; want one unrestricted direct-egress rule", egress)
	}
}

func TestLegacyNetworkIntentDoesNotSilentlyBecomeAllowAll(t *testing.T) {
	object := NetworkPolicyObject("sandbox-a", TaskLabels(nil, "sandbox-a", "fusion-local"), sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowList, AllowedHosts: []string{"github.com:443"}})
	for _, rule := range object["spec"].(map[string]any)["egress"].([]any) {
		if len(rule.(map[string]any)) == 0 {
			t.Fatal("allow-list intent silently became unrestricted")
		}
	}
}
