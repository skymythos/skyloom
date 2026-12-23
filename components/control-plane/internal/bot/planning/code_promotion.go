package flowplanner

import (
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func validateCodePromotionOrder(nodes []flowspec.WorkNode) error {
	dependencies := make(map[string][]string, len(nodes))
	var writers []string
	for _, node := range nodes {
		dependencies[node.ID] = node.DependsOn
		if node.PromoteChanges {
			writers = append(writers, node.ID)
		}
	}
	return executionmanifest.ValidateCodePromotionOrder(dependencies, writers)
}
