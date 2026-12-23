package assetlibrary_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func flowArtifact(name, version string, executable bool) []byte {
	worknodes := `[]`
	if executable {
		worknodes = `[{"id":"run","title":"Run","kind":"generated","prompt":"Execute the requested work.","model":"task-default","outputs":["result"]}]`
	}
	return []byte(fmt.Sprintf(`{"apiVersion":"fusion.io/v1alpha1","kind":"Flow","metadata":{"name":%q,"version":%q},"spec":{"title":"Delivery","worknodes":%s}}`, name, version, worknodes))
}

func workNodeArtifact(name, version string, prompt string) []byte {
	return []byte(fmt.Sprintf(`{"apiVersion":"fusion.io/v1alpha1","kind":"WorkNode","metadata":{"name":%q,"version":%q},"spec":{"title":"Review","model":"task-default","skills":[],"mcp":[],"allowSubagents":false,"subagents":[],"unitGate":"manual","timeout":"30 min","prompt":%q,"agentRuntime":"codex"}}`, name, version, prompt))
}

func TestTemplatePublishRequiresExecutableCanonicalArtifact(t *testing.T) {
	cases := []struct {
		name    string
		kind    assetlibrary.Kind
		content []byte
		valid   bool
	}{
		{"valid Flow", assetlibrary.KindFlow, flowArtifact("delivery", "1.0.0", true), true},
		{"valid WorkNode", assetlibrary.KindWorkNode, workNodeArtifact("delivery", "1.0.0", "Review the change."), true},
		{"Flow name mismatch", assetlibrary.KindFlow, flowArtifact("other", "1.0.0", true), false},
		{"Flow version mismatch", assetlibrary.KindFlow, flowArtifact("delivery", "2.0.0", true), false},
		{"Flow without executable node", assetlibrary.KindFlow, flowArtifact("delivery", "1.0.0", false), false},
		{"WorkNode name mismatch", assetlibrary.KindWorkNode, workNodeArtifact("other", "1.0.0", "Review."), false},
		{"WorkNode version mismatch", assetlibrary.KindWorkNode, workNodeArtifact("delivery", "2.0.0", "Review."), false},
		{"WorkNode without prompt", assetlibrary.KindWorkNode, workNodeArtifact("delivery", "1.0.0", ""), false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := principal("owner", "workspace-a", identity.WorkspaceMember)
			created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: test.kind, Name: "delivery", DisplayName: "Delivery", Content: test.content})
			if err != nil {
				t.Fatal(err)
			}
			published, err := service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "Initial release", ExpectedRevision: created.Revision})
			if test.valid {
				if err != nil || len(published.Releases) != 1 || published.Scope != assetlibrary.ScopeWorkspace {
					t.Fatalf("published = %#v, %v", published, err)
				}
				if published.Releases[0].Digest == "" || string(published.Releases[0].Content) != string(created.Draft.Content) {
					t.Fatalf("release content/digest = %#v", published.Releases[0])
				}
			} else {
				if !errors.Is(err, assetlibrary.ErrInvalid) {
					t.Fatalf("publish error = %v", err)
				}
				loaded, getErr := service.Get(t.Context(), owner, created.ID)
				if getErr != nil || len(loaded.Releases) != 0 || loaded.Revision != created.Revision {
					t.Fatalf("failed publish mutated asset = %#v, %v", loaded, getErr)
				}
			}
		})
	}
}

func TestTemplatePromoteUsesSameExecutableReleaseValidation(t *testing.T) {
	owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
	for _, test := range []struct {
		name    string
		kind    assetlibrary.Kind
		content []byte
	}{
		{"empty-flow", assetlibrary.KindFlow, flowArtifact("empty-flow", "1.0.0", false)},
		{"flow-name-mismatch", assetlibrary.KindFlow, flowArtifact("other", "1.0.0", true)},
		{"flow-version-mismatch", assetlibrary.KindFlow, flowArtifact("flow-version-mismatch", "2.0.0", true)},
		{"empty-worknode", assetlibrary.KindWorkNode, workNodeArtifact("empty-worknode", "1.0.0", "")},
		{"worknode-name-mismatch", assetlibrary.KindWorkNode, workNodeArtifact("other", "1.0.0", "Review.")},
		{"worknode-version-mismatch", assetlibrary.KindWorkNode, workNodeArtifact("worknode-version-mismatch", "2.0.0", "Review.")},
	} {
		service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
		created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: test.kind, Name: test.name, DisplayName: test.name, Content: test.content})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.Promote(t.Context(), owner, assetlibrary.PromoteRequest{AssetID: created.ID, FromScope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a", Version: "1.0.0", Notes: "Promote", ExpectedRevision: created.Revision}); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("%s invalid promote = %v", test.kind, err)
		}
		loaded, err := service.Get(t.Context(), owner, created.ID)
		if err != nil || loaded.Scope != assetlibrary.ScopeWorkspace || len(loaded.Releases) != 0 {
			t.Fatalf("failed promote mutated %s: %#v, %v", test.kind, loaded, err)
		}
	}
}

func TestPublicDraftHiddenFromReadersUntilPublished(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
	owner.Roles = append(owner.Roles, identity.RoleSystemAdmin)
	reader := principal("reader", "workspace-b", identity.WorkspaceMember)
	content := []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{Kind: assetlibrary.KindMCP, Name: "public-tools", DisplayName: "Tools", Content: content, Scope: assetlibrary.ScopePublic, WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Get(t.Context(), reader, created.ID); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("reader got unpublished draft: %v", err)
	}
	listed, err := service.List(t.Context(), reader, assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindMCP})
	if err != nil || len(listed) != 0 {
		t.Fatalf("unpublished public list = %#v, %v", listed, err)
	}
	published, err := service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopePublic, Version: "1.0.0", Notes: "Release", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	changed := []byte(`{"mcpServers":{"tools":{"url":"https://new.example.test"}}}`)
	if _, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopePublic, Content: changed, ExpectedRevision: published.Revision}); err != nil {
		t.Fatal(err)
	}
	visible, err := service.Get(t.Context(), reader, created.ID)
	if err != nil || visible.Draft != nil || visible.HasDraftChanges || visible.Revision != 0 || len(visible.Releases) != 1 {
		t.Fatalf("reader projection = %#v, %v", visible, err)
	}
	if strings.Contains(string(visible.Releases[0].Content), "new.example.test") {
		t.Fatalf("reader saw draft in release: %#v", visible.Releases[0])
	}
	ownerView, err := service.Get(t.Context(), owner, created.ID)
	if err != nil || ownerView.Draft == nil || !ownerView.HasDraftChanges {
		t.Fatalf("maintainer draft = %#v, %v", ownerView, err)
	}
	listed, err = service.List(t.Context(), reader, assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindMCP})
	if err != nil || len(listed) != 1 || listed[0].Draft != nil {
		t.Fatalf("public list projection = %#v, %v", listed, err)
	}
	unpublished, err := service.Get(t.Context(), owner, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Unpublish(t.Context(), owner, assetlibrary.LifecycleRequest{AssetID: created.ID, Scope: assetlibrary.ScopePublic, ExpectedRevision: unpublished.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Get(t.Context(), reader, created.ID); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("unpublished public Get = %v", err)
	}
	listed, err = service.List(t.Context(), reader, assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindMCP})
	if err != nil || len(listed) != 0 {
		t.Fatalf("unpublished public List = %#v, %v", listed, err)
	}
}

func TestPublicReaderCannotSeeEarlierPrivateReleases(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceAdmin)
	reader := principal("reader", "workspace-b", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindFlow, Name: "delivery", DisplayName: "Delivery", Content: flowArtifact("delivery", "1.0.0", true)})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := service.Publish(t.Context(), owner, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "Workspace", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: flowArtifact("delivery", "2.0.0", true), ExpectedRevision: workspace.Revision})
	if err != nil {
		t.Fatal(err)
	}
	public, err := service.Promote(t.Context(), owner, assetlibrary.PromoteRequest{AssetID: created.ID, FromScope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, Version: "2.0.0", Notes: "Public", ExpectedRevision: draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	visible, err := service.Get(t.Context(), reader, public.ID)
	if err != nil || visible.Draft != nil || len(visible.Releases) != 1 || visible.Releases[0].Version != "2.0.0" {
		t.Fatalf("public reader = %#v, %v", visible, err)
	}
	maintainer, err := service.Get(t.Context(), owner, public.ID)
	if err != nil || len(maintainer.Releases) != 2 || maintainer.Draft == nil {
		t.Fatalf("maintainer = %#v, %v", maintainer, err)
	}
}
