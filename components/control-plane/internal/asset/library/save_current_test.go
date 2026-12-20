package assetlibrary_test

import (
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestCurrentSaveIsImmediatelyDiscoverableAndUsable(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
	reader := principal("reader", "workspace-b", identity.WorkspaceAdmin)
	content := []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "saved-tools", DisplayName: "Tools", WorkspaceID: "workspace-a", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if created.Scope != assetlibrary.ScopeWorkspace || created.LatestVersion == "" || created.HasDraftChanges || len(created.Releases) != 1 {
		t.Fatalf("created = %#v", created)
	}
	ref := automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: created.ID, Version: created.LatestVersion}
	if _, err = service.ResolveCapability(t.Context(), owner, "workspace-a", ref); err != nil {
		t.Fatalf("saved capability unavailable: %v", err)
	}
	public, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, DisplayName: "Saved Tools", Content: content, ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	ref.Version = public.LatestVersion
	found, err := service.Search(t.Context(), reader, assetlibrary.SearchRequest{Query: "Saved Tools", Kind: assetlibrary.KindMCP, WorkspaceID: "workspace-b"})
	if err != nil || found.Total != 1 || found.Assets[0].ID != public.ID {
		t.Fatalf("saved asset discovery = %#v, %v", found, err)
	}
	if _, err = service.ResolveCapability(t.Context(), reader, "workspace-b", ref); err != nil {
		t.Fatalf("public saved capability unavailable: %v", err)
	}
	if _, err = service.SaveDraft(t.Context(), reader, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopePublic, TargetScope: assetlibrary.ScopeWorkspace, Content: content, ExpectedRevision: public.Revision}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("outside workspace mutation = %v", err)
	}
	private, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopePublic, TargetScope: assetlibrary.ScopeWorkspace, Content: content, ExpectedRevision: public.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if private.ID != created.ID || private.MaintenanceWorkspaceID != "workspace-a" || private.OriginWorkspaceID != "workspace-a" {
		t.Fatalf("identity/authority changed: %#v", private)
	}
	if _, err = service.ResolveCapability(t.Context(), reader, "workspace-b", ref); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("old public snapshot bypassed current visibility: %v", err)
	}
	if _, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: content, ExpectedRevision: public.Revision}); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("stale save = %v", err)
	}
	if err = service.DeleteDraft(t.Context(), owner, assetlibrary.LifecycleRequest{DeleteSaved: true, AssetID: private.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: private.Revision}); err != nil {
		t.Fatalf("delete saved asset = %v", err)
	}
	if _, err = service.Get(t.Context(), owner, private.ID); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("deleted saved asset remained visible: %v", err)
	}
}

func TestCurrentTemplateSaveNeedsNoUserVersion(t *testing.T) {
	for _, kind := range []assetlibrary.Kind{assetlibrary.KindFlow, assetlibrary.KindWorkNode} {
		t.Run(string(kind), func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
			content := flowArtifact("current-template", "1.0.0", true)
			if kind == assetlibrary.KindWorkNode {
				content = workNodeArtifact("current-template", "1.0.0", "Review the change.")
			}
			created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: kind, Name: "current-template", DisplayName: "Template", WorkspaceID: "workspace-a", Content: content})
			if err != nil {
				t.Fatal(err)
			}
			saved, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: content, ExpectedRevision: created.Revision})
			if err != nil || saved.LatestVersion == created.LatestVersion || saved.HasDraftChanges {
				t.Fatalf("save = %#v, %v", saved, err)
			}
		})
	}
}

func TestOtherMembersCanChangeSavedResourceVisibilityWithoutTakingOwnership(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
	content := []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "guarded-tools", DisplayName: "Tools", WorkspaceID: "workspace-a", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	member := principal("member", "workspace-a", identity.WorkspaceMember)
	public, err := service.SaveDraft(t.Context(), member, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, Content: content, ExpectedRevision: created.Revision})
	if err != nil || public.Scope != assetlibrary.ScopePublic || public.AuthorUserID != owner.SubjectID || public.UpdatedBy != member.SubjectID {
		t.Fatalf("other member visibility save = %#v, %v", public, err)
	}
	public, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopePublic, TargetScope: assetlibrary.ScopePublic, Content: content, ExpectedRevision: public.Revision})
	if err != nil || public.Scope != assetlibrary.ScopePublic || public.MaintenanceWorkspaceID != "workspace-a" || public.AuthorUserID != owner.SubjectID {
		t.Fatalf("admin visibility save = %#v, %v", public, err)
	}
}

func TestCurrentTemplateCanSaveIncompleteContentWithoutClaimingUsability(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindFlow, Name: "incomplete", DisplayName: "Incomplete", WorkspaceID: "workspace-a", Content: flowArtifact("incomplete", "1.0.0", false)})
	if err != nil || created.ID == "" || created.LatestVersion != "" || len(created.Releases) != 0 {
		t.Fatalf("incomplete create = %#v, %v", created, err)
	}
	valid, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: flowArtifact("incomplete", "1.0.0", true), ExpectedRevision: created.Revision})
	if err != nil || valid.LatestVersion == "" {
		t.Fatalf("complete save = %#v, %v", valid, err)
	}
	incomplete, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: valid.ID, Scope: assetlibrary.ScopeWorkspace, Content: flowArtifact("incomplete", "1.0.0", false), ExpectedRevision: valid.Revision})
	if err != nil || incomplete.LatestVersion != "" || len(incomplete.Releases) != 1 {
		t.Fatalf("incomplete save lost history or claims usability = %#v, %v", incomplete, err)
	}
}

func TestCurrentSkillUploadIsUsableWithoutPublishing(t *testing.T) {
	service, _ := packageService(t)
	owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindSkill, Name: "e2e-mark", DisplayName: "Mark", WorkspaceID: "workspace-a", Content: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := service.UploadPackage(t.Context(), owner, assetlibrary.UploadPackageRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Archive: skillZIP(t), ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	ref := automation.CapabilityRef{Kind: automation.CapabilitySkill, AssetID: saved.ID, Version: saved.LatestVersion}
	resolved, err := service.ResolveCapability(t.Context(), owner, "workspace-a", ref)
	if err != nil || resolved.Digest == "" || resolved.Name != "e2e-mark" {
		t.Fatalf("saved Skill = %#v, %v", resolved, err)
	}
}
