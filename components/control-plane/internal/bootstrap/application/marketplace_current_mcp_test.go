package application

import (
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestMarketplaceMCPCurrentParametersResolveExactSavedTemplates(t *testing.T) {
	t.Parallel()
	assets, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}, Memberships: []identity.Membership{{WorkspaceID: "workspace", Role: identity.WorkspaceAdmin}}}
	content := []byte(`{"mcpServers":{"tools":{"url":"https://first.example.test","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`)
	created, err := assets.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "saved-tools", DisplayName: "Tools", WorkspaceID: "workspace", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	ref := environmentconfig.ArtifactRef{Kind: environmentconfig.ArtifactMCP, ID: created.ID, Version: "current", WorkspaceID: "workspace"}
	authorizer := appenv.ArtifactAuthorizer{Agents: assets}
	if err = authorizer.AuthorizeArtifact(t.Context(), owner, ref, environmentconfig.ActionConfigure); err != nil {
		t.Fatal(err)
	}
	source := appenv.MarketplaceMCPTemplateSource{Assets: assets}
	first, err := source.GetMCPRelease(t.Context(), owner, ref, "current")
	if err != nil || first.Version != created.LatestVersion {
		t.Fatalf("current release = %#v, %v", first, err)
	}
	changed := []byte(strings.ReplaceAll(string(content), "first.example.test", "second.example.test"))
	saved, err := assets.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: changed, ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	second, err := source.GetMCPRelease(t.Context(), owner, ref, "current")
	if err != nil || second.Version != saved.LatestVersion || !strings.Contains(string(second.Content), "second.example.test") {
		t.Fatalf("new current release = %#v, %v", second, err)
	}
	replayed, err := source.GetMCPRelease(t.Context(), owner, ref, first.Version)
	if err != nil || string(replayed.Content) != string(first.Content) {
		t.Fatalf("frozen source changed = %#v, %v", replayed, err)
	}
}
