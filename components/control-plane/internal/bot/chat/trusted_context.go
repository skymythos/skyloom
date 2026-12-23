package workspaceagent

import (
	"encoding/json"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type trustedContextProjection struct {
	UserID        string `json:"userId"`
	DisplayName   string `json:"displayName,omitempty"`
	WorkspaceID   string `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName,omitempty"`
	WorkspaceRole string `json:"workspaceRole,omitempty"`
	PlatformRole  string `json:"platformRole,omitempty"`
}

func trustedRuntimeContext(principal identity.Principal, workspaceID string) string {
	workspaceID = strings.TrimSpace(workspaceID)
	projection := trustedContextProjection{
		UserID: strings.TrimSpace(principal.SubjectID), DisplayName: boundedContextValue(principal.DisplayName),
		WorkspaceID: workspaceID, PlatformRole: string(principal.PlatformRole),
	}
	if projection.PlatformRole == "" {
		switch {
		case principal.CanGovernTeam():
			projection.PlatformRole = string(identity.PlatformRoleAdmin)
		case principal.CanOperatePlatform():
			projection.PlatformRole = string(identity.PlatformRoleOperations)
		default:
			projection.PlatformRole = string(identity.PlatformRoleMember)
		}
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID {
			projection.WorkspaceName = boundedContextValue(membership.WorkspaceName)
			projection.WorkspaceRole = string(membership.Role)
			break
		}
	}
	if projection.WorkspaceRole == "" {
		switch {
		case principal.HasRole(identity.RoleWorkspaceAdmin):
			projection.WorkspaceRole = string(identity.WorkspaceAdmin)
		case principal.HasRole(identity.RoleWorkspaceMember):
			projection.WorkspaceRole = string(identity.WorkspaceMember)
		}
	}
	encoded, _ := json.Marshal(projection)
	return string(encoded)
}

func boundedContextValue(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > 256 {
		return string(runes[:256])
	}
	return value
}
