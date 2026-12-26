package kubeworkload

import (
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type kubeObj = map[string]any

var nonPublicIPv4CIDRs = []string{
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"169.254.169.254/32",
	"169.254.170.2/32",
	"172.16.0.0/12",
	"192.168.0.0/16",
}

func NetworkPolicyObject(name string, labels map[string]string, intent sandbox.NetworkIntent, accessPorts ...sandbox.AccessPort) map[string]any {
	egress := baseSandboxEgressRules()
	if intent.EgressPolicy == sandbox.EgressAllowAll {
		egress = append(egress, kubeObj{
			"to": []any{
				kubeObj{
					"ipBlock": kubeObj{
						"cidr":   "0.0.0.0/0",
						"except": append([]string(nil), nonPublicIPv4CIDRs...),
					},
				},
			},
		})
	}
	ingress := gatewayIngress(labels)
	for _, access := range accessPorts {
		entry := kubeObj{"ports": []any{kubeObj{"protocol": "TCP", "port": access.Port}}}
		if access.Exposure == sandbox.AccessInternal {
			entry["from"] = []any{kubeObj{"podSelector": kubeObj{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-control-plane"}}}}
		}
		ingress = append(ingress, entry)
	}
	return kubeObj{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   kubeObj{"name": name, "labels": labels},
		"spec": kubeObj{
			"podSelector": kubeObj{"matchLabels": map[string]string{taskIDLabel: labels[taskIDLabel], installationIDLabel: labels[installationIDLabel]}},
			"policyTypes": []string{"Ingress", "Egress"},
			"ingress":     ingress,
			"egress":      egress,
		},
	}
}

func baseSandboxEgressRules() []any {
	return []any{
		kubeObj{
			"to":    []any{kubeObj{"namespaceSelector": kubeObj{"matchLabels": map[string]string{"kubernetes.io/metadata.name": "kube-system"}}}},
			"ports": []any{kubeObj{"protocol": "UDP", "port": 53}, kubeObj{"protocol": "TCP", "port": 53}},
		},
		kubeObj{
			"to":    []any{kubeObj{"podSelector": kubeObj{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-control-plane"}}}},
			"ports": []any{kubeObj{"protocol": "TCP", "port": 8080}, kubeObj{"protocol": "TCP", "port": 8082}, kubeObj{"protocol": "TCP", "port": 8085}},
		},
		kubeObj{
			"to":    []any{kubeObj{"podSelector": kubeObj{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-otel-collector"}}}},
			"ports": []any{kubeObj{"protocol": "TCP", "port": 4318}},
		},
		kubeObj{
			"to":    []any{kubeObj{"podSelector": kubeObj{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-mcp-gateway"}}}},
			"ports": []any{kubeObj{"protocol": "TCP", "port": 8093}},
		},
		kubeObj{
			"to":    []any{kubeObj{"podSelector": kubeObj{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-gateway-egress"}}}},
			"ports": []any{kubeObj{"protocol": "TCP", "port": 8090}},
		},
	}
}
