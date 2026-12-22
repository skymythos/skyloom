package identityhttp

import (
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
)

type authMeMembership struct {
	iam.Membership
	Roles       []iam.AssignedRoleSummary `json:"roles"`
	Permissions []string                  `json:"permissions"`
}

type authMeResponse struct {
	UserID                     string                       `json:"userId"`
	Email                      string                       `json:"email"`
	DisplayName                string                       `json:"displayName"`
	Status                     iam.UserStatus               `json:"status"`
	IsSystemAdmin              bool                         `json:"isSystemAdmin"`
	IsAdmin                    bool                         `json:"isAdmin"`
	PlatformRole               iam.PlatformRole             `json:"platformRole"`
	PlatformRoles              []rbac.RoleSummary           `json:"platformRoles"`
	PlatformPermissions        []rbac.Permission            `json:"platformPermissions"`
	GlobalWorkspacePermissions []rbac.Permission            `json:"globalWorkspacePermissions"`
	WorkspaceMemberships       []authMeMembership           `json:"workspaceMemberships"`
	Organizations              []iam.Organization           `json:"organizations"`
	OrganizationMemberships    []iam.OrganizationMembership `json:"organizationMemberships"`
}

func newAuthMeResponse(principal iam.Principal, eff rbac.EffectivePermissions) authMeResponse {
	displayName := principal.DisplayName
	if displayName == "" {
		displayName = principal.SubjectID
	}
	admin := principal.CanOperatePlatform()
	platformRoles := eff.PlatformRoles
	if platformRoles == nil {
		platformRoles = []rbac.RoleSummary{}
	}
	platformPermissions := eff.PlatformPermissions
	if platformPermissions == nil {
		platformPermissions = []rbac.Permission{}
	}
	globalWorkspacePermissions := eff.GlobalWorkspacePermissions
	if globalWorkspacePermissions == nil {
		globalWorkspacePermissions = []rbac.Permission{}
	}
	memberships := make([]authMeMembership, len(principal.Memberships))
	for i, item := range principal.Memberships {
		entry := authMeMembership{
			Membership:  item,
			Roles:       []iam.AssignedRoleSummary{},
			Permissions: []string{},
		}
		if grant, ok := eff.Workspaces[item.WorkspaceID]; ok {
			roles := make([]iam.AssignedRoleSummary, len(grant.Roles))
			for j, r := range grant.Roles {
				roles[j] = iam.AssignedRoleSummary{ID: r.ID, Slug: r.Slug, DisplayName: r.DisplayName, IsSystem: r.IsSystem}
			}
			perms := make([]string, len(grant.Permissions))
			for j, p := range grant.Permissions {
				perms[j] = string(p)
			}
			entry.Roles = roles
			entry.Permissions = perms
		}
		memberships[i] = entry
	}
	return authMeResponse{
		UserID:                     principal.SubjectID,
		Email:                      principal.Email,
		DisplayName:                displayName,
		Status:                     principal.Status,
		IsSystemAdmin:              admin,
		IsAdmin:                    admin,
		PlatformRole:               principal.PlatformRole,
		PlatformRoles:              platformRoles,
		PlatformPermissions:        platformPermissions,
		GlobalWorkspacePermissions: globalWorkspacePermissions,
		WorkspaceMemberships:       memberships,
		Organizations:              principal.Organizations,
		OrganizationMemberships:    principal.OrganizationMemberships,
	}
}
