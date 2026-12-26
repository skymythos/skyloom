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
	foundPublicIPBlock := false
	for _, rawRule := range egress {
		ruleMap := rawRule.(map[string]any)
		if len(ruleMap) == 0 {
			t.Fatalf("egress contains unrestricted allow-all rule: %#v", egress)
		}
		toList, ok := ruleMap["to"].([]any)
		if !ok {
			continue
		}
		for _, target := range toList {
			ipBlock, ok := target.(map[string]any)["ipBlock"].(map[string]any)
			if !ok || ipBlock["cidr"] != "0.0.0.0/0" {
				continue
			}
			foundPublicIPBlock = true
			if len(ipBlock["except"].([]string)) == 0 {
				t.Fatal("public ipBlock must exclude private and metadata CIDRs")
			}
		}
	}
	if !foundPublicIPBlock {
		t.Fatalf("egress = %#v; want restricted public IPv4 ipBlock", egress)
	}
}

func TestNonTaskPurposesExcludeSandboxGatewayIngress(t *testing.T) {
	devLabels := map[string]string{taskIDLabel: "dev-1", installationIDLabel: "fusion-local", "fusion.io/user-id": "user-1"}
	groupLabels := map[string]string{taskIDLabel: "group-1", installationIDLabel: "fusion-local", PurposeLabel: string(sandbox.PurposeGroup)}
	for _, labels := range []map[string]string{devLabels, groupLabels} {
		obj := NetworkPolicyObject("np", labels, sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll})
		ingress := obj["spec"].(map[string]any)["ingress"].([]any)
		if len(ingress) != 0 {
			t.Fatalf("expected no sandbox-gateway ingress for labels=%#v, got %#v", labels, ingress)
		}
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
