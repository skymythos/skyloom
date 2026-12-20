package identityhttp

import iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

type authMeResponse struct {
	UserID                  string                       `json:"userId"`
	Email                   string                       `json:"email"`
	DisplayName             string                       `json:"displayName"`
	Status                  iam.UserStatus               `json:"status"`
	IsSystemAdmin           bool                         `json:"isSystemAdmin"`
	IsAdmin                 bool                         `json:"isAdmin"`
	PlatformRole            iam.PlatformRole             `json:"platformRole"`
	WorkspaceMemberships    []iam.Membership             `json:"workspaceMemberships"`
	Organizations           []iam.Organization           `json:"organizations"`
	OrganizationMemberships []iam.OrganizationMembership `json:"organizationMemberships"`
}

func newAuthMeResponse(principal iam.Principal) authMeResponse {
	displayName := principal.DisplayName
	if displayName == "" {
		displayName = principal.SubjectID
	}
	admin := principal.CanOperatePlatform()
	return authMeResponse{
		UserID:                  principal.SubjectID,
		Email:                   principal.Email,
		DisplayName:             displayName,
		Status:                  principal.Status,
		IsSystemAdmin:           admin,
		IsAdmin:                 admin,
		PlatformRole:            principal.PlatformRole,
		WorkspaceMemberships:    principal.Memberships,
		Organizations:           principal.Organizations,
		OrganizationMemberships: principal.OrganizationMemberships,
	}
}
