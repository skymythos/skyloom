package application

import (
	"context"
	"encoding/json"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"reflect"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	integrations "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/google/uuid"
)

type managedRoleAssetDependencies struct {
	catalog        appenv.CapabilityCatalog
	configurations installationRuntimeResolver
}

type managedResolvedProvisioner interface {
	PrepareResolved(string, string, capabilityprovisioner.Result, []capabilityprovisioner.ResolvedAsset) (capabilityprovisioner.Result, error)
}

func (v managedRoleCapabilities) validateManagedAssetReferences(ctx context.Context, p identity.Principal, workspaceID string, refs []assetlibrary.ManagedCapabilityReference, rejectDeprecated bool) error {
	if v.assets == nil {
		return rejectAssetReferencesWithoutCatalog(refs)
	}
	seenAssets, seenSkillNames, legacySkillNames := map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	for _, ref := range refs {
		if ref.AssetID == "" {
			recordLegacySkillName(ref, legacySkillNames)
			continue
		}
		if err := v.validateOneManagedAssetReference(ctx, p, workspaceID, ref, seenAssets, seenSkillNames, rejectDeprecated); err != nil {
			return err
		}
	}
	return rejectLegacyAssetSkillNameClash(legacySkillNames, seenSkillNames)
}

func rejectAssetReferencesWithoutCatalog(refs []assetlibrary.ManagedCapabilityReference) error {
	for _, ref := range refs {
		if ref.AssetID != "" {
			return assetlibrary.ErrInvalid
		}
	}
	return nil
}

func recordLegacySkillName(ref assetlibrary.ManagedCapabilityReference, legacySkillNames map[string]struct{}) {
	if ref.Kind == "skill" {
		legacySkillNames[ref.Name] = struct{}{}
	}
}

func (v managedRoleCapabilities) validateOneManagedAssetReference(ctx context.Context, p identity.Principal, workspaceID string, ref assetlibrary.ManagedCapabilityReference, seenAssets, seenSkillNames map[string]struct{}, rejectDeprecated bool) error {
	if _, duplicate := seenAssets[ref.AssetID]; duplicate {
		return assetlibrary.ErrInvalid
	}
	seenAssets[ref.AssetID] = struct{}{}
	resolved, err := v.resolveAssetReference(ctx, p, workspaceID, ref)
	if err != nil {
		return err
	}
	if rejectDeprecated && resolved.Deprecated {
		return assetlibrary.ErrInvalid
	}
	if ref.Kind != "skill" {
		return nil
	}
	if _, duplicate := seenSkillNames[ref.Name]; duplicate {
		return assetlibrary.ErrInvalid
	}
	seenSkillNames[ref.Name] = struct{}{}
	return nil
}

func rejectLegacyAssetSkillNameClash(legacySkillNames, assetSkillNames map[string]struct{}) error {
	for name := range legacySkillNames {
		if _, clash := assetSkillNames[name]; clash {
			return assetlibrary.ErrInvalid
		}
	}
	return nil
}

func (v managedRoleCapabilities) resolveAssetReference(ctx context.Context, p identity.Principal, workspaceID string, ref assetlibrary.ManagedCapabilityReference) (assetlibrary.ResolvedCapability, error) {
	if v.assets == nil {
		return assetlibrary.ResolvedCapability{}, assetlibrary.ErrInvalid
	}
	if ref.Kind != "skill" && ref.Kind != "mcp" {
		return assetlibrary.ResolvedCapability{}, assetlibrary.ErrInvalid
	}
	if _, err := uuid.Parse(strings.TrimSpace(ref.AssetID)); err != nil {
		return assetlibrary.ResolvedCapability{}, assetlibrary.ErrInvalid
	}
	resolved, err := v.assets.ResolveCapability(ctx, p, workspaceID, automation.CapabilityRef{Kind: ref.Kind, AssetID: ref.AssetID, Version: ref.Version})
	if err != nil {
		return assetlibrary.ResolvedCapability{}, err
	}
	if resolved.Name != ref.Name || strings.TrimPrefix(resolved.Digest, "sha256:") != strings.TrimPrefix(ref.Digest, "sha256:") {
		return assetlibrary.ResolvedCapability{}, assetlibrary.ErrInvalid
	}
	if ref.Kind == "mcp" && resolved.MCP == nil {
		return assetlibrary.ResolvedCapability{}, assetlibrary.ErrInvalid
	}
	return resolved, nil
}

func managedMCPNeedsConnector(remote sandbox.RemoteMCPLock, secrets sandbox.SecretMaterial) bool {
	if len(remote.ConnectorSlots) > 0 {
		return true
	}
	for _, envKey := range remote.CredentialHeaders {
		if secrets == nil || len(secrets[envKey]) == 0 {
			return true
		}
	}
	return false
}

func splitManagedAssetReferences(role *assetlibrary.ManagedRoleSpec) ([]assetlibrary.ManagedCapabilityReference, assetlibrary.ManagedRoleSpec) {
	legacy := *role
	legacy.CapabilityRefs = nil
	assets := []assetlibrary.ManagedCapabilityReference{}
	for _, ref := range role.CapabilityRefs {
		if ref.AssetID == "" {
			legacy.CapabilityRefs = append(legacy.CapabilityRefs, ref)
		} else {
			assets = append(assets, ref)
		}
	}
	return assets, legacy
}

// prepareAssets 使用调用用户的权限和个人参数重新解析，不沿用作者的凭据。
func (p managedRoleCapabilityPreparer) prepareAssets(ctx context.Context, principal identity.Principal, request managedRolePreparationRequest, result capabilityprovisioner.Result, refs []assetlibrary.ManagedCapabilityReference) (capabilityprovisioner.Result, error) {
	provisioner, ok := p.provisioner.(managedResolvedProvisioner)
	if !ok {
		return capabilityprovisioner.Result{}, errInvalidManagedRolePreparation
	}
	validator := managedRoleCapabilities{assets: p.assets.catalog}
	resolved := make([]capabilityprovisioner.ResolvedAsset, 0, len(refs))
	for _, ref := range refs {
		value, err := validator.resolveAssetReference(ctx, principal, request.WorkspaceID, ref)
		if err != nil {
			return capabilityprovisioner.Result{}, err
		}
		asset := capabilityprovisioner.ResolvedAsset{Kind: ref.Kind, ID: ref.AssetID, Name: value.Name, Version: ref.Version, Digest: value.Digest, Required: ref.IsRequired()}
		if ref.Kind == "mcp" {
			remote, err := p.renderAssetMCP(ctx, principal, request, ref, value)
			if err != nil {
				return capabilityprovisioner.Result{}, err
			}
			asset.URL, asset.Headers = remote.URL, remote.Headers
			asset.MCPGateway = remote.MCPGateway
			asset.Stdio, asset.StdioEnv = remote.Stdio, remote.StdioEnv
		}
		resolved = append(resolved, asset)
	}
	return provisioner.PrepareResolved(request.TaskID, managedRoleWorkNodeID, result, resolved)
}

type renderedManagedMCP struct {
	assetlibrary.RemoteMCP
	MCPGateway bool
	Stdio      *sandbox.StdioMCPLock
	StdioEnv   map[string]string
}

func (p managedRoleCapabilityPreparer) renderAssetMCP(ctx context.Context, principal identity.Principal, request managedRolePreparationRequest, ref assetlibrary.ManagedCapabilityReference, resolved assetlibrary.ResolvedCapability) (renderedManagedMCP, error) {
	if p.assets.configurations == nil {
		return renderedManagedMCP{}, errInvalidManagedRolePreparation
	}
	binding := artifactruntime.Binding{Kind: "mcp", ID: ref.AssetID, Version: ref.Version, TemplateVersion: ref.Version, EnforceMCPToolPolicies: true}
	if request.Role != nil {
		binding.MCPToolPolicies = request.Role.MCPToolPolicies[mcpassetpolicy.BindingKey(ref.AssetID, ref.Name, ref.Version)]
	}
	selection := &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{binding}}
	payload, err := p.assets.configurations.ResolveRuntime(ctx, principal, request.WorkspaceID, request.TaskID, selection)
	if err != nil {
		return renderedManagedMCP{}, err
	}
	if len(payload.Configurations) != 1 || !reflect.DeepEqual(payload.Configurations[0].Binding, binding) {
		return renderedManagedMCP{}, errInvalidManagedRolePreparation
	}
	configuration := payload.Configurations[0]
	remote, err := assetlibrary.ParseRemoteMCP(json.RawMessage(configuration.Content))
	if err != nil || resolved.MCP == nil || remote.Name != resolved.MCP.Name {
		return renderedManagedMCP{}, errInvalidManagedRolePreparation
	}
	if resolved.MCP.Source.Type == "local_mcp" {
		return renderedManagedStdio(configuration, resolved, remote)
	}
	return renderManagedRemoteMCP(remote, configuration.MCPGateway, resolved.MCP.URL)
}

func renderManagedRemoteMCP(remote assetlibrary.RemoteMCP, gateway bool, expectedURL string) (renderedManagedMCP, error) {
	if remote.Source.Command != "" || len(remote.Source.Env) > 0 || len(remote.Source.Args) > 0 {
		return renderedManagedMCP{}, errInvalidManagedRolePreparation
	}
	if err := validateRenderedManagedMCP(remote, gateway, expectedURL); err != nil {
		return renderedManagedMCP{}, err
	}
	if _, err := integrations.SelectedMCPHeaders(remote.Headers); err != nil {
		return renderedManagedMCP{}, err
	}
	return renderedManagedMCP{RemoteMCP: remote, MCPGateway: gateway}, nil
}

// managedProfileReferences 从当前授权的发布锁恢复精确身份；旧 Profile 可不含 AssetID。
func managedProfileReferences(lock collaboration.AgentLock, refs []collaborationrun.CapabilityRef) ([]assetlibrary.ManagedCapabilityReference, error) {
	if lock.ManagedRole == nil {
		return nil, collaborationrun.ErrInvalid
	}
	selected := make([]assetlibrary.ManagedCapabilityReference, 0, len(refs))
	for _, ref := range refs {
		var matched *assetlibrary.ManagedCapabilityReference
		for i := range lock.ManagedRole.CapabilityRefs {
			candidate := &lock.ManagedRole.CapabilityRefs[i]
			if !sameManagedProfileReference(*candidate, ref) {
				continue
			}
			if matched != nil {
				return nil, collaborationrun.ErrConflict
			}
			matched = candidate
		}
		if matched == nil {
			return nil, collaborationrun.ErrForbidden
		}
		selected = append(selected, *matched)
	}
	return selected, nil
}

func sameManagedProfileReference(published assetlibrary.ManagedCapabilityReference, selected collaborationrun.CapabilityRef) bool {
	return published.Kind == selected.Kind && published.Name == selected.Name && published.Version == selected.Version &&
		strings.TrimPrefix(published.Digest, "sha256:") == strings.TrimPrefix(selected.Digest, "sha256:") &&
		(selected.AssetID == "" || published.AssetID == selected.AssetID)
}

func (a roleAutoExecution) authorizedProfileReferences(ctx context.Context, p identity.Principal, ws, agentID, releaseID string, refs []collaborationrun.CapabilityRef) ([]assetlibrary.ManagedCapabilityReference, error) {
	publisher, ok := a.roles.(interface {
		PublishedManagedRelease(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error)
	})
	if !ok {
		return nil, collaborationrun.ErrAuthorityDependency
	}
	lock, err := publisher.PublishedManagedRelease(ctx, p, ws, agentID, releaseID)
	if err != nil {
		return nil, err
	}
	return managedProfileReferences(lock, refs)
}

// sharedGroupCapabilities 验证能力在群组工作区可用；UUID资产不送进旧注册表解析。
func (v managedRoleCapabilities) sharedGroupCapabilities(ctx context.Context, p identity.Principal, ws string, refs []assetlibrary.ManagedCapabilityReference) string {
	request := capabilityregistry.ResolveRequest{WorkspaceID: ws}
	for _, ref := range refs {
		if ref.AssetID == "" {
			request.References = append(request.References, capabilityregistry.CapabilityReference{Kind: capabilityregistry.Kind(ref.Kind), Name: ref.Name, Version: ref.Version, Required: true})
			continue
		}
		if reason := v.sharedGroupAsset(ctx, p, ws, ref); reason != "" {
			return reason
		}
	}
	if len(request.References) == 0 {
		return ""
	}
	if v.registry == nil {
		return "capability_check_unavailable"
	}
	_, err := v.registry.Resolve(ctx, p, request)
	if err != nil {
		return "capability_unavailable"
	}
	return ""
}

func (v managedRoleCapabilities) sharedGroupAsset(ctx context.Context, p identity.Principal, ws string, ref assetlibrary.ManagedCapabilityReference) string {
	reader, ok := v.assets.(appenv.EnvironmentAgentReader)
	if !ok {
		return "capability_check_unavailable"
	}
	asset, err := reader.Get(ctx, p, ref.AssetID)
	if err != nil {
		return "capability_unavailable"
	}
	for _, release := range asset.Releases {
		if release.Version == ref.Version {
			if !asset.ReleaseVisibleInWorkspace(ws, release) {
				return "group_scope_not_shared"
			}
			return ""
		}
	}
	return "capability_unavailable"
}

func profileConnectorReferences(refs []collaborationrun.CapabilityRef, locks []collaboration.AgentLock) ([]assetlibrary.ManagedCapabilityReference, error) {
	if len(locks) > 0 {
		return managedProfileReferences(locks[0], refs)
	}
	selected := make([]assetlibrary.ManagedCapabilityReference, 0, len(refs))
	for _, ref := range refs {
		selected = append(selected, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	return selected, nil
}
