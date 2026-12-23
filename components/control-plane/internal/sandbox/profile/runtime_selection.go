package environmentconfig

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// authorizeRuntimeSelection 仅校验实际选中的能力，不自动启用环境的完整清单。
func (s *Service) authorizeRuntimeSelection(ctx context.Context, p iam.Principal, workspace string, selection *artifactruntime.Selection) error {
	env, err := s.GetEnvironment(ctx, p, selection.EnvironmentID)
	if err != nil {
		return err
	}

	if env.WorkspaceID != "" && env.WorkspaceID != workspace {
		return ErrForbidden
	}
	selected := []automation.CapabilityRef{}
	for _, item := range selection.Artifacts {
		if item.Kind == "mcp" || item.Kind == "skill" {
			selected = append(selected, automation.CapabilityRef{Kind: item.Kind, AssetID: item.ID, Version: item.Version})
		}
	}
	if err := CheckEnvironmentCapabilities(env, selected); err != nil {
		return err
	}
	return s.ValidateMCPNamespace(ctx, p, workspace, selected)
}

// CheckEnvironmentCapabilities 校验实际选择的精确版本，不自动启用环境中的其他能力。
// 个人环境继续按连接授权；旧未配置清单的环境保留升级前行为，显式空清单拒绝所有能力。
func CheckEnvironmentCapabilities(env Environment, selected []automation.CapabilityRef) error {
	if len(selected) == 0 || !environmentHasCapabilityList(env) {
		return nil
	}
	allowed := allowedCapabilityRefs(env.Capabilities)
	for _, ref := range selected {
		if !isExecutionCapability(ref.Kind) || allowed[ref.String()] {
			continue
		}
		return ErrForbidden
	}
	return nil
}

func allowedCapabilityRefs(capabilities []Capability) map[string]bool {
	allowed := make(map[string]bool, len(capabilities))
	for _, item := range capabilities {
		if ref, err := automation.ParseCapabilityRef(item.Ref); err == nil {
			allowed[ref.String()] = true
		}
	}
	return allowed
}

func environmentHasCapabilityList(env Environment) bool {
	return env.OwnerUserID == "" && env.WorkspaceID != "" && (env.CapabilitiesConfigured || len(env.Capabilities) > 0)
}
func isExecutionCapability(kind string) bool { return kind == "mcp" || kind == "skill" }
