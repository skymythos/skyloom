package autopilot

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type PublishedCapabilityResolver func(context.Context, iam.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error)
type SkillDownloadSigner func(string, []string) (*automation.CapabilityDownloads, error)

func (s *Service) resolveDraftSkills(ctx context.Context, p iam.Principal, workspaceID string, skills []string) ([]automation.Capability, error) {
	out := make([]automation.Capability, 0, len(skills))
	seen := map[string]bool{}
	for _, raw := range skills {
		skill, err := s.resolvePublishedSkill(ctx, p, workspaceID, raw)
		if err != nil {
			return nil, err
		}
		if seen[skill.Name] {
			return nil, ErrInvalid
		}
		seen[skill.Name] = true
		out = append(out, skill)
	}
	slices.SortFunc(out, func(a, b automation.Capability) int { return strings.Compare(a.Ref, b.Ref) })
	return out, nil
}

func (s *Service) resolvePublishedSkill(ctx context.Context, p iam.Principal, workspaceID, raw string) (automation.Capability, error) {
	ref, err := automation.ParseCapabilityRef(raw)
	if err != nil || ref.Kind != automation.CapabilitySkill {
		return automation.Capability{}, ErrInvalid
	}
	if s.ResolvePublishedCapability == nil {
		return automation.Capability{}, ErrUnavailable
	}
	value, err := s.ResolvePublishedCapability(ctx, p, workspaceID, ref)
	switch {
	case errors.Is(err, assetlibrary.ErrInvalid), errors.Is(err, assetlibrary.ErrNotFound):
		return automation.Capability{}, ErrInvalid
	case errors.Is(err, assetlibrary.ErrForbidden):
		return automation.Capability{}, ErrForbidden
	case err != nil:
		return automation.Capability{}, ErrUnavailable
	}
	if value.Deprecated || value.Name == "" || !validPublicationDigest("sha256:"+value.Digest) {
		return automation.Capability{}, ErrInvalid
	}
	return automation.Capability{Kind: ref.Kind, Ref: ref.String(), SHA256: value.Digest, Name: value.Name}, nil
}

func (s *Service) resolveEmployeeImportMCP(ctx context.Context, p iam.Principal, workspaceID string, ref employee.CapabilityRef) (MCPBinding, error) {
	if s.ResolvePublishedCapability == nil {
		return MCPBinding{}, ErrUnavailable
	}
	capRef, err := automation.ParseCapabilityRef((automation.CapabilityRef{Kind: ref.Kind, AssetID: ref.AssetID, Version: ref.Version}).String())
	if err != nil || capRef.Kind != automation.CapabilityMCP {
		return MCPBinding{}, ErrInvalid
	}
	resolved, err := s.resolveExactPublishedMCP(ctx, p, workspaceID, capRef)
	if err != nil {
		return MCPBinding{}, err
	}
	if resolved.Digest != strings.TrimPrefix(ref.Digest, "sha256:") {
		return MCPBinding{}, ErrInvalid
	}
	if s.GetPublishedMCPPolicy != nil {
		if _, err := s.publishedMCPPolicyDigest(ctx, capRef.AssetID); err != nil {
			return MCPBinding{}, err
		}
	}
	return MCPBinding{MCPID: capRef.String(), CredentialMode: defaultImportedMCPCredentialMode(resolved)}, nil
}

func defaultImportedMCPCredentialMode(resolved assetlibrary.ResolvedCapability) CredentialMode {
	if resolved.MCP != nil {
		authType := resolved.MCP.Source.Auth.Type
		if strings.EqualFold(authType, "oauth") || strings.EqualFold(authType, gatewayapi.AuthTypeEnterpriseConnector) {
			return CredentialModeOBO
		}
	}
	return CredentialModeWorkspace
}

func (s *Service) resolveEmployeeImportSkill(ctx context.Context, p iam.Principal, workspaceID string, ref employee.CapabilityRef) (string, error) {
	wantDigest := strings.TrimPrefix(ref.Digest, "sha256:")
	for _, assetID := range employeeImportSkillAssetIDs(workspaceID, ref) {
		raw := (automation.CapabilityRef{Kind: ref.Kind, AssetID: assetID, Version: ref.Version}).String()
		skill, err := s.resolvePublishedSkill(ctx, p, workspaceID, raw)
		if errors.Is(err, ErrUnavailable) {
			return "", err
		}
		if err == nil && skill.SHA256 == wantDigest {
			return skill.Ref, nil
		}
	}
	return "", ErrInvalid
}

func (s *Service) verifySkillLocks(ctx context.Context, p iam.Principal, workspaceID string, frozen []automation.Capability) error {
	for _, lock := range frozen {
		current, err := s.resolvePublishedSkill(ctx, p, workspaceID, lock.Ref)
		if err != nil {
			return err
		}
		if current != lock {
			return ErrReleaseUnavailable
		}
	}
	return nil
}

func (s *Service) checkPublisherAuthority(ctx context.Context, workspaceID, publisherID string) error {
	if s.ResolveActivePrincipal == nil {
		return nil
	}
	p, err := s.ResolveActivePrincipal(ctx, publisherID)
	if errors.Is(err, iam.ErrAuthenticationFailed) || err == nil && !p.CanWriteWorkspace(workspaceID) {
		return ErrReleaseUnavailable
	}
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) applySessionSkillPackages(ctx context.Context, ver ManagedAgentVersion, actorID string, spec *managed.RunSpec) error {
	if err := s.checkPublisherAuthority(ctx, ver.WorkspaceID, ver.PublishedBy); err != nil {
		return err
	}
	frozen := ver.ExecutionSpec.Capabilities
	if len(frozen) == 0 {
		return nil
	}
	if s.SignSkillDownloads == nil {
		return ErrUnavailable
	}
	p, err := sessionReleasePrincipal(ctx, ver.WorkspaceID, actorID)
	if err != nil {
		return err
	}
	if err := s.verifySkillLocks(ctx, p, ver.WorkspaceID, frozen); err != nil {
		return err
	}
	packages, err := s.signSessionSkillPackages(spec.RunID, frozen)
	if err != nil {
		return err
	}
	spec.Nodes[0].Materialize = &managed.NodeMaterializationSpec{Packages: packages}
	return nil
}

func (s *Service) signSessionSkillPackages(runID string, frozen []automation.Capability) ([]managed.SkillPackageSpec, error) {
	digests := make([]string, 0, len(frozen))
	for _, lock := range frozen {
		digests = append(digests, lock.SHA256)
	}
	downloads, err := s.SignSkillDownloads(runID, digests)
	if err != nil || downloads == nil || downloads.BaseURL == "" || downloads.Token == "" {
		return nil, ErrUnavailable
	}
	packages := make([]managed.SkillPackageSpec, 0, len(frozen))
	for _, skill := range frozen {
		packages = append(packages, managed.SkillPackageSpec{Kind: skill.Kind, Name: skill.Name, Digest: skill.SHA256, DownloadURL: downloads.URL(skill.SHA256), DownloadToken: downloads.Token})
	}
	return packages, nil
}

type PublishedMCPBinding struct {
	Binding      MCPBinding `json:"binding"`
	Digest       string     `json:"digest"`
	PolicyDigest string     `json:"policyDigest"`
}

type mcpBlockerError struct {
	code string
	err  error
}

func (e mcpBlockerError) Error() string { return e.err.Error() }
func (e mcpBlockerError) Unwrap() error { return e.err }

func effectiveMCPCredentialMode(mode CredentialMode) CredentialMode {
	if mode == CredentialModeOBO {
		return CredentialModeOBO
	}
	return CredentialModeWorkspace
}

func requiresWorkspaceMCPEnvironment(bindings []MCPBinding) bool {
	for _, b := range bindings {
		if effectiveMCPCredentialMode(b.CredentialMode) == CredentialModeWorkspace {
			return true
		}
	}
	return false
}

func (s *Service) lockPublishedMCP(ctx context.Context, p iam.Principal, workspaceID, environmentID string, bindings []MCPBinding) ([]PublishedMCPBinding, error) {
	if !s.canResolvePublishedMCP() {
		return nil, ErrUnavailable
	}
	if requiresWorkspaceMCPEnvironment(bindings) && (environmentID == "" || environmentID == artifactruntime.DefaultEnvironmentID) {
		return nil, mcpBlockerError{code: "mcp_requires_workspace_environment", err: ErrInvalid}
	}
	locks := make([]PublishedMCPBinding, 0, len(bindings))
	seen := map[string]bool{}
	for _, binding := range bindings {
		ref, err := s.publishedMCPRef(ctx, p, binding)
		if err != nil {
			return nil, err
		}
		if seen[ref.AssetID] {
			return nil, mcpBlockerError{code: "mcp_duplicate_binding", err: ErrInvalid}
		}
		seen[ref.AssetID] = true
		lock, err := s.preparePublishedMCPBinding(ctx, p, workspaceID, environmentID, ref, binding)
		if err != nil {
			return nil, err
		}
		locks = append(locks, lock)
	}
	slices.SortFunc(locks, func(a, b PublishedMCPBinding) int { return strings.Compare(a.Binding.MCPID, b.Binding.MCPID) })
	return locks, nil
}

func (s *Service) canResolvePublishedMCP() bool {
	return s.ResolveAuthorizedSessionMCP != nil && s.ResolvePublishedCapability != nil && s.GetPublishedAsset != nil && s.GetPublishedMCPPolicy != nil
}

func (s *Service) preparePublishedMCPBinding(ctx context.Context, p iam.Principal, workspaceID, environmentID string, ref automation.CapabilityRef, binding MCPBinding) (PublishedMCPBinding, error) {
	resolved, err := s.resolveExactPublishedMCP(ctx, p, workspaceID, ref)
	if err != nil {
		return PublishedMCPBinding{}, err
	}
	digest, err := s.publishedMCPPolicyDigest(ctx, ref.AssetID)
	if err != nil {
		return PublishedMCPBinding{}, err
	}
	mode := effectiveMCPCredentialMode(binding.CredentialMode)
	if mode == CredentialModeWorkspace && requiresOBOMCPCredentialMode(resolved) {
		return PublishedMCPBinding{}, mcpBlockerError{code: "mcp_obo_credential_mode_required", err: ErrInvalid}
	}
	if mode == CredentialModeWorkspace && s.ValidateWorkspaceEnvironmentMCP != nil {
		if err := s.ValidateWorkspaceEnvironmentMCP(ctx, p, workspaceID, environmentID, ref); err != nil {
			return PublishedMCPBinding{}, formatWorkspaceMCPConfigBlocker(resolved, err)
		}
	}
	return PublishedMCPBinding{
		Binding: MCPBinding{MCPID: ref.String(), CredentialMode: mode, ToolPolicies: maps.Clone(binding.ToolPolicies)},
		Digest:  resolved.Digest, PolicyDigest: digest,
	}, nil
}

func (s *Service) publishedMCPPolicyDigest(ctx context.Context, assetID string) (string, error) {
	policy, err := s.GetPublishedMCPPolicy(ctx, assetID)
	if err != nil {
		return "", mapPublishedMCPError(err)
	}
	if !policy.Enabled {
		return "", mcpBlockerError{code: "mcp_asset_disabled", err: ErrForbidden}
	}
	return publicationDigest(struct {
		Default assetlibrary.MCPToolExecutionPolicy
		Tools   map[string]assetlibrary.MCPToolExecutionPolicy
	}{policy.DefaultPolicy, policy.ToolPolicies}), nil
}

func (s *Service) publishedMCPRef(ctx context.Context, p iam.Principal, binding MCPBinding) (automation.CapabilityRef, error) {
	if binding.CredentialMode != "" && binding.CredentialMode != CredentialModeWorkspace && binding.CredentialMode != CredentialModeOBO {
		return automation.CapabilityRef{}, mcpBlockerError{code: "mcp_asset_unavailable", err: ErrInvalid}
	}
	id, version := ParseMCPBindingAssetRef(binding.MCPID)
	if version == "current" {
		asset, err := s.GetPublishedAsset(ctx, p, id)
		if err != nil {
			return automation.CapabilityRef{}, mapPublishedMCPError(err)
		}
		version = asset.LatestVersion
	}
	ref, err := automation.ParseCapabilityRef((automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: id, Version: version}).String())
	if err != nil {
		return automation.CapabilityRef{}, mcpBlockerError{code: "mcp_asset_unavailable", err: ErrInvalid}
	}
	return ref, nil
}

func (s *Service) resolveExactPublishedMCP(ctx context.Context, p iam.Principal, workspaceID string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
	result, err := s.ResolvePublishedCapability(ctx, p, workspaceID, ref)
	if err != nil {
		return assetlibrary.ResolvedCapability{}, mapPublishedMCPError(err)
	}
	if result.Deprecated {
		return assetlibrary.ResolvedCapability{}, mcpBlockerError{code: "mcp_asset_deprecated", err: ErrInvalid}
	}
	if result.MCP == nil || result.Digest == "" {
		return assetlibrary.ResolvedCapability{}, mcpBlockerError{code: "mcp_asset_unavailable", err: ErrInvalid}
	}
	return result, nil
}

func mapPublishedMCPError(err error) error {
	switch {
	case errors.Is(err, assetlibrary.ErrForbidden):
		return mcpBlockerError{code: "mcp_asset_unavailable", err: ErrForbidden}
	case errors.Is(err, assetlibrary.ErrNotFound), errors.Is(err, assetlibrary.ErrInvalid):
		return mcpBlockerError{code: "mcp_asset_unavailable", err: ErrInvalid}
	default:
		return ErrUnavailable
	}
}

func sessionReleasePrincipal(ctx context.Context, workspaceID, actorID string) (iam.Principal, error) {
	p, ok := iam.PrincipalFromContext(ctx)
	return resolveGroupSessionReleasePrincipal(ctx, workspaceID, actorID, p, ok)
}

func (s *Service) applyPublishedMCP(ctx context.Context, ver ManagedAgentVersion, actorID, sessionID string, spec *managed.RunSpec) error {
	if len(ver.ExecutionSpec.MCPBindings) == 0 {
		return nil
	}
	if s.ResolveAuthorizedSessionMCP == nil || s.ResolvePublishedCapability == nil {
		return ErrUnavailable
	}
	caller, err := sessionReleasePrincipal(ctx, ver.WorkspaceID, actorID)
	if err != nil {
		return err
	}
	bindings, err := s.verifyMCPLocks(ctx, caller, ver, ver.ExecutionSpec.MCPBindings)
	if err != nil {
		return err
	}
	servers, policies, err := s.ResolveAuthorizedSessionMCP(ctx, caller, ver.WorkspaceID, ver.ExecutionSpec.EnvironmentID, sessionID, bindings)
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return ErrReleaseUnavailable
	}
	if spec.Nodes[0].Materialize == nil {
		spec.Nodes[0].Materialize = &managed.NodeMaterializationSpec{}
	}
	spec.Nodes[0].Materialize.MCPServers = servers
	spec.Nodes[0].ToolPolicies = policies
	return nil
}

func (s *Service) verifyMCPLocks(ctx context.Context, caller iam.Principal, ver ManagedAgentVersion, frozen []PublishedMCPBinding) ([]MCPBinding, error) {
	if len(frozen) > 0 && !s.canResolvePublishedMCP() {
		return nil, ErrUnavailable
	}
	bindings := make([]MCPBinding, 0, len(frozen))
	for _, lock := range frozen {
		if err := checkOBOMCPContext(ctx, lock.Binding.CredentialMode); err != nil {
			return nil, err
		}
		if err := s.verifyMCPLock(ctx, caller, ver.WorkspaceID, lock); err != nil {
			return nil, err
		}
		bindings = append(bindings, lock.Binding)
	}

	return bindings, nil
}

func (s *Service) verifyMCPLock(ctx context.Context, caller iam.Principal, workspaceID string, lock PublishedMCPBinding) error {
	ref, err := automation.ParseCapabilityRef(lock.Binding.MCPID)
	if err != nil {
		return ErrReleaseUnavailable
	}
	resolved, err := s.resolveExactPublishedMCP(ctx, caller, workspaceID, ref)
	if err != nil {
		return err
	}
	digest, err := s.publishedMCPPolicyDigest(ctx, ref.AssetID)
	if err != nil {
		return err
	}
	if lock.Digest != resolved.Digest || lock.PolicyDigest != digest {
		return ErrReleaseUnavailable
	}
	return nil
}

func (s *Service) checkSessionReleaseUsage(ctx context.Context, sess Session, actorID string) error {
	release, ok, err := s.loadVerifiedSessionRelease(ctx, sess)
	if err != nil || !ok {
		return err
	}
	return s.verifySessionReleaseCapabilities(ctx, release, sess.ID, actorID)
}

func (s *Service) loadVerifiedSessionRelease(ctx context.Context, sess Session) (ManagedAgentVersion, bool, error) {
	if err := s.requireVersionAvailability(ctx, sess.WorkspaceID, sess.AgentID, sess.AgentVersion, false); err != nil {
		return ManagedAgentVersion{}, false, err
	}
	release, err := s.Store.GetVersion(ctx, sess.WorkspaceID, sess.AgentID, sess.AgentVersion)
	if err != nil || release.ExecutionSpec == nil {
		return ManagedAgentVersion{}, false, err
	}
	if err := s.checkPublisherAuthority(ctx, release.WorkspaceID, release.PublishedBy); err != nil {
		return ManagedAgentVersion{}, false, err
	}
	if _, err := s.resolveReleaseResources(ctx, release.WorkspaceID, *release.ExecutionSpec); err != nil {
		return ManagedAgentVersion{}, false, err
	}
	return release, true, nil
}

func (s *Service) verifySessionReleaseCapabilities(ctx context.Context, release ManagedAgentVersion, sessionID, actorID string) error {
	if len(release.ExecutionSpec.Capabilities) == 0 && len(release.ExecutionSpec.MCPBindings) == 0 {
		return nil
	}
	caller, err := sessionReleasePrincipal(ctx, release.WorkspaceID, actorID)
	if err != nil {
		return err
	}
	if err := s.verifySkillLocks(ctx, caller, release.WorkspaceID, release.ExecutionSpec.Capabilities); err != nil {
		return err
	}
	bindings, err := s.verifyMCPLocks(ctx, caller, release, release.ExecutionSpec.MCPBindings)
	if err != nil {
		return err
	}
	if len(bindings) > 0 && s.ResolveAuthorizedSessionMCP != nil {
		_, _, err = s.ResolveAuthorizedSessionMCP(ctx, caller, release.WorkspaceID, release.ExecutionSpec.EnvironmentID, sessionID, bindings)
		return err
	}
	return nil
}
