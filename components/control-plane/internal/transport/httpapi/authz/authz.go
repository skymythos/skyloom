// Package authz reads the trusted Principal installed by authentication
// middleware and performs transport-level authorization assertions.
package authz

import (
	"context"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrForbidden       = errors.New("forbidden")
)

type rbacGrantKey struct{}

type rbacGrant struct {
	scope      rbac.Scope
	permission rbac.Permission
}

func withRBACGrant(ctx context.Context, scope rbac.Scope, perm rbac.Permission) context.Context {
	return context.WithValue(ctx, rbacGrantKey{}, rbacGrant{scope: scope, permission: perm})
}

func grantFromContext(ctx context.Context) (rbacGrant, bool) {
	grant, ok := ctx.Value(rbacGrantKey{}).(rbacGrant)
	return grant, ok
}

// Principal returns only a Principal supplied by the authentication middleware.
func Principal(ctx context.Context) (iam.Principal, error) {
	principal, ok := iam.PrincipalFromContext(ctx)
	if !ok || strings.TrimSpace(principal.SubjectID) == "" {
		return iam.Principal{}, ErrUnauthenticated
	}
	return principal, nil
}

// RequireWorkspace asserts that the trusted Principal can access workspaceID.
func RequireWorkspace(ctx context.Context, workspaceID string) (iam.Principal, error) {
	principal, err := Principal(ctx)
	if err != nil {
		return iam.Principal{}, err
	}
	if strings.TrimSpace(workspaceID) == "" || !principal.CanAccessWorkspace(workspaceID) {
		return iam.Principal{}, ErrForbidden
	}
	return principal, nil
}

// RequireWorkspaceWriter 校验普通资源写权限，不授予工作区治理或平台管理权限。
func RequireWorkspaceWriter(ctx context.Context, workspaceID string) (iam.Principal, error) {
	principal, err := RequireWorkspace(ctx, workspaceID)
	if err != nil {
		return iam.Principal{}, err
	}
	if principal.CanWriteWorkspace(workspaceID) {
		return principal, nil
	}
	if grant, ok := grantFromContext(ctx); ok && grant.scope.Type == rbac.ScopeWorkspace && grant.scope.WorkspaceID == workspaceID && isWorkspaceWriteGrant(grant.permission) {
		return principal, nil
	}
	return iam.Principal{}, ErrForbidden
}

// RequireWorkspaceAdmin asserts an administrator membership for this specific
// Workspace. Platform system administrators remain authorized everywhere.
func RequireWorkspaceAdmin(ctx context.Context, workspaceID string) (iam.Principal, error) {
	principal, err := RequireWorkspace(ctx, workspaceID)
	if err != nil {
		return iam.Principal{}, err
	}
	if principal.HasRole(iam.RoleSystemAdmin) {
		return principal, nil
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == iam.WorkspaceAdmin {
			return principal, nil
		}
	}
	if grant, ok := grantFromContext(ctx); ok && grant.scope.Type == rbac.ScopeWorkspace && grant.scope.WorkspaceID == workspaceID && isWorkspaceAdminGrant(grant.permission) {
		return principal, nil
	}
	return iam.Principal{}, ErrForbidden
}

// HasPlatformGrant reports whether ctx carries a transport-verified platform RBAC grant.
func HasPlatformGrant(ctx context.Context) bool {
	grant, ok := grantFromContext(ctx)
	return ok && grant.scope.Type == rbac.ScopePlatform
}

// HasWorkspaceGrant reports whether ctx carries the exact transport-verified workspace RBAC grant.
func HasWorkspaceGrant(ctx context.Context, workspaceID string, perm rbac.Permission) bool {
	grant, ok := grantFromContext(ctx)
	return ok && grant.scope.Type == rbac.ScopeWorkspace && grant.scope.WorkspaceID == workspaceID && grant.permission == perm
}

// RequirePlatformOperator asserts the shared platform operational surface.
func RequirePlatformOperator(ctx context.Context) (iam.Principal, error) {
	principal, err := Principal(ctx)
	if err != nil {
		return iam.Principal{}, err
	}
	if principal.CanOperatePlatform() {
		return principal, nil
	}
	if grant, ok := grantFromContext(ctx); ok && grant.scope.Type == rbac.ScopePlatform {
		return principal, nil
	}
	return iam.Principal{}, ErrForbidden
}

func isWorkspaceAdminGrant(p rbac.Permission) bool {
	return p == rbac.PermWorkspaceSettingsManage ||
		p == rbac.PermWorkspaceMembersManage ||
		p == rbac.PermWorkspaceRolesManage ||
		p == rbac.PermWorkspaceSettingsRead
}

func isWorkspaceWriteGrant(p rbac.Permission) bool {
	switch p {
	case rbac.PermWorkflowFlowWrite,
		rbac.PermWorkflowFlowDeleteOwn,
		rbac.PermWorkflowFlowDeleteAny,
		rbac.PermWorkflowTaskCreate,
		rbac.PermWorkflowTaskExecute,
		rbac.PermWorkflowTaskDeleteOwn,
		rbac.PermWorkflowTaskDeleteAny,
		rbac.PermAgentEmployeeWrite,
		rbac.PermAgentEmployeeDeleteOwn,
		rbac.PermAgentEmployeeDeleteAny,
		rbac.PermAgentEmployeeTrainingManage,
		rbac.PermAgentManagedWrite,
		rbac.PermAgentManagedDeleteOwn,
		rbac.PermAgentManagedDeleteAny,
		rbac.PermAgentManagedGroupBindingMgmt,
		rbac.PermAutomationScheduleWrite,
		rbac.PermAutomationScheduleExecute,
		rbac.PermAutomationScheduleDeleteOwn,
		rbac.PermAutomationScheduleDeleteAny,
		rbac.PermKnowledgeBaseWrite,
		rbac.PermKnowledgeBaseDeleteOwn,
		rbac.PermKnowledgeBaseDeleteAny,
		rbac.PermKnowledgeSyncManage,
		rbac.PermKnowledgeQualityManage,
		rbac.PermConnectorCapabilityWrite,
		rbac.PermConnectorCapabilityDelOwn,
		rbac.PermConnectorCapabilityDelAny,
		rbac.PermEnvironmentProfileWrite,
		rbac.PermEnvironmentProfileDeleteOwn,
		rbac.PermEnvironmentProfileDeleteAny,
		rbac.PermEnvironmentCloudPCUse,
		rbac.PermEnvironmentCloudPCManageAny:
		return true
	default:
		return false
	}
}
