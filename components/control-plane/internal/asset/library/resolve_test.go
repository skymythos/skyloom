package assetlibrary_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func skillRef(assetID, version string) automation.CapabilityRef {
	return automation.CapabilityRef{Kind: automation.CapabilitySkill, AssetID: assetID, Version: version}
}

func TestResolveCapabilityFollowsWorkspaceVisibility(t *testing.T) {
	service, _ := packageService(t)
	admin := principal("admin", "workspace-a", identity.WorkspaceAdmin)
	asset := createPackageAsset(t, service, admin, assetlibrary.KindSkill, "e2e-mark")
	published := uploadAndPublish(t, service, admin, asset, skillZIP(t), "1.0.0")
	resolved, err := service.ResolveCapability(t.Context(), admin, "workspace-a", skillRef(asset.ID, "1.0.0"))
	if err != nil || resolved.Name != "e2e-mark" || resolved.Digest != published.Releases[0].Digest || resolved.Platform != "" {
		t.Fatalf("resolved = %#v, %v", resolved, err)
	}
	outsider := principal("outsider", "workspace-b", identity.WorkspaceAdmin)
	cases := map[string]struct {
		principal identity.Principal
		workspace string
		ref       automation.CapabilityRef
		want      error
	}{
		"other workspace":   {outsider, "workspace-b", skillRef(asset.ID, "1.0.0"), assetlibrary.ErrForbidden},
		"no access":         {outsider, "workspace-a", skillRef(asset.ID, "1.0.0"), assetlibrary.ErrForbidden},
		"unknown version":   {admin, "workspace-a", skillRef(asset.ID, "9.9.9"), assetlibrary.ErrNotFound},
		"wrong kind":        {admin, "workspace-a", automation.CapabilityRef{Kind: automation.CapabilityCLI, AssetID: asset.ID, Version: "1.0.0"}, assetlibrary.ErrNotFound},
		"unknown asset":     {admin, "workspace-a", skillRef("00000000-0000-4000-8000-000000000000", "1.0.0"), assetlibrary.ErrNotFound},
		"invalid kind":      {admin, "workspace-a", automation.CapabilityRef{Kind: "agent", AssetID: asset.ID, Version: "1.0.0"}, assetlibrary.ErrInvalid},
		"missing workspace": {admin, "", skillRef(asset.ID, "1.0.0"), assetlibrary.ErrInvalid},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := service.ResolveCapability(t.Context(), test.principal, test.workspace, test.ref); !errors.Is(err, test.want) {
				t.Fatalf("ResolveCapability() error = %v, want %v", err, test.want)
			}
		})
	}
	unpublished, err := service.Unpublish(t.Context(), admin, assetlibrary.LifecycleRequest{AssetID: asset.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: published.Revision})
	if err != nil || unpublished.Status != assetlibrary.StatusUnpublished {
		t.Fatal(err)
	}
	if _, err = service.ResolveCapability(t.Context(), admin, "workspace-a", skillRef(asset.ID, "1.0.0")); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("unpublished asset error = %v", err)
	}
}

func TestResolveCapabilityReturnsPublicAndWorkspaceReleases(t *testing.T) {
	service, _ := packageService(t)
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "search", DisplayName: "Search", Content: []byte(`{"mcpServers":{"search":{"url":"https://mcp.example/search","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	ref := automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: created.ID, Version: "1.0.0"}
	value, _ := assetlibrary.GetRepository(service).Get(t.Context(), created.ID)
	value.Releases = []assetlibrary.Release{{ID: "r1", AssetID: created.ID, Version: "1.0.0", Scope: assetlibrary.ScopeWorkspace, Content: value.Draft.Content, Digest: "d"}}
	value.Revision++
	if _, err = assetlibrary.GetRepository(service).Save(t.Context(), value, value.Revision-1, "test.seed"); err != nil {
		t.Fatal(err)
	}
	resolved, err := service.ResolveCapability(t.Context(), author, "workspace-a", ref)
	if err != nil || resolved.MCP == nil || resolved.MCP.Name != "search" || resolved.MCP.URL != "https://mcp.example/search" || resolved.MCP.Headers["Authorization"] != "Bearer {{artifact.TOKEN}}" {
		t.Fatalf("workspace MCP = %#v, %v", resolved, err)
	}
	other := principal("other", "workspace-b", identity.WorkspaceMember)
	if _, err = service.ResolveCapability(t.Context(), other, "workspace-b", ref); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("workspace MCP for another user error = %v", err)
	}
	value, _ = assetlibrary.GetRepository(service).Get(t.Context(), created.ID)
	value.Releases[0].Scope = assetlibrary.ScopePublic
	value.Scope = assetlibrary.ScopePublic
	value.OriginWorkspaceID, value.MaintenanceWorkspaceID = "workspace-a", "workspace-a"
	value.Revision++
	if _, err = assetlibrary.GetRepository(service).Save(t.Context(), value, value.Revision-1, "test.seed"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ResolveCapability(t.Context(), other, "workspace-b", ref); err != nil {
		t.Fatalf("public MCP error = %v", err)
	}
}

func TestParseRemoteMCPRejectsInvalidContent(t *testing.T) {
	for _, raw := range []string{`[]`, `{"mcpServers":{}}`, `{"mcpServers":{"a":{"url":"https://a"},"b":{"url":"https://b"}}}`} {
		if _, err := assetlibrary.ParseRemoteMCP([]byte(raw)); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("ParseRemoteMCP(%s) error = %v", raw, err)
		}
	}
	if _, err := assetlibrary.ResolvedRelease(assetlibrary.Asset{Kind: assetlibrary.KindSkill}, assetlibrary.Release{Content: []byte(`{}`), Digest: "x"}, automation.CapabilityRef{}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("assetlibrary.ResolvedRelease() error = %v", err)
	}
}

type registrySkills struct {
	skills []capabilityregistry.Capability
	err    error
	last   capabilityregistry.ListRequest
}

func (l *registrySkills) List(_ context.Context, _ identity.Principal, request capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	l.last = request
	return l.skills, l.err
}

func legacyFixture() *registrySkills {
	digest := func(b byte) string {
		value := make([]byte, 64)
		for index := range value {
			value[index] = "0123456789abcdef"[b]
		}
		return string(value)
	}
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	yanked := now.Add(time.Hour)
	return &registrySkills{skills: []capabilityregistry.Capability{
		{ID: "workspace_private:workspace-a:skill:review", Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "workspace-a", Kind: capabilityregistry.KindSkill, Name: "review", Tags: map[string]string{"latest": "1.0.0"}, Releases: []capabilityregistry.Release{
			{Version: "1.1.0", SHA256: digest(2), Size: 20, PublishedAt: now.Add(time.Minute), YankedAt: &yanked},
			{Version: "1.0.1", SHA256: digest(3), Size: 30, PublishedAt: now.Add(time.Second)},
			{Version: "1.0.0", SHA256: digest(1), Size: 10, PublishedAt: now},
		}},
		{ID: "public::skill:audit", Scope: capabilityregistry.ScopePublic, Kind: capabilityregistry.KindSkill, Name: "audit", DisplayName: "Audit", Releases: []capabilityregistry.Release{{Version: "2.0.0", SHA256: digest(4), PublishedAt: now}}},
		{ID: "workspace_private:workspace-a:skill:draft", Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "workspace-a", Kind: capabilityregistry.KindSkill, Name: "draft"},
	}}
}

func TestLegacySkillsAppearInMarketplaceWithStableAliases(t *testing.T) {
	service, _ := packageService(t)
	source := legacyFixture()
	if err := service.SetRegistrySkills(source); err != nil {
		t.Fatal(err)
	}
	member := principal("member", "workspace-a", identity.WorkspaceMember)
	listed, err := service.List(t.Context(), member, assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a"})
	if err != nil || len(listed) != 1 {
		t.Fatalf("List() = %#v, %v", listed, err)
	}
	review := listed[0]
	if review.ID != automation.RegistrySkillAssetID(source.skills[0].ID) || review.RegistryCapabilityID != source.skills[0].ID || review.Kind != assetlibrary.KindSkill || review.DisplayName != "review" || review.LatestVersion != "1.0.0" || len(review.Releases) != 2 || review.Releases[0].Version != "1.0.0" || review.Releases[0].AssetID != review.ID || review.Releases[0].ID != automation.RegistrySkillReleaseID(source.skills[0].ID, "1.0.0") || review.UpdatedAt != review.Releases[1].PublishedAt {
		t.Fatalf("legacy asset = %#v", review)
	}
	if source.last.WorkspaceID != "workspace-a" || source.last.Kind != capabilityregistry.KindSkill {
		t.Fatalf("legacy list request = %#v", source.last)
	}
	public, err := service.List(t.Context(), member, assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a", Kind: assetlibrary.KindSkill})
	if err != nil || len(public) != 1 || public[0].Name != "audit" || public[0].DisplayName != "Audit" {
		t.Fatalf("public legacy = %#v, %v", public, err)
	}
	for _, request := range []assetlibrary.ListRequest{{Scope: assetlibrary.ScopePublic}, {Scope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP}, {Scope: assetlibrary.ScopePublic, WorkspaceID: "workspace-b"}} {
		if values, err := service.List(t.Context(), member, request); err != nil || len(values) != 0 {
			t.Fatalf("List(%#v) = %#v, %v", request, values, err)
		}
	}
	source.err = errors.New("registry down")
	if _, err = service.List(t.Context(), member, assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a"}); err == nil {
		t.Fatal("List() ignored a legacy registry failure")
	}
}

func TestLegacySkillAliasResolvesToRegistryDigest(t *testing.T) {
	service, _ := packageService(t)
	source := legacyFixture()
	member := principal("member", "workspace-a", identity.WorkspaceMember)
	aliasID := automation.RegistrySkillAssetID(source.skills[0].ID)
	if _, err := service.ResolveCapability(t.Context(), member, "workspace-a", skillRef(aliasID, "1.0.0")); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("without legacy source error = %v", err)
	}
	_ = service.SetRegistrySkills(source)
	resolved, err := service.ResolveCapability(t.Context(), member, "workspace-a", skillRef(aliasID, "1.0.0"))
	if err != nil || resolved.Name != "review" || resolved.Digest != source.skills[0].Releases[2].SHA256 || !source.last.IncludeDeprecated {
		t.Fatalf("resolved = %#v, %v", resolved, err)
	}
	for _, version := range []string{"1.1.0", "3.0.0"} {
		if _, err = service.ResolveCapability(t.Context(), member, "workspace-a", skillRef(aliasID, version)); !errors.Is(err, assetlibrary.ErrNotFound) {
			t.Fatalf("version %s error = %v", version, err)
		}
	}
	if _, err = service.ResolveCapability(t.Context(), member, "workspace-a", skillRef(automation.RegistrySkillAssetID("workspace_private:workspace-a:skill:unknown"), "1.0.0")); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("unknown alias error = %v", err)
	}
	source.err = capabilityregistry.ErrForbidden
	if _, err = service.ResolveCapability(t.Context(), member, "workspace-a", skillRef(aliasID, "1.0.0")); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("forbidden registry error = %v", err)
	}
	source.err = errors.New("registry down")
	if _, err = service.ResolveCapability(t.Context(), member, "workspace-a", skillRef(aliasID, "1.0.0")); err == nil || errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("registry failure error = %v", err)
	}
}

func TestRegistrySkillProjectionDoesNotRebindSameName(t *testing.T) {
	service, _ := packageService(t)
	source := legacyFixture()
	workspace := source.skills[0]
	public := workspace
	public.ID, public.Scope, public.WorkspaceID = "public::skill:review", capabilityregistry.ScopePublic, ""
	public.Releases = []capabilityregistry.Release{{Version: "1.0.0", SHA256: strings.Repeat("e", 64)}}
	foreign := workspace
	foreign.ID, foreign.WorkspaceID = "workspace_private:workspace-b:skill:review", "workspace-b"
	retired := workspace
	retired.ID = "self:member:skill:review"
	source.skills = []capabilityregistry.Capability{public, foreign, retired, workspace}
	if err := service.SetRegistrySkills(source); err != nil {
		t.Fatal(err)
	}
	member := principal("member", "workspace-a", identity.WorkspaceMember)
	for _, expected := range []capabilityregistry.Capability{workspace, public} {
		asset, ok := assetlibrary.RegistrySkillAsset(expected, expected.WorkspaceID)
		if !ok || asset.ID == "" {
			t.Fatalf("missing projection for %s", expected.ID)
		}
		resolved, err := service.ResolveCapability(t.Context(), member, "workspace-a", skillRef(asset.ID, "1.0.0"))
		found := slices.IndexFunc(expected.Releases, func(release capabilityregistry.Release) bool { return release.Version == "1.0.0" })
		if err != nil || resolved.Digest != expected.Releases[found].SHA256 {
			t.Fatalf("%s resolved as %#v: %v", expected.ID, resolved, err)
		}
	}
	const oldReviewAlias = "f994eb92-4c79-50f1-8d40-48b8c087d89d"
	for _, id := range []string{oldReviewAlias, automation.RegistrySkillAssetID(foreign.ID), automation.RegistrySkillAssetID(retired.ID)} {
		if _, err := service.ResolveCapability(t.Context(), member, "workspace-a", skillRef(id, "1.0.0")); !errors.Is(err, assetlibrary.ErrNotFound) {
			t.Fatalf("invalid projection %s resolved: %v", id, err)
		}
	}
}

func TestProjectedRegistrySkillGetAndLegacyNameResolution(t *testing.T) {
	service, _ := packageService(t)
	source := legacyFixture()
	if err := service.SetRegistrySkills(source); err != nil {
		t.Fatal(err)
	}
	memberA := principal("member-a", "workspace-a", identity.WorkspaceMember)
	memberB := principal("member-b", "workspace-b", identity.WorkspaceMember)

	reviewProjectedID := automation.RegistrySkillAssetID(source.skills[0].ID)
	gotReview, err := service.Get(t.Context(), memberA, reviewProjectedID)
	if err != nil || gotReview.ID != reviewProjectedID || gotReview.Name != "review" || gotReview.LatestVersion != "1.0.0" {
		t.Fatalf("Get workspace projected skill = %#v, %v", gotReview, err)
	}
	if _, err = service.Get(t.Context(), memberB, reviewProjectedID); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("foreign workspace Get projected skill = %v", err)
	}

	auditProjectedID := automation.RegistrySkillAssetID(source.skills[1].ID)
	gotAudit, err := service.Get(t.Context(), memberB, auditProjectedID)
	if err != nil || gotAudit.ID != auditProjectedID || gotAudit.Name != "audit" || gotAudit.Scope != assetlibrary.ScopePublic {
		t.Fatalf("Get public projected skill = %#v, %v", gotAudit, err)
	}

	resolvedByName, err := service.ResolveLegacySkillRef(t.Context(), memberB, "workspace-b", "audit")
	if err != nil || resolvedByName.Ref.AssetID != auditProjectedID || resolvedByName.Ref.Version != "2.0.0" {
		t.Fatalf("ResolveLegacySkillRef(audit) = %#v, %v", resolvedByName, err)
	}
	if _, err = service.ResolveLegacySkillRef(t.Context(), memberB, "workspace-b", "review"); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("ResolveLegacySkillRef foreign workspace skill = %v", err)
	}
}
