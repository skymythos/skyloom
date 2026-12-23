package agentconversation

import (
	"encoding/json"
	"path/filepath"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func lookupFixture(t *testing.T, store *Store, id, name, root, workspace string) api.Project {
	t.Helper()
	project := api.Project{ID: id, UserID: "owner", WorkspaceID: workspace, Name: name, RootPath: root, Instructions: "PRIVATE_INSTRUCTIONS"}
	value, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: workspace, ProjectID: id, IdempotencyKey: "create-" + id, Value: encode(project)})
	if err != nil {
		t.Fatal(err)
	}
	return value.(api.Project)
}

func lookupFixtureResult(t *testing.T, store *Store, query api.ProjectLookupRequest) api.ProjectLookupResult {
	t.Helper()
	value, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.lookup", WorkspaceID: "workspace", Value: encode(query)})
	if err != nil {
		t.Fatal(err)
	}
	return value.(api.ProjectLookupResult)
}

// 名称不是目录名；同名必须消歧，路径前缀不能跨越目录边界或 Workspace。
func TestProjectLookupRecognizesNamesIDsAndPaths(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	root := filepath.Join(t.TempDir(), "project-uuid")
	lookupFixture(t, store, "project-a", "common-tools", root, "workspace")
	lookupFixture(t, store, "project-b", "common-tools-extra", root+"-other", "workspace")
	lookupFixture(t, store, "foreign", "common-tools", filepath.Join(t.TempDir(), "foreign"), "foreign-workspace")
	for _, query := range []string{"common-tools", "COMMON-TOOLS", "project-a", root, filepath.Join(root, "repositories", "easy-filebeat"), root + "/"} {
		got := lookupFixtureResult(t, store, api.ProjectLookupRequest{Query: query})
		if got.Status != api.ProjectLookupMatched || got.Total != 1 || got.Items[0].ID != "project-a" {
			t.Fatalf("%q -> %#v", query, got)
		}
	}
	got := lookupFixtureResult(t, store, api.ProjectLookupRequest{Query: "tools"})
	if got.Status != api.ProjectLookupCandidates || got.Total != 2 {
		t.Fatalf("partial -> %#v", got)
	}
	lookupFixture(t, store, "project-c", "common-tools", filepath.Join(t.TempDir(), "different-root"), "workspace")
	got = lookupFixtureResult(t, store, api.ProjectLookupRequest{Query: "common-tools", Limit: 1})
	if got.Status != api.ProjectLookupAmbiguous || got.Total != 2 || len(got.Items) != 1 || got.NextOffset == nil {
		t.Fatalf("duplicate -> %#v", got)
	}
}

func TestProjectLookupReadsRenamesArchivesAndPagination(t *testing.T) {
	t.Parallel()
	fixture := openProjectGRPCFixture(t, &memberContextExecutor{})
	project := lookupFixture(t, fixture.store, "a", "old-name", filepath.Join(t.TempDir(), "a"), "workspace")
	project.Name, project.Archived = "new-name", true
	fixture.call(t, api.Request{Operation: "project.update", WorkspaceID: "workspace", ProjectID: project.ID, ExpectedRevision: project.Revision, IdempotencyKey: "rename", Value: encode(project)}, nil)
	var got api.ProjectLookupResult
	fixture.call(t, api.Request{Operation: "project.lookup", WorkspaceID: "workspace", Value: encode(api.ProjectLookupRequest{Query: "new-name"})}, &got)
	if got.Status != api.ProjectLookupNotFound || len(got.Items) != 0 {
		t.Fatalf("archived default -> %#v", got)
	}
	got = lookupFixtureResult(t, fixture.store, api.ProjectLookupRequest{Query: "new-name", IncludeArchived: true})
	if got.Status != api.ProjectLookupMatched || !got.Items[0].Archived || got.Items[0].Revision != 2 {
		t.Fatalf("archived explicit -> %#v", got)
	}
	for _, id := range []string{"b", "c"} {
		lookupFixture(t, fixture.store, id, id, filepath.Join(t.TempDir(), id), "workspace")
	}
	got = lookupFixtureResult(t, fixture.store, api.ProjectLookupRequest{Limit: 1})
	if got.Status != api.ProjectLookupList || got.Total != 2 || got.Items[0].ID != "b" || got.NextOffset == nil {
		t.Fatalf("first page -> %#v", got)
	}
	got = lookupFixtureResult(t, fixture.store, api.ProjectLookupRequest{Limit: 1, Offset: *got.NextOffset})
	if got.Items[0].ID != "c" || got.NextOffset != nil {
		t.Fatalf("last page -> %#v", got)
	}
	raw, _ := json.Marshal(got)
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	if len(fields) != 3 {
		t.Fatalf("unexpected projection fields: %s", raw)
	}
}
