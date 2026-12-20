// Package authz reads the trusted Principal installed by authentication
// middleware and performs transport-level authorization assertions.
package authz

import (
	"context"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrForbidden       = errors.New("forbidden")
)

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
	if !principal.CanWriteWorkspace(workspaceID) {
		return iam.Principal{}, ErrForbidden
	}
	return principal, nil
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
	return iam.Principal{}, ErrForbidden
}

// RequirePlatformOperator asserts the shared platform operational surface.
func RequirePlatformOperator(ctx context.Context) (iam.Principal, error) {
	principal, err := Principal(ctx)
	if err != nil {
		return iam.Principal{}, err
	}
	if !principal.CanOperatePlatform() {
		return iam.Principal{}, ErrForbidden
	}
	return principal, nil
}
