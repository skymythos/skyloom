package assetlibrary_test

import (
	"errors"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestWorkspaceMembersEditSharedResourcesButDeleteOnlyTheirOwn(t *testing.T) {
	for _, kind := range []assetlibrary.Kind{assetlibrary.KindAgent, assetlibrary.KindMCP, assetlibrary.KindFlow, assetlibrary.KindWorkNode} {
		for _, scope := range []assetlibrary.Scope{assetlibrary.ScopeWorkspace, assetlibrary.ScopePublic} {
			t.Run(string(kind)+"/"+string(scope), func(t *testing.T) {
				service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
				clock := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
				assetlibrary.SetNow(service, func() time.Time { return clock })
				author := principal("author", "workspace-a", identity.WorkspaceMember)
				content := memberResourceContent(t, kind)
				created, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{SaveCurrent: true, Kind: kind, Scope: scope, WorkspaceID: "workspace-a", Name: "member-resource", DisplayName: "Member resource", Content: content})
				if err != nil {
					t.Fatal(err)
				}
				member := principal("editor", "workspace-a", identity.WorkspaceMember)
				clock = clock.Add(time.Minute)
				edited, err := service.SaveDraft(t.Context(), member, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: scope, Content: content, ExpectedRevision: created.Revision})
				if err != nil || edited.AuthorUserID != author.SubjectID || !edited.CreatedAt.Equal(created.CreatedAt) || edited.UpdatedBy != member.SubjectID || !edited.UpdatedAt.Equal(clock) {
					t.Fatalf("other member edit audit = %#v, %v", edited, err)
				}
				for _, denied := range []identity.Principal{principal("author", "workspace-a", identity.WorkspaceViewer), principal("outsider", "workspace-b", identity.WorkspaceMember)} {
					if _, err = service.SaveDraft(t.Context(), denied, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: scope, Content: content, ExpectedRevision: edited.Revision}); !errors.Is(err, assetlibrary.ErrForbidden) {
						t.Fatalf("unauthorized edit by %s = %v", denied.SubjectID, err)
					}
				}
				saved, err := service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: scope, Content: content, ExpectedRevision: edited.Revision})
				if err != nil || saved.AuthorUserID != author.SubjectID {
					t.Fatalf("author save = %#v, %v", saved, err)
				}
				workspaceAdmin := principal("workspace-admin", "workspace-a", identity.WorkspaceAdmin)
				adminSaved, err := service.SaveDraft(t.Context(), workspaceAdmin, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: scope, Content: content, ExpectedRevision: saved.Revision})
				if err != nil || adminSaved.AuthorUserID != author.SubjectID {
					t.Fatalf("workspace admin save = %#v, %v", adminSaved, err)
				}
				platformAdmin := identity.Principal{SubjectID: "platform-admin", PlatformRole: identity.PlatformRoleAdmin}
				adminEdits, err := service.SaveDraft(t.Context(), platformAdmin, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: scope, Content: content, ExpectedRevision: adminSaved.Revision})
				if err != nil || adminEdits.AuthorUserID != author.SubjectID {
					t.Fatalf("platform admin save = %#v, %v", adminEdits, err)
				}
				outsider := principal("outsider", "workspace-b", identity.WorkspaceMember)
				request := assetlibrary.LifecycleRequest{DeleteSaved: true, AssetID: created.ID, Scope: scope, ExpectedRevision: adminEdits.Revision}
				if _, err = service.Unpublish(t.Context(), member, request); !errors.Is(err, assetlibrary.ErrForbidden) {
					t.Fatalf("other member unpublish = %v, want forbidden", err)
				}
				if err = service.DeleteDraft(t.Context(), member, request); !errors.Is(err, assetlibrary.ErrForbidden) {
					t.Fatalf("other member delete = %v, want forbidden", err)
				}
				if err = service.DeleteDraft(t.Context(), outsider, request); !errors.Is(err, assetlibrary.ErrForbidden) {
					t.Fatalf("outside workspace delete = %v", err)
				}
				if err = service.DeleteDraft(t.Context(), workspaceAdmin, request); err != nil {
					t.Fatal(err)
				}
				if _, err = service.Get(t.Context(), author, created.ID); !errors.Is(err, assetlibrary.ErrNotFound) {
					t.Fatalf("deleted resource = %v", err)
				}
			})
		}
	}
}

func TestResourceDeletionKeepsBuiltinAndWorkspaceBoundaries(t *testing.T) {
	owner := principal("author", "workspace-a", identity.WorkspaceMember)
	admin := identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin}
	for _, test := range []struct {
		name  string
		actor identity.Principal
		asset assetlibrary.Asset
		allow bool
	}{
		{name: "builtin owner", actor: owner, asset: assetlibrary.Asset{Builtin: true, Scope: assetlibrary.ScopeWorkspace, AuthorUserID: "author"}},
		{name: "builtin platform admin", actor: admin, asset: assetlibrary.Asset{Builtin: true, Scope: assetlibrary.ScopePublic}},
		{name: "anonymous unknown author", asset: assetlibrary.Asset{Scope: assetlibrary.ScopeWorkspace}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := assetlibrary.CanDelete(test.actor, test.asset); got != test.allow {
				t.Fatalf("delete authority = %v, want %v", got, test.allow)
			}
		})
	}
}

func memberResourceContent(t *testing.T, kind assetlibrary.Kind) []byte {
	t.Helper()
	switch kind {
	case assetlibrary.KindAgent:
		return validAgentCard(t)
	case assetlibrary.KindFlow:
		return flowArtifact("member-resource", "1.0.0", true)
	case assetlibrary.KindWorkNode:
		return workNodeArtifact("member-resource", "1.0.0", "Review the change.")
	default:
		return []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`)
	}
}

func TestViewerCannotEditOrPromoteWorkspaceAsset(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	content := memberResourceContent(t, assetlibrary.KindMCP)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "member-resource", DisplayName: "Tools", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	viewer := principal("owner", "workspace-a", identity.WorkspaceViewer)
	_, err = service.SaveDraft(t.Context(), viewer, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Content: content, ExpectedRevision: created.Revision})
	if !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("viewer saved workspace asset: %v", err)
	}
	_, err = service.Promote(t.Context(), viewer, assetlibrary.PromoteRequest{AssetID: created.ID, FromScope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a", Version: "1.0.0", Notes: "publish", ExpectedRevision: created.Revision})
	if !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("viewer promoted workspace asset: %v", err)
	}
}

func TestResourceCreationDoesNotGrantCrossWorkspaceAuthority(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	for _, actor := range []identity.Principal{
		principal("member", "workspace-b", identity.WorkspaceMember),
		principal("viewer", "workspace-a", identity.WorkspaceViewer),
		{WorkspaceIDs: []string{"workspace-a"}},
	} {
		_, err := service.Create(t.Context(), actor, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Name: "guarded", DisplayName: "Guarded", Content: memberResourceContent(t, assetlibrary.KindMCP)})
		if err == nil {
			t.Fatalf("unassigned actor created workspace resource: %#v", actor)
		}
	}
	platformAdmin := identity.Principal{SubjectID: "platform-admin", PlatformRole: identity.PlatformRoleAdmin}
	if _, err := service.Create(t.Context(), platformAdmin, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Name: "guarded", DisplayName: "Guarded", Content: memberResourceContent(t, assetlibrary.KindMCP)}); err != nil {
		t.Fatalf("platform admin create = %v", err)
	}
}
