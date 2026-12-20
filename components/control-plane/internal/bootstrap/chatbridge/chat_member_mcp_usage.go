package chatbridge

import (
	"context"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type ChatMemberMCPUsageAuthorizer struct {
	Assets   appenv.CapabilityCatalog
	Registry interface {
		List(context.Context, iam.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
	}
}

func (a ChatMemberMCPUsageAuthorizer) AuthorizeMemberMCPUsage(ctx context.Context, principal iam.Principal, workspace, id, version string) (string, error) {
	if !principal.CanAccessWorkspace(workspace) || principal.SubjectID == "" {
		return "", workspaceagent.ErrForbidden
	}
	if strings.Contains(id, "/") {
		return a.authorizeLegacy(ctx, principal, workspace, id, version)
	}
	if a.Assets == nil {
		return "", workspaceagent.ErrCapabilityUnavailable
	}
	resolved, err := a.Assets.ResolveCapability(ctx, principal, workspace, automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: id, Version: version})
	if err != nil {
		return "", err
	}
	return resolved.Name, nil
}

func (a ChatMemberMCPUsageAuthorizer) authorizeLegacy(ctx context.Context, principal iam.Principal, workspace, id, version string) (string, error) {
	if a.Registry == nil {
		return "", workspaceagent.ErrCapabilityUnavailable
	}
	capabilities, err := a.Registry.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspace, Kind: capabilityregistry.KindMCP, IncludeDeprecated: true})
	if err != nil {
		return "", err
	}
	for _, capability := range capabilities {
		if capability.Deleted || capability.Kind != capabilityregistry.KindMCP || LegacyMemberMCPID(capability) != id {
			continue
		}
		for _, release := range capability.Releases {
			if release.Version == version && release.YankedAt == nil {
				return capability.Name, nil
			}
		}
	}
	return "", workspaceagent.ErrCapabilityUnavailable
}

func LegacyMemberMCPID(capability capabilityregistry.Capability) string {
	switch capability.Scope {
	case capabilityregistry.ScopePublic:
		return "public/" + capability.Name
	case capabilityregistry.ScopeWorkspace:
		return "workspace/" + capability.WorkspaceID + "/" + capability.Name
	default:
		return ""
	}
}
