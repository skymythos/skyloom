package rbac

import (
	"context"
	"slices"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type StaticAuthorizer struct {
	edition string
	roles   map[string]RoleSeed
	global  []Permission
}

func NewStaticAuthorizer(edition string) *StaticAuthorizer {
	if edition != EditionCE {
		edition = EditionEE
	}
	roleMap := make(map[string]RoleSeed)
	for _, seed := range BuiltinRoleSeeds(edition) {
		roleMap[seed.ID] = seed
	}
	return &StaticAuthorizer{
		edition: edition,
		roles:   roleMap,
		global:  allKeysForScope(ScopeWorkspace, edition),
	}
}

func (a *StaticAuthorizer) Edition() string {
	return a.edition
}

func (a *StaticAuthorizer) Evaluate(_ context.Context, req CheckRequest) (Decision, error) {
	return EvaluateFromEffective(req, a.computeEffective(req.Principal))
}

func (a *StaticAuthorizer) Effective(_ context.Context, principal iam.Principal) (EffectivePermissions, error) {
	return a.computeEffective(principal), nil
}

func (a *StaticAuthorizer) computeEffective(principal iam.Principal) EffectivePermissions {
	eff := emptyEffective()
	if !isActivePrincipal(principal) {
		return eff
	}
	platformSeed := a.roles[PlatformRoleIDForLegacy(resolveLegacyPlatformRole(principal))]
	eff.PlatformRoles = append(eff.PlatformRoles, seedSummary(platformSeed))
	eff.PlatformPermissions = slices.Clone(platformSeed.Permissions)
	if platformSeed.ID == RoleIDPlatformAdmin {
		eff.GlobalWorkspacePermissions = slices.Clone(a.global)
	}
	applyWorkspaceMemberships(&eff, a.roles, principal.Memberships)
	if len(principal.Memberships) == 0 && len(principal.WorkspaceIDs) > 0 {
		applyFallbackWorkspaceIDs(&eff, a.roles, principal)
	}
	return normalizeEffective(eff)
}

func isActivePrincipal(principal iam.Principal) bool {
	return principal.SubjectID != "" && (principal.Status == "" || principal.Status == iam.UserActive)
}

func resolveLegacyPlatformRole(principal iam.Principal) iam.PlatformRole {
	if principal.PlatformRole != "" {
		return principal.PlatformRole
	}
	if principal.HasRole(iam.RolePlatformAdmin) || principal.HasRole(iam.RoleSystemAdmin) {
		return iam.PlatformRoleAdmin
	}
	if principal.HasRole(iam.RolePlatformOperations) {
		return iam.PlatformRoleOperations
	}
	return iam.PlatformRoleMember
}

func seedSummary(seed RoleSeed) RoleSummary {
	return RoleSummary{
		ID:          seed.ID,
		Slug:        seed.Slug,
		DisplayName: seed.DisplayName,
		IsSystem:    seed.IsSystem,
	}
}

func applyWorkspaceMemberships(eff *EffectivePermissions, roles map[string]RoleSeed, memberships []iam.Membership) {
	for _, membership := range memberships {
		seed := roles[WorkspaceRoleIDForLegacy(membership.Role)]
		eff.Workspaces[membership.WorkspaceID] = WorkspaceGrant{
			Roles:       []RoleSummary{seedSummary(seed)},
			Permissions: slices.Clone(seed.Permissions),
		}
	}
}

func applyFallbackWorkspaceIDs(eff *EffectivePermissions, roles map[string]RoleSeed, principal iam.Principal) {
	fallbackRole := iam.WorkspaceMember
	if principal.HasRole(iam.RoleWorkspaceAdmin) {
		fallbackRole = iam.WorkspaceAdmin
	}
	seed := roles[WorkspaceRoleIDForLegacy(fallbackRole)]
	for _, wsID := range principal.WorkspaceIDs {
		eff.Workspaces[wsID] = WorkspaceGrant{
			Roles:       []RoleSummary{seedSummary(seed)},
			Permissions: slices.Clone(seed.Permissions),
		}
	}
}

func EvaluateFromEffective(req CheckRequest, eff EffectivePermissions) (Decision, error) {
	if req.Principal.SubjectID == "" {
		return deniedDecision(ReasonUnauthenticated, req.Permission), nil
	}
	if req.Principal.Status != "" && req.Principal.Status != iam.UserActive {
		return deniedDecision(ReasonSuspended, req.Permission), nil
	}
	if req.Scope.Type == ScopePlatform {
		return evaluatePlatformFromEffective(req, eff), nil
	}
	return evaluateWorkspaceFromEffective(req, eff), nil
}

func evaluatePlatformFromEffective(req CheckRequest, eff EffectivePermissions) Decision {
	if slices.Contains(eff.PlatformPermissions, req.Permission) {
		return Decision{Allowed: true, MatchedRoles: roleSlugs(eff.PlatformRoles)}
	}
	return deniedDecision(ReasonMissingPermission, req.Permission)
}

func evaluateWorkspaceFromEffective(req CheckRequest, eff EffectivePermissions) Decision {
	if req.Scope.WorkspaceID == "" {
		return deniedDecision(ReasonWorkspaceInaccessible, req.Permission)
	}
	grant, isMember := eff.Workspaces[req.Scope.WorkspaceID]
	if !isMember && len(eff.GlobalWorkspacePermissions) == 0 {
		return deniedDecision(ReasonWorkspaceInaccessible, req.Permission)
	}
	hasGlobal := slices.Contains(eff.GlobalWorkspacePermissions, req.Permission)
	if !hasGlobal && !slices.Contains(grant.Permissions, req.Permission) {
		return deniedDecision(ReasonMissingPermission, req.Permission)
	}
	if violatesOwnScope(req, hasGlobal) {
		return deniedDecision(ReasonNotOwner, req.Permission)
	}
	matched := roleSlugs(grant.Roles)
	if hasGlobal {
		matched = append(matched, roleSlugs(eff.PlatformRoles)...)
	}
	return Decision{Allowed: true, MatchedRoles: matched}
}

func violatesOwnScope(req CheckRequest, hasGlobal bool) bool {
	if !isOwnScopedPermission(req.Permission) || hasGlobal {
		return false
	}
	return req.Resource.OwnerUserID == "" || req.Resource.OwnerUserID != req.Principal.SubjectID
}

func isOwnScopedPermission(perm Permission) bool {
	switch perm {
	case PermWorkflowTaskDeleteOwn,
		PermWorkflowFlowDeleteOwn,
		PermAgentEmployeeDeleteOwn,
		PermAgentManagedDeleteOwn,
		PermAutomationScheduleDeleteOwn,
		PermKnowledgeBaseDeleteOwn,
		PermConnectorCapabilityDelOwn,
		PermEnvironmentProfileDeleteOwn,
		PermOpenAPIKeyManageOwn,
		PermObservabilityContentReadOwn:
		return true
	default:
		return false
	}
}

func roleSlugs(items []RoleSummary) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.Slug
	}
	return out
}
