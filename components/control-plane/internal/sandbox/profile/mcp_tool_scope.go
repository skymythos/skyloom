package environmentconfig

import (
	"fmt"
	"slices"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
)

type mcpToolScope struct {
	allowed    []string
	denied     []string
	restricted bool
	managed    *api.ManagedToolScope
}

func automaticMCPToolScope(allowed []string, overrides map[string]string, baseline assetlibrary.MCPAssetPolicy) mcpToolScope {
	if !baseline.Enabled {
		return mcpToolScope{allowed: []string{}, restricted: true}
	}
	policy := func(name string) string {
		base, ok := baseline.ToolPolicies[name]
		if !ok {
			base = baseline.DefaultPolicy
		}
		return mcpassetpolicy.Restrict(string(base), overrides[name])
	}
	if allowed != nil {
		effective := slices.Clone(allowed)
		effective = slices.DeleteFunc(effective, func(name string) bool {
			return policy(name) != "allow"
		})
		return mcpToolScope{allowed: effective, restricted: true}
	}
	defaultAllowed := mcpassetpolicy.Restrict(string(baseline.DefaultPolicy), "") == "allow"
	if !defaultAllowed {
		effective := make([]string, 0)
		for tool := range baseline.ToolPolicies {
			if policy(tool) == "allow" {
				effective = append(effective, tool)
			}
		}
		slices.Sort(effective)
		return mcpToolScope{allowed: effective, restricted: true}
	}
	denied := deniedMCPTools(baseline.ToolPolicies, overrides, policy)
	return mcpToolScope{denied: denied, restricted: len(denied) != 0}
}

func deniedMCPTools(baseline map[string]assetlibrary.MCPToolExecutionPolicy, overrides map[string]string, policy func(string) string) []string {
	var denied []string
	for tool := range baseline {
		if policy(tool) != "allow" {
			denied = append(denied, tool)
		}
	}
	for tool := range overrides {
		if _, hasBaseline := baseline[tool]; !hasBaseline && policy(tool) != "allow" {
			denied = append(denied, tool)
		}
	}
	slices.Sort(denied)
	return denied
}

func (scope mcpToolScope) checkEnforcement(workspaceID, assetID, name string, local, hasGateway bool) error {
	if managed := scope.managed; managed != nil {
		managed.ServerName = name
		if managed.WorkspaceID != workspaceID || !managed.Valid() {
			return ErrInvalid
		}
		if !local || managed.DefaultPolicy != "allow" || len(managed.ToolPolicies) > 0 {
			scope.restricted = true
		}
	}
	if scope.restricted && (local || !hasGateway) {
		return fmt.Errorf("%w: MCP %s requires Gateway enforcement for its tool scope", ErrUnavailable, assetID)
	}
	return nil
}
