package authz

import (
	"context"
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestRequireWorkspaceReadsOnlyTrustedPrincipal(t *testing.T) {
	ctx := identityContext(identity.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-a"}})
	principal, err := RequireWorkspace(ctx, "workspace-a")
	if err != nil || principal.SubjectID != "user-1" {
		t.Fatalf("principal = %#v, err = %v", principal, err)
	}
	if _, err := RequireWorkspace(ctx, "workspace-b"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-workspace error = %v", err)
	}
	if _, err := RequireWorkspace(context.Background(), "workspace-a"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("missing principal error = %v", err)
	}
}

func TestRequireWorkspaceAdminRequiresMembershipRoleForWorkspace(t *testing.T) {
	ctx := identityContext(identity.Principal{
		SubjectID: "user-1",
		Roles:     []identity.Role{identity.RoleWorkspaceAdmin},
		Memberships: []identity.Membership{
			{WorkspaceID: "workspace-a", Role: identity.WorkspaceAdmin},
			{WorkspaceID: "workspace-b", Role: identity.WorkspaceMember},
		},
	})
	if _, err := RequireWorkspaceAdmin(ctx, "workspace-a"); err != nil {
		t.Fatalf("workspace admin: %v", err)
	}
	if _, err := RequireWorkspaceAdmin(ctx, "workspace-b"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("workspace member received admin access: %v", err)
	}
}

func TestRequirePlatformOperator(t *testing.T) {
	ctx := identityContext(identity.Principal{SubjectID: "ops", Roles: []identity.Role{identity.RolePlatformOperations}})
	if _, err := RequirePlatformOperator(ctx); err != nil {
		t.Fatalf("operator: %v", err)
	}
}

func TestRequireWorkspaceWriterKeepsAdministrativeBoundary(t *testing.T) {
	for _, role := range []identity.WorkspaceRole{identity.WorkspaceMember, identity.WorkspaceAdmin, identity.WorkspaceViewer} {
		t.Run(string(role), func(t *testing.T) {
			ctx := identityContext(identity.Principal{SubjectID: "user", Memberships: []identity.Membership{{WorkspaceID: "team", Role: role}}})
			_, err := RequireWorkspaceWriter(ctx, "team")
			if role == identity.WorkspaceViewer {
				if !errors.Is(err, ErrForbidden) {
					t.Fatalf("viewer write = %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if _, err = RequireWorkspaceWriter(ctx, "other"); !errors.Is(err, ErrForbidden) {
				t.Fatalf("outside workspace write = %v", err)
			}
			if role != identity.WorkspaceMember {
				return
			}
			if _, err = RequireWorkspaceAdmin(ctx, "team"); !errors.Is(err, ErrForbidden) {
				t.Fatalf("member governance = %v", err)
			}
		})
	}
	if _, err := RequireWorkspaceWriter(context.Background(), "team"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("unauthenticated write = %v", err)
	}
}

func identityContext(principal identity.Principal) context.Context {
	return identity.WithPrincipal(context.Background(), principal)
}
