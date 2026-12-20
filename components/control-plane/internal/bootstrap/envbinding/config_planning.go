package envbinding

import (
	"context"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// ConfiguredPlanningReferences returns only authorized, exact skill and MCP references
// for the planner without exposing rendered configuration.
func ConfiguredPlanningReferences(ctx context.Context, p identity.Principal, workspace string, selection *artifactruntime.Selection, authorizer environmentconfig.Authorizer) ([]string, []string, error) {
	if !validPlanningSelection(selection) {
		return nil, nil, environmentconfig.ErrInvalid
	}
	var skills, mcps []string
	for _, binding := range selection.Artifacts {
		refName, ok := parsePlanningBindingRef(binding)
		if !ok {
			return nil, nil, environmentconfig.ErrInvalid
		}
		if err := authorizer.AuthorizeArtifact(ctx, p, environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactKind(binding.Kind), ID: binding.ID, Version: binding.Version, WorkspaceID: workspace}, environmentconfig.ActionUse); err != nil {
			return nil, nil, err
		}
		if binding.Kind == "skill" {
			skills = append(skills, refName)
		} else {
			mcps = append(mcps, refName)
		}
	}
	return uniqueStrings(skills), uniqueStrings(mcps), nil
}

func validPlanningSelection(selection *artifactruntime.Selection) bool {
	return selection != nil && selection.EnvironmentID != "" && len(selection.Artifacts) > 0 && len(selection.Artifacts) <= 32
}

func parsePlanningBindingRef(binding artifactruntime.Binding) (string, bool) {
	if (binding.Kind != "skill" && binding.Kind != "mcp") || binding.Version == "" || binding.TemplateVersion == "" {
		return "", false
	}
	parts := strings.Split(binding.ID, ":")
	if len(parts) != 4 || parts[3] == "" || parts[2] != binding.Kind {
		return "", false
	}
	return parts[3] + "@" + binding.Version, true
}

func uniqueStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}
