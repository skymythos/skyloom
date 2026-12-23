package platformconfighttp

import llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"

type gatewayModelIssuesData struct {
	Issues []llmgateway.ModelActivationIssue `json:"issues"`
}
