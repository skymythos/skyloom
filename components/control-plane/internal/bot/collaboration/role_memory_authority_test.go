package collaboration_test

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
)

type stubAuthoritySessions struct {
	session collaboration.Session
}

func (s stubAuthoritySessions) GetSession(context.Context, string) (collaboration.Session, error) {
	return s.session, nil
}

type stubAuthorityPrincipals struct {
	principal identity.Principal
}

func (s stubAuthorityPrincipals) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return s.principal, nil
}

type stubAuthorityUsers struct {
	user identity.User
}

func (s stubAuthorityUsers) FindUserByID(context.Context, string) (identity.User, error) {
	return s.user, nil
}

type stubAuthorityWorkspaces struct{}

func (stubAuthorityWorkspaces) CanUseWorkspaceOrganization(context.Context, string) error {
	return nil
}

type stubAuthorityMarketplace struct {
	assets map[string]assetlibrary.Asset
	err    error
}

func (s stubAuthorityMarketplace) Get(_ context.Context, _ identity.Principal, id string) (assetlibrary.Asset, error) {
	if s.err != nil {
		return assetlibrary.Asset{}, s.err
	}
	asset, ok := s.assets[id]
	if !ok {
		return assetlibrary.Asset{}, assetlibrary.ErrNotFound
	}
	return asset, nil
}

func (stubAuthorityMarketplace) List(context.Context, identity.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error) {
	return nil, nil
}

type stubAuthorityConversations struct{}

func (stubAuthorityConversations) ResolveConversationScope(_ context.Context, p identity.Principal, ws, conv string) (collaboration.ConversationScope, error) {
	return collaboration.ConversationScope{
		OwnerUserID:    p.SubjectID,
		WorkspaceID:    ws,
		ConversationID: conv,
		Audience:       collaboration.ConversationAudienceOwnerPrivate,
	}, nil
}

type stubAuthorityProjects struct{}

func (stubAuthorityProjects) AuthorizeProject(context.Context, identity.Principal, string, string) error {
	return nil
}

func TestRoleMemoryAuthorityAllowsActiveEmployeesWithoutMarketplaceAsset(t *testing.T) {
	owner := identity.Principal{SubjectID: "alice", Status: identity.UserActive, WorkspaceIDs: []string{"ws-1"}}
	authority, err := collaboration.NewRoleMemoryAuthority(collaboration.RoleMemoryAuthorityConfig{
		Sessions:      stubAuthoritySessions{},
		Principals:    stubAuthorityPrincipals{principal: owner},
		Users:         stubAuthorityUsers{user: identity.User{ID: "alice", Status: identity.UserActive}},
		Workspaces:    stubAuthorityWorkspaces{},
		Marketplace:   stubAuthorityMarketplace{},
		Conversations: stubAuthorityConversations{},
		Projects:      stubAuthorityProjects{},
	})
	if err != nil {
		t.Fatalf("NewRoleMemoryAuthority: %v", err)
	}

	// Without employee resolver, non-marketplace employee IDs remain forbidden.
	prefScope := rolememory.Scope{
		AgentID:  "emp-copy-1",
		Kind:     rolememory.KindPreference,
		Audience: rolememory.Audience{Kind: rolememory.AudienceUser, ID: "alice"},
	}
	if err := authority.AuthorizeRoleMemory(t.Context(), owner, rolememory.ActionRead, prefScope); !errors.Is(err, rolememory.ErrForbidden) {
		t.Fatalf("expected forbidden before setting employee resolver, got %v", err)
	}

	depErr := errors.New("db down")
	if err := authority.SetEmployeeResolver(func(_ context.Context, _ identity.Principal, ws, id string) (collaboration.AgentLock, error) {
		switch id {
		case "emp-copy-1", "emp-hired-ro":
			return collaboration.AgentLock{IdentitySource: "employee", AssetID: id, WorkspaceID: ws}, nil
		case "emp-retired":
			return collaboration.AgentLock{}, employee.ErrNotReady
		case "emp-forbidden":
			return collaboration.AgentLock{}, employee.ErrForbidden
		case "emp-missing":
			return collaboration.AgentLock{}, collaboration.ErrNotFound
		case "emp-dep-err":
			return collaboration.AgentLock{}, depErr
		default:
			return collaboration.AgentLock{IdentitySource: "temporary", AssetID: id}, nil
		}
	}); err != nil {
		t.Fatalf("SetEmployeeResolver: %v", err)
	}

	for _, id := range []string{"emp-copy-1", "emp-hired-ro"} {
		for _, scope := range []rolememory.Scope{
			{AgentID: id, Kind: rolememory.KindPreference, Audience: rolememory.Audience{Kind: rolememory.AudienceUser, ID: "alice"}},
			{AgentID: id, Kind: rolememory.KindBusiness, WorkspaceID: "ws-1", Audience: rolememory.Audience{Kind: rolememory.AudienceUser, ID: "alice"}},
		} {
			if err := authority.AuthorizeRoleMemory(t.Context(), owner, rolememory.ActionRead, scope); err != nil {
				t.Fatalf("expected active employee %q scope %+v allowed, got %v", id, scope, err)
			}
		}
	}

	for _, id := range []string{"emp-retired", "emp-forbidden", "emp-missing", "temp-1"} {
		scope := rolememory.Scope{AgentID: id, Kind: rolememory.KindBusiness, WorkspaceID: "ws-1", Audience: rolememory.Audience{Kind: rolememory.AudienceUser, ID: "alice"}}
		if err := authority.AuthorizeRoleMemory(t.Context(), owner, rolememory.ActionRead, scope); !errors.Is(err, rolememory.ErrForbidden) {
			t.Fatalf("expected %q forbidden, got %v", id, err)
		}
	}

	depScope := rolememory.Scope{AgentID: "emp-dep-err", Kind: rolememory.KindBusiness, WorkspaceID: "ws-1", Audience: rolememory.Audience{Kind: rolememory.AudienceUser, ID: "alice"}}
	if err := authority.AuthorizeRoleMemory(t.Context(), owner, rolememory.ActionRead, depScope); !errors.Is(err, depErr) {
		t.Fatalf("expected dependency error propagated, got %v", err)
	}
}
