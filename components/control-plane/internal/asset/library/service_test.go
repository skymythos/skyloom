package assetlibrary_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestAgentCanPublishNewVersionsInWorkspaceAndPublicWithoutChangingScope(t *testing.T) {
	repository := &recordingAssetRepository{Repository: assetlibrarytest.NewMemoryRepository()}
	service, _ := assetlibrary.New(repository)
	_ = service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
		return nil
	}))
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "release-agent", DisplayName: "Release Agent", Content: agentCardVersion(t, "1.0.0")})
	if err != nil {
		t.Fatal(err)
	}
	workspaceAsset, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "workspace", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	workspaceDraft, err := service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: agentCardVersion(t, "1.1.0"), ExpectedRevision: workspaceAsset.Revision})
	if err != nil {
		t.Fatal(err)
	}
	workspaceRelease, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.1.0", Notes: "workspace update", ExpectedRevision: workspaceDraft.Revision})
	if err != nil || workspaceRelease.Scope != assetlibrary.ScopeWorkspace || len(workspaceRelease.Releases) != 2 || workspaceRelease.LatestVersion != "1.1.0" {
		t.Fatalf("workspace release = %#v, err=%v", workspaceRelease, err)
	}
	publicAsset, err := service.Promote(t.Context(), author, assetlibrary.PromoteRequest{AssetID: created.ID, FromScope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, Version: "1.2.0", Notes: "public", ExpectedRevision: workspaceRelease.Revision})
	if err != nil {
		t.Fatal(err)
	}
	publicDraft, err := service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopePublic, Content: agentCardVersion(t, "2.0.0"), ExpectedRevision: publicAsset.Revision})
	if err != nil {
		t.Fatal(err)
	}
	publicRelease, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopePublic, Version: "2.0.0", Notes: "public update", ExpectedRevision: publicDraft.Revision})
	if err != nil || publicRelease.Scope != assetlibrary.ScopePublic || publicRelease.MaintenanceWorkspaceID != "workspace-a" || len(publicRelease.Releases) != 4 || publicRelease.LatestVersion != "2.0.0" {
		t.Fatalf("public release = %#v, err=%v", publicRelease, err)
	}
	if repository.action != "release.published" {
		t.Fatalf("publish audit action = %q", repository.action)
	}
}

type recordingAssetRepository struct {
	assetlibrary.Repository
	action string
}

func (r *recordingAssetRepository) Save(ctx context.Context, value assetlibrary.Asset, expectedRevision uint64, action string) (assetlibrary.Asset, error) {
	r.action = action
	return r.Repository.Save(ctx, value, expectedRevision, action)
}

func TestAgentPublishEnforcesMaintenanceCASScopeAndCardVersion(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, _ := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "guarded-agent", DisplayName: "Guarded Agent", Content: agentCardVersion(t, "1.0.0")})
	workspaceAsset, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "workspace", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: agentCardVersion(t, "1.1.0"), ExpectedRevision: workspaceAsset.Revision})
	if err != nil {
		t.Fatal(err)
	}
	other := principal("other", "workspace-b", identity.WorkspaceMember)
	if _, err = service.Publish(t.Context(), other, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.1.0", Notes: "denied", ExpectedRevision: draft.Revision}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("ordinary member error = %v", err)
	}
	if _, err = service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.1.0", Notes: "stale", ExpectedRevision: workspaceAsset.Revision}); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("stale revision error = %v", err)
	}
	if _, err = service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.2.0", Notes: "mismatch", ExpectedRevision: draft.Revision}); !errors.Is(err, assetlibrary.ErrInvalidAgentCard) {
		t.Fatalf("card version mismatch error = %v", err)
	}
	published, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.1.0", Notes: "valid", ExpectedRevision: draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.1.0", Notes: "duplicate", ExpectedRevision: published.Revision}); !errors.Is(err, assetlibrary.ErrVersionExists) {
		t.Fatalf("duplicate version error = %v", err)
	}
}

func agentCardVersion(t *testing.T, version string) []byte {
	t.Helper()
	return []byte(strings.Replace(string(validAgentCard(t)), `"version":"2.4.1"`, `"version":"`+version+`"`, 1))
}

func TestWorkspacePromotionMovesTheOnlyWritableAuthority(t *testing.T) {
	repository := assetlibrarytest.NewMemoryRepository()
	service, err := assetlibrary.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	assetlibrary.SetNow(service, func() time.Time { return time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC) })
	author := principal("author", "workspace-a", identity.WorkspaceMember)

	created, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "release-flow", DisplayName: "Release Flow", Content: flowArtifact("release-flow", "1.0.0", true)})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Scope != assetlibrary.ScopeWorkspace || created.AuthorUserID != author.SubjectID || created.Revision != 1 || created.Draft == nil || created.Draft.Revision != 1 {
		t.Fatalf("created asset = %#v", created)
	}

	promoted, err := service.Promote(t.Context(), author, assetlibrary.PromoteRequest{AssetID: created.ID, FromScope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a", Version: "1.0.0", Notes: "initial public release", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if promoted.ID != created.ID || promoted.Scope != assetlibrary.ScopePublic || promoted.OriginWorkspaceID != "workspace-a" || promoted.MaintenanceWorkspaceID != "workspace-a" || promoted.Revision != 2 || promoted.Draft == nil || promoted.Draft.Revision != 2 {
		t.Fatalf("promoted asset = %#v", promoted)
	}
	if len(promoted.Releases) != 1 || promoted.Releases[0].Version != "1.0.0" || promoted.Releases[0].Scope != assetlibrary.ScopePublic || promoted.Releases[0].Digest == "" {
		t.Fatalf("promoted releases = %#v", promoted.Releases)
	}

	_, err = service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"nodes":[]}`), ExpectedRevision: promoted.Revision})
	if !errors.Is(err, assetlibrary.ErrStaleScope) {
		t.Fatalf("old workspace write error = %v", err)
	}
}

func TestPromotedAssetKeepsAdministratorAndAuthorAuthority(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, _ := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindWorkNode, Name: "review", DisplayName: "Review", Content: workNodeArtifact("review", "1.0.0", "Review the change.")})
	promoted, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "publish", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}

	tl := principal("tl", "workspace-a", identity.WorkspaceAdmin)
	updated, err := service.SaveDraft(t.Context(), tl, assetlibrary.SaveDraftRequest{AssetID: promoted.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"prompt":"review carefully"}`), ExpectedRevision: promoted.Revision})
	if err != nil || updated.Revision != promoted.Revision+1 || updated.Draft == nil || updated.Draft.UpdatedBy != tl.SubjectID {
		t.Fatalf("TL update = %#v, %v", updated, err)
	}

	member := principal("member", "workspace-a", identity.WorkspaceMember)
	memberUpdate, err := service.SaveDraft(t.Context(), member, assetlibrary.SaveDraftRequest{AssetID: promoted.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"prompt":"replace"}`), ExpectedRevision: updated.Revision})
	if err != nil || memberUpdate.AuthorUserID != author.SubjectID || memberUpdate.UpdatedBy != member.SubjectID {
		t.Fatalf("other member update = %#v, %v", memberUpdate, err)
	}

	authorUpdate, err := service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: promoted.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"prompt":"author"}`), ExpectedRevision: memberUpdate.Revision})
	if err != nil || authorUpdate.Draft == nil || authorUpdate.Draft.UpdatedBy != author.SubjectID {
		t.Fatalf("author update = %#v, %v", authorUpdate, err)
	}

	formerAuthor := identity.Principal{SubjectID: author.SubjectID}
	_, err = service.SaveDraft(t.Context(), formerAuthor, assetlibrary.SaveDraftRequest{AssetID: promoted.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"prompt":"former"}`), ExpectedRevision: authorUpdate.Revision})
	if !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("former author update error = %v", err)
	}
}

func TestPublicPromotionKeepsWorkspaceMaintenanceAndGlobalSemVer(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, _ := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "safe-review", DisplayName: "Safe Review", Content: []byte(`{"mcpServers":{"safe-review":{"url":"https://mcp.example/review"}}}`)})
	workspaceAsset, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "workspace", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	tl := principal("tl", "workspace-a", identity.WorkspaceAdmin)
	publicAsset, err := service.Promote(t.Context(), tl, assetlibrary.PromoteRequest{AssetID: created.ID, FromScope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, Version: "1.1.0", Notes: "public", ExpectedRevision: workspaceAsset.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if publicAsset.Scope != assetlibrary.ScopePublic || publicAsset.MaintenanceWorkspaceID != "workspace-a" || publicAsset.OriginWorkspaceID != "workspace-a" || len(publicAsset.Releases) != 2 || publicAsset.LatestVersion != "1.1.0" {
		t.Fatalf("public asset = %#v", publicAsset)
	}

	otherTL := principal("other-tl", "workspace-b", identity.WorkspaceAdmin)
	_, err = service.SaveDraft(t.Context(), otherTL, assetlibrary.SaveDraftRequest{AssetID: publicAsset.ID, Scope: assetlibrary.ScopePublic, Content: []byte(`{"mcpServers":{"safe-review":{"url":"https://mcp.example/other"}}}`), ExpectedRevision: publicAsset.Revision})
	if !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("other Workspace update error = %v", err)
	}

	_, err = service.Promote(t.Context(), tl, assetlibrary.PromoteRequest{AssetID: created.ID, FromScope: assetlibrary.ScopePublic, TargetScope: assetlibrary.ScopePublic, Version: "1.1.0", Notes: "overwrite", ExpectedRevision: publicAsset.Revision})
	if !errors.Is(err, assetlibrary.ErrInvalidTransition) {
		t.Fatalf("same-scope promotion error = %v", err)
	}
}

func TestDraftCASAndScopeLists(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "issue-search", DisplayName: "Issue Search", Content: []byte(`{"mcpServers":{"issue-search":{"url":"https://mcp.example/search"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"mcpServers":{"issue-search":{"url":"https://mcp.example/v2"}}}`), ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"mcpServers":{"issue-search":{"url":"https://mcp.example/stale"}}}`), ExpectedRevision: created.Revision})
	if !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("stale update error = %v", err)
	}
	items, err := service.List(t.Context(), author, assetlibrary.ListRequest{WorkspaceID: "workspace-a", Scope: assetlibrary.ScopeWorkspace})
	if err != nil || len(items) != 1 || items[0].ID != created.ID || items[0].Revision != first.Revision {
		t.Fatalf("workspace list = %#v, %v", items, err)
	}
	other := principal("other", "workspace-a", identity.WorkspaceMember)
	otherItems, err := service.List(t.Context(), other, assetlibrary.ListRequest{WorkspaceID: "workspace-a", Scope: assetlibrary.ScopeWorkspace})
	if err != nil || len(otherItems) != 1 || otherItems[0].ID != created.ID {
		t.Fatalf("member workspace list = %#v, %v", otherItems, err)
	}
}

func TestListRejectsUnknownKindFilter(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	_, err := service.List(t.Context(), principal("author", "workspace-a", identity.WorkspaceMember), assetlibrary.ListRequest{WorkspaceID: "workspace-a", Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.Kind("unknown")})
	if !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("list error = %v, want ErrInvalid", err)
	}
}

func TestAssetLifecycleDeleteDiscardAndUnpublish(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	author := principal("author", "workspace-a", identity.WorkspaceAdmin)
	draft, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "temporary", DisplayName: "Temporary", Content: []byte(`{"value":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteDraft(t.Context(), author, assetlibrary.LifecycleRequest{AssetID: draft.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Get(t.Context(), author, draft.ID); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("deleted Get error = %v", err)
	}
	if values, listErr := service.List(t.Context(), author, assetlibrary.ListRequest{WorkspaceID: "workspace-a", Scope: assetlibrary.ScopeWorkspace}); listErr != nil || len(values) != 0 {
		t.Fatalf("deleted list = %#v, %v", values, listErr)
	}
	recreated, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "temporary", DisplayName: "Temporary Again", Content: []byte(`{"value":2}`)})
	if err != nil || recreated.ID == draft.ID {
		t.Fatalf("recreated = %#v, %v", recreated, err)
	}

	created, _ := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "published", DisplayName: "Published", Content: flowArtifact("published", "1.0.0", true)})
	published, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: published.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"b":3,"a":1}`), ExpectedRevision: published.Revision})
	if err != nil || !changed.HasDraftChanges {
		t.Fatalf("changed = %#v, %v", changed, err)
	}
	discarded, err := service.DiscardDraft(t.Context(), author, assetlibrary.LifecycleRequest{AssetID: changed.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: changed.Revision})
	if err != nil || discarded.HasDraftChanges || discarded.Draft == nil || !assetlibrary.JSONBytesEqual(discarded.Draft.Content, discarded.Releases[0].Content) {
		t.Fatalf("discarded = %#v, %v", discarded, err)
	}
	if err = service.DeleteDraft(t.Context(), author, assetlibrary.LifecycleRequest{AssetID: discarded.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: discarded.Revision}); !errors.Is(err, assetlibrary.ErrInvalidTransition) {
		t.Fatalf("published delete error = %v", err)
	}
	unpublished, err := service.Unpublish(t.Context(), author, assetlibrary.LifecycleRequest{AssetID: discarded.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: discarded.Revision})
	if err != nil || unpublished.Status != assetlibrary.StatusUnpublished || len(unpublished.Releases) != 1 {
		t.Fatalf("unpublished = %#v, %v", unpublished, err)
	}
	if _, err = service.Get(t.Context(), author, unpublished.ID); err != nil {
		t.Fatalf("management Get = %v", err)
	}
	if _, err = service.GetActive(t.Context(), author, unpublished.ID); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("active Get error = %v", err)
	}
	if values, listErr := service.List(t.Context(), author, assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a"}); listErr != nil || len(values) != 1 || values[0].ID != recreated.ID {
		t.Fatalf("unpublished list = %#v, %v", values, listErr)
	}
	if _, err = service.DiscardDraft(t.Context(), author, assetlibrary.LifecycleRequest{AssetID: unpublished.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: unpublished.Revision}); err != nil {
		t.Fatalf("unpublished draft remains maintainable: %v", err)
	}
}

func TestAssetLifecycleRequiresMaintenanceScopeAndRevision(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, _ := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "guarded", DisplayName: "Guarded", Content: []byte(`{"value":1}`)})
	other := principal("other", "workspace-a", identity.WorkspaceMember)
	if err := service.DeleteDraft(t.Context(), other, assetlibrary.LifecycleRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("permission error = %v", err)
	}
	if err := service.DeleteDraft(t.Context(), author, assetlibrary.LifecycleRequest{AssetID: created.ID, Scope: assetlibrary.ScopePublic, ExpectedRevision: created.Revision}); !errors.Is(err, assetlibrary.ErrStaleScope) {
		t.Fatalf("scope error = %v", err)
	}
	if err := service.DeleteDraft(t.Context(), author, assetlibrary.LifecycleRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision + 1}); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("revision error = %v", err)
	}
}

func TestCreateDraftInScopeKeepsReleaseSeparateAndChecksAuthority(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	member := principal("member", "workspace-a", identity.WorkspaceMember)
	content := validAgentCard(t)

	for _, scope := range []assetlibrary.Scope{assetlibrary.ScopeWorkspace, assetlibrary.ScopePublic} {
		name := "scoped-" + string(scope)
		request := assetlibrary.CreateRequest{Kind: assetlibrary.KindAgent, Name: name, DisplayName: name, Content: content, Scope: scope, WorkspaceID: "workspace-a"}
		if _, err := service.Create(t.Context(), member, request); err != nil {
			t.Fatalf("member create %s = %v", scope, err)
		}
		request.Name += "-admin"
		if _, err := service.Create(t.Context(), admin, request); err != nil {
			t.Fatalf("workspace admin create %s = %v", scope, err)
		}
	}
	admin.Roles = append(admin.Roles, identity.RoleSystemAdmin)
	created, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{Kind: assetlibrary.KindMCP, Name: "public-mcp-draft", DisplayName: "Public MCP", Content: []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`), Scope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Scope != assetlibrary.ScopePublic || created.OriginWorkspaceID != "workspace-a" || created.MaintenanceWorkspaceID != "workspace-a" || len(created.Releases) != 0 || created.LatestVersion != "" || created.Draft == nil {
		t.Fatalf("created asset = %#v", created)
	}
	if _, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{Kind: assetlibrary.KindAgent, Name: "invalid-self", DisplayName: "Invalid", Content: content, Scope: "self", WorkspaceID: "workspace-a"}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("self draft with workspace = %v", err)
	}
}

func TestCreateRejectsSameKindNameAcrossAuthorsAndAllowsDifferentKinds(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	firstAuthor := principal("first", "workspace-a", identity.WorkspaceMember)
	secondAuthor := principal("second", "workspace-a", identity.WorkspaceMember)
	if _, err := service.Create(t.Context(), firstAuthor, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "delivery", DisplayName: "First", Content: []byte(`{"nodes":[1]}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(t.Context(), secondAuthor, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "delivery", DisplayName: "Second", Content: []byte(`{"nodes":[2]}`)}); !errors.Is(err, assetlibrary.ErrNameExists) {
		t.Fatalf("same Kind/name create error = %v", err)
	}
	if _, err := service.Create(t.Context(), secondAuthor, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindSkill, Name: "delivery", DisplayName: "Skill", Content: []byte(`{}`)}); err != nil {
		t.Fatalf("different Kind with same name error = %v", err)
	}
}

func principal(subjectID, workspaceID string, role identity.WorkspaceRole) identity.Principal {
	return identity.Principal{SubjectID: subjectID, WorkspaceIDs: []string{workspaceID}, Memberships: []identity.Membership{{UserID: subjectID, WorkspaceID: workspaceID, Role: role}}}
}

func TestAgentMaintenanceUsesAuthorAndWorkspaceAdminAuthority(t *testing.T) {
	for _, test := range []struct {
		name    string
		actor   identity.Principal
		allowed bool
	}{
		{"author", principal("author", "workspace-a", identity.WorkspaceMember), true},
		{"maintainer", principal("maintainer", "workspace-a", identity.WorkspaceMember), true},
		{"workspace admin", principal("admin", "workspace-a", identity.WorkspaceAdmin), true},
		{"ordinary member", principal("member", "workspace-a", identity.WorkspaceMember), true},
		{"platform admin", identity.Principal{SubjectID: "platform-admin", PlatformRole: identity.PlatformRoleAdmin}, true},
		{"outside admin", principal("admin", "workspace-b", identity.WorkspaceAdmin), false},
		{"outside maintainer", principal("maintainer", "workspace-b", identity.WorkspaceAdmin), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := principal("author", "workspace-a", identity.WorkspaceAdmin)
			asset, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindAgent, Scope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a", Name: "shared-agent", DisplayName: "Shared", Content: validAgentCard(t)})
			if err != nil {
				t.Fatal(err)
			}
			asset.MaintainerUserIDs = []string{"maintainer"}
			asset.Revision++
			asset, err = assetlibrary.GetRepository(service).Save(t.Context(), asset, asset.Revision-1, "test.maintainer")
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.SaveDraft(t.Context(), test.actor, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: asset.ID, Scope: asset.Scope, Content: validAgentCard(t), ExpectedRevision: asset.Revision})
			if test.allowed && err != nil || !test.allowed && !errors.Is(err, assetlibrary.ErrForbidden) {
				t.Fatalf("allowed=%v, save error=%v", test.allowed, err)
			}
		})
	}
}

func TestManagedRoleFriendlyNameFrozenThroughCreateSaveAndPublish(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	_ = service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
		return nil
	}))
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "fixed-friendly", DisplayName: "原友好名", Content: managedRoleContent()})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := assetlibrary.ParseAgentContent(created.Draft.Content)
	if err != nil || parsed.ManagedRole.DisplayName != "原友好名" {
		t.Fatalf("create freeze: %+v %v", parsed, err)
	}
	saved, err := service.SaveDraft(t.Context(), author, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision, DisplayName: "新友好名", Content: created.Draft.Content})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "reviewed", ExpectedRevision: saved.Revision})
	if err != nil {
		t.Fatal(err)
	}
	release := published.Releases[0]
	parsed, err = assetlibrary.ParseAgentContent(release.Content)
	if err != nil || parsed.ManagedRole.DisplayName != "新友好名" || parsed.ManagedRole.Name == "新友好名" || release.Digest != assetlibrary.ContentDigest(assetlibrary.KindAgent, saved.Draft.Content) {
		t.Fatalf("friendly release: %+v %+v %v", parsed, release, err)
	}
}
