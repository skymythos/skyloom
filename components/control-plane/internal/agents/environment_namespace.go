package agentsservice

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// environmentNamespaceValidator 由正式环境服务实现；旧适配器沿原有准入合同。
type environmentNamespaceValidator interface {
	ValidateMCPNamespace(context.Context, iam.Principal, string, []automation.CapabilityRef) error
}

// checkEnvironmentNamespaces 聚合使用同一环境的实际能力，不把可用清单全部启用。
func (s *Service) checkEnvironmentNamespaces(ctx context.Context, p iam.Principal, workspaceID, environmentID string, nodes []automation.Node) error {
	validator, ok := s.Environments.(environmentNamespaceValidator)
	if !ok {
		return nil
	}
	selected, err := selectedEnvironmentCapabilities(nodes)
	if err != nil {
		return err
	}
	err = validator.ValidateMCPNamespace(ctx, p, workspaceID, selected)
	if err == nil {
		return nil
	}
	if conflict, ok := errors.AsType[*api.EnvironmentKeyConflict](err); ok {
		return refuse(CodeEnvironmentMCPNamespace, "", conflict.Error())
	}
	return environmentFailure(err, environmentID)
}

func selectedEnvironmentCapabilities(nodes []automation.Node) ([]automation.CapabilityRef, error) {
	selected := []automation.CapabilityRef{}
	seen := map[string]bool{}
	for _, node := range nodes {
		for _, raw := range node.Capabilities {
			if seen[raw] {
				continue
			}
			seen[raw] = true
			ref, err := automation.ParseCapabilityRef(raw)
			if err != nil {
				return nil, refuse(CodeCapabilityUnresolved, node.ID, raw)
			}
			if ref.Kind == automation.CapabilityMCP || ref.Kind == automation.CapabilitySkill {
				selected = append(selected, ref)
			}
		}
	}
	return selected, nil
}
