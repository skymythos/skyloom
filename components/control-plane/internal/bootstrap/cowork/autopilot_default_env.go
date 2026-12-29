package cowork

import (
	"context"
	"fmt"
	"strings"

	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func buildAutopilotSkillEnvironmentResolver(
	env *environmentconfig.Service,
	assets *assetlibrary.Service,
) func(context.Context, iam.Principal, string, string, []automation.Capability) (map[string]string, []managed.VaultSecretBinding, error) {
	sysPrincipal := iam.Principal{SubjectID: "system:autopilot-env", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin}
	return func(ctx context.Context, p iam.Principal, workspaceID, environmentID string, skills []automation.Capability) (map[string]string, []managed.VaultSecretBinding, error) {
		requiredKeys := collectRequiredSkillSecrets(ctx, assets, p, workspaceID, skills)
		if len(requiredKeys) == 0 {
			return nil, nil, nil
		}
		resolverPrincipal := p
		if !resolverPrincipal.CanOperatePlatform() && !resolverPrincipal.CanWriteWorkspace(workspaceID) {
			resolverPrincipal = sysPrincipal
		}
		plain, vaults, missing, err := env.ResolveEnvironmentValuesWithVault(ctx, resolverPrincipal, environmentID, requiredKeys)
		if err != nil {
			return nil, nil, err
		}
		if len(missing) > 0 {
			return nil, nil, fmt.Errorf("%w: %s", artifactruntime.ErrCredentialsRequired, strings.Join(missing, ","))
		}
		return plain, toManagedVaultBindings(vaults), nil
	}
}

func collectRequiredSkillSecrets(ctx context.Context, assets *assetlibrary.Service, p iam.Principal, workspaceID string, skills []automation.Capability) []string {
	var requiredKeys []string
	seen := map[string]bool{}
	for _, sk := range skills {
		ref, err := automation.ParseCapabilityRef(sk.Ref)
		if err != nil || ref.Kind != automation.CapabilitySkill {
			continue
		}
		bundle, err := assets.GetInstallableSkillBundle(ctx, p, capabilityregistry.ReleaseBundleRequest{
			WorkspaceID:  workspaceID,
			CapabilityID: ref.AssetID,
			Version:      ref.Version,
		})
		if err != nil {
			continue
		}
		for _, k := range extractBundleRequiredSecrets(bundle.Files) {
			if !seen[k] {
				seen[k] = true
				requiredKeys = append(requiredKeys, k)
			}
		}
	}
	return requiredKeys
}

func extractBundleRequiredSecrets(files []skillbundle.File) []string {
	for _, f := range files {
		if f.Path != "SKILL.md" {
			continue
		}
		keys, err := skillbundle.ExtractRequiredSecrets(f.Content)
		if err != nil {
			return nil
		}
		return keys
	}
	return nil
}

func toManagedVaultBindings(vaults []environmentconfig.VaultBinding) []managed.VaultSecretBinding {
	if len(vaults) == 0 {
		return nil
	}
	out := make([]managed.VaultSecretBinding, 0, len(vaults))
	for _, vb := range vaults {
		out = append(out, managed.VaultSecretBinding{
			EnvName:      vb.Key,
			EntryID:      vb.EntryID,
			OrgID:        vb.Scope.OrgID,
			WorkspaceID:  vb.Scope.WorkspaceID,
			OwnerID:      vb.Scope.OwnerID,
			Purpose:      vb.Scope.Purpose,
			AllowedHosts: append([]string(nil), vb.AllowedHosts...),
		})
	}
	return out
}

func AutopilotDefaultEnvironmentEnsurer(envSvc *environmentconfig.Service, runtimeSvc *sandboxsettings.Service) func(context.Context, iam.Principal, string) (string, error) {
	if envSvc == nil {
		return nil
	}
	sysPrincipal := iam.Principal{SubjectID: "system:autopilot", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin}
	return func(ctx context.Context, p iam.Principal, workspaceID string) (string, error) {
		ws := strings.TrimSpace(workspaceID)
		if ws == "" {
			return "", autopilotservice.ErrInvalid
		}
		if existingID := findExistingWorkspaceEnvironment(ctx, envSvc, p, sysPrincipal, ws); existingID != "" {
			return existingID, nil
		}
		imageID := pickDefaultAgentsRuntimeImageID(ctx, runtimeSvc)
		return createDefaultWorkspaceEnvironment(ctx, envSvc, p, sysPrincipal, ws, imageID)
	}
}

func findExistingWorkspaceEnvironment(ctx context.Context, envSvc *environmentconfig.Service, p, sys iam.Principal, ws string) string {
	envs, err := envSvc.ListEnvironments(ctx, p, ws)
	if err != nil {
		envs, err = envSvc.ListEnvironments(ctx, sys, ws)
	}
	if err != nil {
		return ""
	}
	for _, e := range envs {
		if e.WorkspaceID == ws && e.OwnerUserID == "" {
			return e.ID
		}
	}
	return ""
}

func pickDefaultAgentsRuntimeImageID(ctx context.Context, runtimeSvc *sandboxsettings.Service) string {
	if runtimeSvc == nil {
		return ""
	}
	cat, err := runtimeSvc.ResolveCatalog(ctx)
	if err != nil {
		return ""
	}
	for _, img := range cat.Images {
		if img.Enabled && strings.Contains(strings.Join(img.Uses, ","), "agents") {
			return img.ID
		}
	}
	return ""
}

func createDefaultWorkspaceEnvironment(ctx context.Context, envSvc *environmentconfig.Service, p, sys iam.Principal, ws, imageID string) (string, error) {
	req := environmentconfig.SaveEnvironmentRequest{
		Environment: environmentconfig.Environment{
			WorkspaceID:    ws,
			Name:           "默认托管环境",
			Description:    "托管代理默认共享运行环境",
			RuntimeImageID: imageID,
		},
	}
	creator := p
	if !creator.CanOperatePlatform() && !creator.CanWriteWorkspace(ws) {
		creator = sys
	}
	created, err := envSvc.SaveEnvironment(ctx, creator, req)
	if err != nil {
		created, err = envSvc.SaveEnvironment(ctx, sys, req)
	}
	if err != nil {
		return "", err
	}
	return created.ID, nil
}
