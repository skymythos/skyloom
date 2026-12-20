package assetlibrary_test

import (
	"encoding/json"
	"strings"
	"testing"

	workflowartifact "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring/artifact"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func withoutTemplateVersion(t *testing.T, source []byte) []byte {
	t.Helper()
	var content map[string]any
	if err := json.Unmarshal(source, &content); err != nil {
		t.Fatal(err)
	}
	delete(content["metadata"].(map[string]any), "version")
	result, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCurrentTemplatesFreezeVersionlessContentWithoutChangingDraft(t *testing.T) {
	for _, kind := range []assetlibrary.Kind{assetlibrary.KindFlow, assetlibrary.KindWorkNode} {
		t.Run(string(kind), func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := principal("owner", "workspace-a", identity.WorkspaceMember)
			source := flowArtifact("current-template", "1.0.0", true)
			if kind == assetlibrary.KindWorkNode {
				source = workNodeArtifact("current-template", "1.0.0", "Review the change.")
			}
			content := withoutTemplateVersion(t, source)
			created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: kind, Name: "current-template", DisplayName: "Current Template", WorkspaceID: "workspace-a", Content: content})
			if err != nil {
				t.Fatal(err)
			}
			assertCurrentTemplateSnapshot(t, kind, created, content)
			if err = assetlibrary.ValidateTemplateRelease(kind, created.Name, created.LatestVersion, created.Releases[0].Content); err != nil {
				t.Fatalf("frozen release is not importable: %v", err)
			}
			loaded, err := service.Get(t.Context(), owner, created.ID)
			if err != nil || loaded.HasDraftChanges {
				t.Fatalf("read changed projection: %#v, %v", loaded, err)
			}
			updated := []byte(strings.Replace(string(content), "Review the change.", "Review tests and failures.", 1))
			if kind == assetlibrary.KindFlow {
				updated = []byte(strings.Replace(string(content), "Delivery", "Updated Delivery", 1))
			}
			saved, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: updated, ExpectedRevision: created.Revision})
			if err != nil {
				t.Fatal(err)
			}
			assertCurrentTemplateSnapshot(t, kind, saved, updated)
			if saved.LatestVersion == created.LatestVersion || len(saved.Releases) != 2 || !assetlibrary.JSONBytesEqual(saved.Releases[0].Content, created.Releases[0].Content) {
				t.Fatal("save did not retain old immutable snapshot")
			}
		})
	}
}

func assertCurrentTemplateSnapshot(t *testing.T, kind assetlibrary.Kind, value assetlibrary.Asset, content []byte) {
	t.Helper()
	if value.LatestVersion == "" || value.HasDraftChanges || len(value.Releases) == 0 || !assetlibrary.JSONBytesEqual(value.Draft.Content, content) {
		t.Fatalf("current template not usable or draft changed: %#v", value)
	}
	release := value.Releases[len(value.Releases)-1]
	var document struct {
		Metadata struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(release.Content, &document); err != nil {
		t.Fatal(err)
	}
	if document.Metadata.Name != value.Name || document.Metadata.Version != release.Version || release.Version != value.LatestVersion {
		t.Fatalf("snapshot version mismatch: %#v", release)
	}
	if release.Digest != assetlibrary.ContentDigest(kind, release.Content) {
		t.Fatal("snapshot digest does not match frozen bytes")
	}
}

func TestCurrentTemplateSnapshotPreservesPinnedWorkNodeDependencies(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "workspace-a", identity.WorkspaceMember)
	content := []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"Flow","metadata":{"name":"pinned-flow"},"spec":{"title":"Pinned","worknodes":[{"id":"review","title":"Review","kind":"template","template":{"name":"review","workspaceId":"source-workspace","version":"1.2.3","digest":"` + strings.Repeat("a", 64) + `"},"outputs":["result"]}]}}`)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindFlow, Name: "pinned-flow", DisplayName: "Pinned", WorkspaceID: "workspace-a", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	assertCurrentTemplateSnapshot(t, assetlibrary.KindFlow, created, content)
	parsed, err := workflowartifact.ParseFlow(created.Releases[0].Content)
	if err != nil {
		t.Fatal(err)
	}
	ref := parsed.Spec.WorkNodes[0].Template
	if ref == nil || ref.WorkspaceID != "source-workspace" || ref.Version != "1.2.3" || ref.Digest != strings.Repeat("a", 64) {
		t.Fatalf("dependency changed: %#v", ref)
	}
	changed := created.Clone()
	changed.Draft.Content = []byte(strings.Replace(string(content), "1.2.3", "1.2.4", 1))
	changed.RefreshDraftProjectionForTest()
	if !changed.HasDraftChanges {
		t.Fatal("explicit dependency version change was ignored")
	}
}

func TestCurrentTemplateVersionDoesNotMakeIncompleteDefinitionsUsable(t *testing.T) {
	for _, kind := range []assetlibrary.Kind{assetlibrary.KindFlow, assetlibrary.KindWorkNode} {
		t.Run(string(kind), func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			owner := principal("owner", "workspace-a", identity.WorkspaceMember)
			source := flowArtifact("incomplete", "1.0.0", false)
			if kind == assetlibrary.KindWorkNode {
				source = workNodeArtifact("incomplete", "1.0.0", "")
			}
			content := withoutTemplateVersion(t, source)
			created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: kind, Name: "incomplete", DisplayName: "Incomplete", WorkspaceID: "workspace-a", Content: content})
			if err != nil || created.LatestVersion != "" || len(created.Releases) != 0 || !assetlibrary.JSONBytesEqual(created.Draft.Content, content) {
				t.Fatalf("incomplete content activated: %#v, %v", created, err)
			}
			if kind == assetlibrary.KindFlow {
				if _, err = workflowartifact.ParseFlow(content); err == nil {
					t.Fatal("legacy import accepted missing version")
				}
			} else if _, err = workflowartifact.ParseWorkNode(content); err == nil {
				t.Fatal("legacy import accepted missing version")
			}
		})
	}
}
