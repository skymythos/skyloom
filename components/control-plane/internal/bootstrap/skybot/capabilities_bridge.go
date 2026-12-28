package skybot

import (
	"context"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotcapabilities"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type capabilitiesBridge struct {
	service *skybotcapabilities.Service
}

// NewCapabilitiesBridge adapts skybotcapabilities.Service to workspaceagent.InstalledCapabilitiesResolver.
func NewCapabilitiesBridge(service *skybotcapabilities.Service) workspaceagent.InstalledCapabilitiesResolver {
	if service == nil {
		return nil
	}
	return capabilitiesBridge{service: service}
}

func (b capabilitiesBridge) ResolveActiveCapabilities(ctx context.Context, principal identity.Principal, workspaceID, useID string) (workspaceagent.InstalledCapabilitySnapshot, error) {
	res, err := b.service.ResolveActiveForRuntime(ctx, principal, workspaceID, useID)
	if err != nil {
		return workspaceagent.InstalledCapabilitySnapshot{}, err
	}
	return toWorkspaceInstalledSnapshot(res), nil
}

func (b capabilitiesBridge) EnsureRuntimeCapabilities(ctx context.Context, principal identity.Principal, workspaceID, useID string) (workspaceagent.InstalledCapabilitySnapshot, error) {
	res, err := b.service.EnsureSandboxReconciled(ctx, principal, workspaceID, useID)
	if err != nil {
		return workspaceagent.InstalledCapabilitySnapshot{}, err
	}
	return toWorkspaceInstalledSnapshot(res), nil
}

func toWorkspaceInstalledSnapshot(res skybotcapabilities.RuntimeResolution) workspaceagent.InstalledCapabilitySnapshot {
	skills := make([]workspaceagent.SkillReference, 0, len(res.SkillBundles))
	for _, bundle := range res.SkillBundles {
		skills = append(skills, workspaceagent.SkillReference{
			CapabilityID:   bundle.ID,
			ReleaseVersion: bundle.Version,
			Name:           bundle.Name,
			Content:        bundle.Description,
			Digest:         bundle.Digest,
			Files:          toInstructionFiles(bundle.Files),
		})
	}
	skipped := make([]workspaceagent.SkippedInstalledMCP, 0, len(res.SkippedMCPs))
	for _, item := range res.SkippedMCPs {
		skipped = append(skipped, workspaceagent.SkippedInstalledMCP{
			ID:     item.ID,
			Name:   item.Name,
			Status: item.Status,
			Reason: item.Reason,
		})
	}
	return workspaceagent.InstalledCapabilitySnapshot{
		MCPServers:  res.MCPServers,
		MCPBindings: res.MCPBindings,
		Skills:      skills,
		SkippedMCPs: skipped,
	}
}

func toInstructionFiles(files []skillbundle.File) []api.InstructionFile {
	if len(files) == 0 {
		return nil
	}
	out := make([]api.InstructionFile, 0, len(files))
	for _, f := range files {
		out = append(out, api.InstructionFile{
			Path:       f.Path,
			Content:    append([]byte(nil), f.Content...),
			Executable: f.Mode&0o111 != 0,
		})
	}
	return out
}
