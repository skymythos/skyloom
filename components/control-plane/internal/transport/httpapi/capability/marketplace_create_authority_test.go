package capabilityhttp

import (
	"encoding/json"
	"net/http"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestMarketplaceCreateUsesPlatformAndWorkspaceAuthority(t *testing.T) {
	for _, test := range []struct {
		name          string
		platformRole  iam.PlatformRole
		workspaceRole iam.WorkspaceRole
		scope         assetlibrary.Scope
		workspaceID   string
		status        int
	}{
		{"retired scope", iam.PlatformRoleMember, iam.WorkspaceMember, "self", "", http.StatusBadRequest},
		{"member workspace", iam.PlatformRoleMember, iam.WorkspaceMember, assetlibrary.ScopeWorkspace, "workspace-a", http.StatusCreated},
		{"member public", iam.PlatformRoleMember, iam.WorkspaceMember, assetlibrary.ScopePublic, "workspace-a", http.StatusCreated},
		{"viewer workspace", iam.PlatformRoleMember, iam.WorkspaceViewer, assetlibrary.ScopeWorkspace, "workspace-a", http.StatusForbidden},
		{"viewer public", iam.PlatformRoleMember, iam.WorkspaceViewer, assetlibrary.ScopePublic, "workspace-a", http.StatusForbidden},
		{"member other workspace", iam.PlatformRoleMember, iam.WorkspaceMember, assetlibrary.ScopeWorkspace, "workspace-b", http.StatusForbidden},
		{"member other workspace public", iam.PlatformRoleMember, iam.WorkspaceMember, assetlibrary.ScopePublic, "workspace-b", http.StatusForbidden},
		{"workspace admin workspace", iam.PlatformRoleMember, iam.WorkspaceAdmin, assetlibrary.ScopeWorkspace, "workspace-a", http.StatusCreated},
		{"workspace admin other workspace", iam.PlatformRoleMember, iam.WorkspaceAdmin, assetlibrary.ScopeWorkspace, "workspace-b", http.StatusForbidden},
		{"workspace admin public", iam.PlatformRoleMember, iam.WorkspaceAdmin, assetlibrary.ScopePublic, "workspace-a", http.StatusCreated},
		{"platform admin workspace", iam.PlatformRoleAdmin, iam.WorkspaceMember, assetlibrary.ScopeWorkspace, "workspace-a", http.StatusCreated},
		{"platform admin public", iam.PlatformRoleAdmin, iam.WorkspaceMember, assetlibrary.ScopePublic, "workspace-a", http.StatusCreated},
		{"platform admin unassigned workspace", iam.PlatformRoleAdmin, iam.WorkspaceMember, assetlibrary.ScopeWorkspace, "workspace-b", http.StatusCreated},
		{"platform admin public in unassigned workspace", iam.PlatformRoleAdmin, iam.WorkspaceMember, assetlibrary.ScopePublic, "workspace-b", http.StatusCreated},
		{"platform admin missing workspace", iam.PlatformRoleAdmin, iam.WorkspaceMember, assetlibrary.ScopePublic, "", http.StatusForbidden},
		{"operations workspace", iam.PlatformRoleOperations, iam.WorkspaceMember, assetlibrary.ScopeWorkspace, "workspace-a", http.StatusCreated},
		{"operations public", iam.PlatformRoleOperations, iam.WorkspaceMember, assetlibrary.ScopePublic, "workspace-a", http.StatusCreated},
	} {
		t.Run(test.name, func(t *testing.T) {
			principal := marketplaceCreatePrincipal(test.platformRole, test.workspaceRole)
			marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(marketplaceCreateRequest{Kind: assetlibrary.KindWorkNode, Name: "scope-probe", DisplayName: "Scope Probe", Content: json.RawMessage(workNodeCreateContent), Scope: test.scope, WorkspaceID: test.workspaceID})
			if err != nil {
				t.Fatal(err)
			}
			code := "ok"
			if test.status == http.StatusForbidden {
				code = "auth.forbidden"
			}
			if test.status == http.StatusBadRequest {
				code = "http.invalid_request"
			}
			handler := New(Config{Marketplace: marketplace, TemplateAssignments: marketplaceEmployeeGuard()})
			result := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", string(body), principal, "create-probe")
			assertCapabilityEnvelope(t, result, test.status, code)
		})
	}
}

const workNodeCreateContent = `{
	"apiVersion":"fusion.io/v1alpha1","kind":"WorkNode",
	"metadata":{"name":"scope-probe","version":"0.1.0"},
	"spec":{"title":"Scope Probe","description":"Scope Probe","employee":{"id":"own"},"model":"","prompt":"","skills":[],"mcp":[],"allowSubagents":false,"subagents":[],"unitGate":"manual","timeout":"10m"}
}`

func marketplaceCreatePrincipal(platformRole iam.PlatformRole, workspaceRole iam.WorkspaceRole) iam.Principal {
	principal := iam.Principal{
		SubjectID: "creator", PlatformRole: platformRole,
		Roles:        []iam.Role{iam.RolePlatformMember, iam.RoleWorkspaceMember},
		WorkspaceIDs: []string{"workspace-a"},
		Memberships:  []iam.Membership{{WorkspaceID: "workspace-a", Role: workspaceRole}},
	}
	switch platformRole {
	case iam.PlatformRoleAdmin:
		principal.Roles = append(principal.Roles, iam.RolePlatformAdmin, iam.RoleSystemAdmin)
	case iam.PlatformRoleOperations:
		principal.Roles = append(principal.Roles, iam.RolePlatformOperations, iam.RoleSystemAdmin)
	case iam.PlatformRoleMember:
	}
	return principal
}
