package application

import (
	"context"
	"errors"
	"testing"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type groupCurrentPrincipals struct {
	groupIMIdentityFixture
	users map[string]iam.Principal
}

func (p groupCurrentPrincipals) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	value, ok := p.users[id]
	if !ok {
		return iam.Principal{}, iam.ErrNotFound
	}
	return value, nil
}

func addSandboxGroupMember(t *testing.T, f *groupExecutionFixture, user string, writable bool) iam.Principal {
	t.Helper()
	p := iam.Principal{SubjectID: user, Status: iam.UserActive, WorkspaceIDs: []string{"workspace"}}
	g, err := f.service.Get(t.Context(), f.p, f.g.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.service.SetMember(t.Context(), f.p, groups.MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: groups.Member{UserID: user, WorkspaceID: "workspace", Read: true, Write: writable, HistoryFrom: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGroupSandboxAuthorizationUsesCurrentHumanAndMembership(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	reader := addSandboxGroupMember(t, f, "reader", false)
	principals := groupCurrentPrincipals{users: map[string]iam.Principal{f.p.SubjectID: f.p, reader.SubjectID: reader}}
	authority := groupSandboxAuthorization{groups: f.service, principals: principals}
	if err := authority.RequireMember(t.Context(), f.g.ID, f.p.SubjectID); err != nil {
		t.Fatal(err)
	}
	if err := authority.RequireMember(t.Context(), f.g.ID, reader.SubjectID); !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("read-only member executed: %v", err)
	}
	if err := authority.RequireMember(t.Context(), "missing", f.p.SubjectID); err == nil {
		t.Fatal("unknown group authorized")
	}
	for _, bad := range []iam.Principal{{SubjectID: "other", Status: iam.UserActive}, {SubjectID: "owner", Status: iam.UserSuspended}, {SubjectID: "owner", Status: iam.UserActive, Kind: iam.UserKindService}} {
		principals.users[f.p.SubjectID] = bad
		assertGroupPrincipalDenied(t, authority, f.g.ID, f.p.SubjectID)
	}
	delete(principals.users, f.p.SubjectID)
	assertGroupPrincipalDenied(t, authority, f.g.ID, f.p.SubjectID)
}

func assertGroupPrincipalDenied(t *testing.T, authority groupSandboxAuthorization, groupID, user string) {
	t.Helper()
	for _, call := range []func() error{
		func() error { return authority.RequireMember(t.Context(), groupID, user) },
		func() error { return authority.ClaimAdministrator(t.Context(), groupID, user) },
		func() error { return authority.RequireAdministrator(t.Context(), groupID, user) },
		func() error { return authority.TransferAdministrator(t.Context(), groupID, user, user) },
	} {
		if err := call(); !errors.Is(err, groups.ErrForbidden) {
			t.Fatalf("invalid current principal authorized: %v", err)
		}
	}
}

func TestGroupSandboxAdministratorTransferDoesNotChangeExecutionIdentity(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	next := addSandboxGroupMember(t, f, "next", true)
	principals := groupCurrentPrincipals{users: map[string]iam.Principal{f.p.SubjectID: f.p, next.SubjectID: next}}
	authority := groupSandboxAuthorization{groups: f.service, principals: principals}
	if err := authority.RequireAdministrator(t.Context(), f.g.ID, f.p.SubjectID); err != nil {
		t.Fatal(err)
	}
	if err := authority.RequireAdministrator(t.Context(), "missing", f.p.SubjectID); err == nil {
		t.Fatal("missing group has administrator")
	}
	if err := authority.TransferAdministrator(t.Context(), f.g.ID, f.p.SubjectID, "inactive"); !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("inactive successor: %v", err)
	}
	if err := authority.TransferAdministrator(t.Context(), f.g.ID, f.p.SubjectID, next.SubjectID); err != nil {
		t.Fatal(err)
	}
	if err := authority.RequireAdministrator(t.Context(), f.g.ID, f.p.SubjectID); !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("former administrator retained authority: %v", err)
	}
	if err := authority.ClaimAdministrator(t.Context(), f.g.ID, f.p.SubjectID); err != nil {
		t.Fatal(err)
	}
	if err := authority.RequireAdministrator(t.Context(), f.g.ID, next.SubjectID); err != nil {
		t.Fatal(err)
	}
	if err := authority.RequireDissolved(t.Context(), f.g.ID); err == nil {
		t.Fatal("administrator transfer implied dissolution")
	}
}

func TestGroupIMAdministratorTransferRechecksBothRealPeople(t *testing.T) {
	t.Parallel()
	bridge, g, owner, bootstrap := groupIMFixture(t)
	channel := groups.Channel{NamespaceID: groups.ChannelNamespace(bootstrap.Provider, bootstrap.OrganizationID, bootstrap.TenantID), Provider: bootstrap.Provider, InstallationID: groupChatInstallation(bootstrap), ExternalGroupID: "im-group"}
	if err := bridge.groups.BindChannel(t.Context(), owner, g.ID, channel); err != nil {
		t.Fatal(err)
	}
	next := iam.Principal{SubjectID: "next", Status: iam.UserActive, WorkspaceIDs: []string{"workspace"}}
	if _, err := bridge.groups.SetMember(t.Context(), owner, groups.MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: groups.Member{UserID: next.SubjectID, WorkspaceID: "workspace", Read: true, Write: true, HistoryFrom: 1}}); err != nil {
		t.Fatal(err)
	}
	principals := groupCurrentPrincipals{users: map[string]iam.Principal{owner.SubjectID: owner, next.SubjectID: next}}
	bridge.identity = principals
	if err := bridge.transferAdministrator(t.Context(), bootstrap, owner, "missing-chat", owner.SubjectID); err == nil {
		t.Fatal("unknown channel accepted")
	}
	if err := bridge.transferAdministrator(t.Context(), bootstrap, owner, "im-group", "missing-user"); !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("unresolved successor accepted: %v", err)
	}
	if err := bridge.transferAdministrator(t.Context(), bootstrap, owner, "im-group", next.SubjectID); err != nil {
		t.Fatal(err)
	}
	principals.users[owner.SubjectID] = iam.Principal{SubjectID: "someone-else", Status: iam.UserActive}
	if err := bridge.transferAdministrator(t.Context(), bootstrap, owner, "im-group", owner.SubjectID); !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("substituted identity transferred group %s: %v", g.ID, err)
	}
}
