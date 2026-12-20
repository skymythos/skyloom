package agentconversation

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectLookupRejectsInvalidRequestsAndCorruptMetadata(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	for _, raw := range []string{`{`, `{"limit":-1}`, `{"limit":21}`, `{"offset":-1}`, `{"offset":1000001}`, string(encode(api.ProjectLookupRequest{Query: strings.Repeat("x", 4097)}))} {
		_, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.lookup", WorkspaceID: "workspace", Value: json.RawMessage(raw)})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s -> %v", raw, err)
		}
	}
	project := lookupFixture(t, store, "a", "common-tools", filepath.Join(t.TempDir(), "a"), "workspace")
	for _, test := range []struct {
		name string
		raw  []byte
		want error
	}{{"corrupt-json", []byte(`{`), ErrInvalid}, {"foreign-owner", encode(api.Project{UserID: "foreign", WorkspaceID: "workspace"}), ErrForbidden}, {"foreign-workspace", encode(api.Project{UserID: "owner", WorkspaceID: "foreign"}), ErrForbidden}} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := store.db.ExecContext(t.Context(), `UPDATE projects SET document=? WHERE id=?`, test.raw, project.ID); err != nil {
				t.Fatal(err)
			}
			_, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.lookup", WorkspaceID: "workspace", Value: json.RawMessage(`{}`)})
			if !errors.Is(err, test.want) {
				t.Fatalf("错误被当作未找到: %v", err)
			}
		})
	}
	if _, err := store.db.ExecContext(t.Context(), `DROP TABLE projects`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.lookup", WorkspaceID: "workspace", Value: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("数据库故障被当作空列表")
	}
}

func TestProjectLookupPrefersIDAndDeepestProjectRoot(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	root := filepath.Join(t.TempDir(), "outer")
	lookupFixture(t, store, "a", "target", root, "workspace")
	lookupFixture(t, store, "target", "renamed", filepath.Join(root, "inner"), "workspace")
	for _, query := range []string{"target", filepath.Join(root, "inner", "repositories", "repo")} {
		result := lookupFixtureResult(t, store, api.ProjectLookupRequest{Query: query})
		if result.Status != api.ProjectLookupMatched || result.Items[0].ID != "target" {
			t.Fatalf("%s -> %#v", query, result)
		}
	}
	for _, query := range []string{"unknown", root + "-other/repositories/repo"} {
		result := lookupFixtureResult(t, store, api.ProjectLookupRequest{Query: query})
		if result.Status != api.ProjectLookupNotFound || result.Total != 0 || result.NextOffset != nil {
			t.Fatalf("%s -> %#v", query, result)
		}
	}
}

func TestProjectLookupByteBudgetAllowsCompletePagination(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		lookupFixture(t, store, id, "common-tools", "/"+strings.Repeat(id, 30000), "workspace")
	}
	first := lookupFixtureResult(t, store, api.ProjectLookupRequest{})
	if first.Total != 4 || len(first.Items) != 2 || first.NextOffset == nil || *first.NextOffset != 2 {
		t.Fatalf("budget first -> %#v", first)
	}
	last := lookupFixtureResult(t, store, api.ProjectLookupRequest{Offset: *first.NextOffset})
	if len(last.Items) != 2 || last.Items[0].ID != "c" || last.NextOffset != nil {
		t.Fatal("预算分页丢失或重复结果")
	}
	lookupFixture(t, store, "oversized", "oversized", "/"+strings.Repeat("x", projectLookupPageBudget), "workspace")
	_, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.lookup", WorkspaceID: "workspace", Value: encode(api.ProjectLookupRequest{Query: "oversized"})})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("超大单条结果应显式报错: %v", err)
	}
}
