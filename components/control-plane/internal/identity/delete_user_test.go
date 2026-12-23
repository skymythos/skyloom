package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
	"time"
)

func TestDeleteUserRevokesAccessAndKeepsTombstone(t *testing.T) {
	repository, service, admin, workspaceID := bootstrapAdmin(t)
	actor, err := service.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	hash, err := identity.HashPassword("member password long enough")
	if err != nil {
		t.Fatal(err)
	}
	member := identity.User{ID: "00000000-0000-4000-8000-000000000092", Email: "deleted@example.com", DisplayName: "Former Member", Status: identity.UserActive, PasswordHash: hash, CreatedAt: now, UpdatedAt: now}
	if err = repository.CreateUser(t.Context(), member); err != nil {
		t.Fatal(err)
	}
	if err = repository.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: member.ID, Role: identity.PlatformRoleMember, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = repository.UpsertMembership(t.Context(), identity.Membership{UserID: member.ID, WorkspaceID: workspaceID, Role: identity.WorkspaceMember, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	link := identity.IdentityLink{OrganizationID: identity.DefaultOrganizationID, ConnectionID: "conn", Provider: "lark", ExternalTenantID: "tenant", Issuer: "issuer", Subject: "subject", UserID: member.ID, Status: "active", CreatedAt: now}
	if err = repository.CreateIdentityLink(t.Context(), link); err != nil {
		t.Fatal(err)
	}
	session := identity.Session{ID: "00000000-0000-4000-8000-000000000093", UserID: member.ID, TokenHash: []byte("hash"), CreatedAt: now, LastSeenAt: now, IdleExpires: now.Add(time.Hour), AbsoluteEnds: now.Add(time.Hour)}
	if err = repository.CreateSession(t.Context(), session); err != nil {
		t.Fatal(err)
	}
	login, err := service.Login(t.Context(), member.Email, "member password long enough")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := service.Authenticate(t.Context(), login.Token); !ok {
		t.Fatal("member session unavailable before delete")
	}
	beforeSnapshot, err := service.DataPlaneIdentitySnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteUser(t.Context(), actor, admin.ID); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("self delete error=%v", err)
	}
	if err = service.DeleteUser(t.Context(), identity.Principal{SubjectID: member.ID}, member.ID); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("non-admin delete error=%v", err)
	}
	if err = service.DeleteUser(t.Context(), actor, member.ID); err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteUser(t.Context(), actor, member.ID); err != nil {
		t.Fatalf("repeated delete error=%v", err)
	}
	stored, err := repository.FindUserByID(t.Context(), member.ID)
	if err != nil || stored.Status != identity.UserDeleted || stored.DeletedAt == nil || stored.DeletedBy != admin.ID {
		t.Fatalf("tombstone=%#v err=%v", stored, err)
	}
	if _, err = service.ResolveActivePrincipal(t.Context(), member.ID); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("principal error=%v", err)
	}
	if _, ok := service.Authenticate(t.Context(), login.Token); ok {
		t.Fatal("existing browser session survived delete")
	}
	if _, err = service.Login(t.Context(), member.Email, "member password long enough"); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("deleted account login error=%v", err)
	}
	afterSnapshot, err := service.DataPlaneIdentitySnapshot(t.Context())
	if err != nil || afterSnapshot.Revision == beforeSnapshot.Revision {
		t.Fatalf("identity snapshot did not change: before=%s after=%s err=%v", beforeSnapshot.Revision, afterSnapshot.Revision, err)
	}
	for _, user := range afterSnapshot.Users {
		if user.Subject == member.ID {
			t.Fatal("deleted user remained in data-plane snapshot")
		}
	}
	storedSession, err := repository.FindSessionByTokenHash(t.Context(), session.TokenHash)
	if err != nil || storedSession.RevokedAt == nil {
		t.Fatalf("session=%#v err=%v", storedSession, err)
	}
	if _, err = repository.FindIdentityLink(t.Context(), link.OrganizationID, link.ConnectionID, link.Provider, link.ExternalTenantID, link.Issuer, link.Subject); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("identity link error=%v", err)
	}
	if err = service.SetUserStatus(t.Context(), actor, member.ID, identity.UserActive); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("resurrection error=%v", err)
	}
	if err = repository.UpsertMembership(t.Context(), identity.Membership{UserID: member.ID, WorkspaceID: workspaceID, Role: identity.WorkspaceMember, CreatedAt: now}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("membership regrant error=%v", err)
	}
	if err = repository.CreateIdentityLink(t.Context(), identity.IdentityLink{OrganizationID: identity.DefaultOrganizationID, ConnectionID: "new", Provider: "lark", UserID: member.ID}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("rebind error=%v", err)
	}
	users, err := service.ListPlatformUsers(t.Context(), actor)
	if err != nil || len(users) != 1 {
		t.Fatalf("platform users=%#v err=%v", users, err)
	}
	count, err := repository.CountOrganizationMembers(t.Context(), identity.DefaultOrganizationID)
	if err != nil || count != 1 {
		t.Fatalf("member count=%d err=%v", count, err)
	}
	if _, err = repository.FindUserByEmail(t.Context(), member.Email); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("tombstone email must be released: %v", err)
	}
}
