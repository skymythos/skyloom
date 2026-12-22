package identity_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

func TestAuthorizerGrantsAllowNarrowReadWithoutWrite(t *testing.T) {
	ctx := context.Background()
	repo := identitytest.NewMemoryRepository()
	svc := identity.NewService(repo)
	ws := identity.Workspace{ID: "ws-grant", OrganizationID: identity.DefaultOrganizationID, Name: "Grant WS", Status: "active", Revision: 1}
	_ = repo.CreateWorkspace(ctx, ws)

	narrow := identity.Principal{
		SubjectID:    "u-narrow",
		Status:       identity.UserActive,
		PlatformRole: identity.PlatformRoleMember,
		Memberships:  []identity.Membership{{UserID: "u-narrow", WorkspaceID: ws.ID, Role: identity.WorkspaceViewer}},
	}

	if _, err := svc.GetWorkspaceSettings(ctx, narrow, ws.ID); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("expected ErrForbidden without grant, got %v", err)
	}
	readCtx := identity.WithAuthorizerGrant(ctx, identity.GrantWorkspaceSettingsRead, ws.ID)
	got, err := svc.GetWorkspaceSettings(readCtx, narrow, ws.ID)
	if err != nil || got.ID != ws.ID {
		t.Fatalf("expected GET ok with settings:read grant, got %+v err=%v", got, err)
	}
	if _, err = svc.UpdateWorkspaceSettings(readCtx, narrow, identity.UpdateWorkspaceInput{WorkspaceID: ws.ID, Name: "Nope", ExpectedRevision: 1}); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("expected UPDATE forbidden with only settings:read grant, got %v", err)
	}
	manageCtx := identity.WithAuthorizerGrant(ctx, identity.GrantWorkspaceSettingsManage, ws.ID)
	updated, err := svc.UpdateWorkspaceSettings(manageCtx, narrow, identity.UpdateWorkspaceInput{WorkspaceID: ws.ID, Name: "Updated", ExpectedRevision: 1})
	if err != nil || updated.Name != "Updated" {
		t.Fatalf("expected UPDATE ok with settings:manage grant, got %+v err=%v", updated, err)
	}

	if _, err = svc.ListPlatformUsers(ctx, narrow); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("expected ListPlatformUsers forbidden without grant, got %v", err)
	}
	if _, err = svc.ListPlatformUsers(identity.WithAuthorizerGrant(ctx, identity.GrantPlatformUsersRead, ""), narrow); err != nil {
		t.Fatalf("expected ListPlatformUsers ok with grant, got %v", err)
	}
}

func TestCanMaintainResourceContextRespectsDeleteScope(t *testing.T) {
	ctx := context.Background()
	admin := identity.Principal{
		SubjectID:    "u-admin",
		Status:       identity.UserActive,
		PlatformRole: identity.PlatformRoleMember,
		Memberships:  []identity.Membership{{UserID: "u-admin", WorkspaceID: "ws-1", Role: identity.WorkspaceAdmin}},
	}
	ownCtx := identity.WithDeleteScope(ctx, "ws-1", identity.DeleteScopeOwn)
	if identity.CanMaintainResourceContext(ownCtx, admin, "ws-1", "u-other") {
		t.Fatal("delete_own must deny deleting another user's resource even if legacy role is workspace_admin")
	}
	if !identity.CanMaintainResourceContext(ownCtx, admin, "ws-1", "u-admin") {
		t.Fatal("delete_own must allow deleting own resource")
	}
	viewer := identity.Principal{
		SubjectID:    "u-viewer",
		Status:       identity.UserActive,
		PlatformRole: identity.PlatformRoleMember,
		Memberships:  []identity.Membership{{UserID: "u-viewer", WorkspaceID: "ws-1", Role: identity.WorkspaceViewer}},
	}
	anyCtx := identity.WithDeleteScope(ctx, "ws-1", identity.DeleteScopeAny)
	if !identity.CanMaintainResourceContext(anyCtx, viewer, "ws-1", "u-other") {
		t.Fatal("delete_any must allow deleting any resource in scope")
	}
	if identity.CanMaintainResourceContext(anyCtx, viewer, "ws-2", "u-other") {
		t.Fatal("delete_any scoped to ws-1 must not apply to ws-2")
	}
}
