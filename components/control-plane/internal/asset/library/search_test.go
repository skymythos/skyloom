package assetlibrary_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

type searchTestRepository struct {
	assetlibrary.Repository
	filters   []assetlibrary.ListFilter
	failScope assetlibrary.Scope
	failure   error
	duplicate bool
}

func (r *searchTestRepository) List(ctx context.Context, filter assetlibrary.ListFilter) ([]assetlibrary.Asset, error) {
	r.filters = append(r.filters, filter)
	if filter.Scope == r.failScope {
		return nil, r.failure
	}
	assets, err := r.Repository.List(ctx, filter)
	if r.duplicate {
		assets = append(assets, assets...)
	}
	return assets, err
}

func searchTestService(t *testing.T) (*assetlibrary.Service, *searchTestRepository) {
	t.Helper()
	repository := &searchTestRepository{Repository: assetlibrarytest.NewMemoryRepository()}
	service, err := assetlibrary.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	return service, repository
}

func searchTestAsset(t *testing.T, repository assetlibrary.Repository, id, owner string, scope assetlibrary.Scope) assetlibrary.Asset {
	t.Helper()
	content := json.RawMessage(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"reviewer","description":"Review","version":"2.3.4","instructions":"private-search-instructions-do-not-export"}`)
	asset, err := repository.Create(t.Context(), assetlibrary.Asset{ID: id, Name: id, DisplayName: "代码审查官", Kind: assetlibrary.KindAgent, Scope: scope, Status: assetlibrary.StatusActive, AuthorUserID: owner, MaintenanceWorkspaceID: "workspace-a", Revision: 7, Draft: &assetlibrary.Draft{Content: content, Revision: 7, UpdatedBy: owner}})
	if err != nil {
		t.Fatal(err)
	}
	return asset
}

func TestSearchFindsAuthorPublicDraftAcrossAllScopes(t *testing.T) {
	service, repository := searchTestService(t)
	asset := searchTestAsset(t, repository, "code-reviewer", "owner", assetlibrary.ScopePublic)
	actor := principal("owner", "workspace-a", identity.WorkspaceMember)
	result, err := service.Search(t.Context(), actor, assetlibrary.SearchRequest{Query: "  代码审查  ", Kind: assetlibrary.KindAgent, WorkspaceID: "workspace-a"})
	if err != nil || result.Total != 1 || result.HasMore || len(result.Assets) != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	match := result.Assets[0]
	if match.ID != asset.ID || match.Scope != assetlibrary.ScopePublic || match.WorkspaceID != "" || match.AuthorUserID != "owner" || match.Revision != 7 || !match.HasDraft || !match.CanMaintain || match.DraftVersion != "2.3.4" || match.LatestVersion != "" {
		t.Fatalf("public author draft=%+v", match)
	}
	want := []assetlibrary.ListFilter{{Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.KindAgent, WorkspaceID: "workspace-a"}, {Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindAgent}}
	if !reflect.DeepEqual(repository.filters, want) {
		t.Fatalf("scopes=%+v, want %+v", repository.filters, want)
	}
	raw, err := json.Marshal(result)
	if err != nil || !strings.Contains(string(raw), `"assetId":"code-reviewer"`) {
		t.Fatalf("wire=%s err=%v", raw, err)
	}
	for _, private := range []string{"private-search-instructions", "content", "instructions", "maintenanceWorkspaceId"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("private asset details escaped search projection: %s", raw)
		}
	}
}

func TestSearchPreservesDraftVisibilityForOrdinaryWorkspaceMembers(t *testing.T) {
	service, repository := searchTestService(t)
	searchTestAsset(t, repository, "own-public", "owner", assetlibrary.ScopePublic)
	searchTestAsset(t, repository, "foreign-public-draft", "other", assetlibrary.ScopePublic)
	searchTestAsset(t, repository, "foreign-workspace-role", "other", assetlibrary.ScopeWorkspace)
	searchTestPublishedAsset(t, repository)
	searchTestIsolatedAsset(t, repository)
	actor := principal("owner", "workspace-a", identity.WorkspaceMember)
	result, err := service.Search(t.Context(), actor, assetlibrary.SearchRequest{Query: "代码审查", WorkspaceID: "workspace-a"})
	// 同工作区成员可以读取编辑草稿；其他工作区仍隔离。
	if err != nil || result.Total != 4 {
		t.Fatalf("visible assets=%+v err=%v", result, err)
	}
	for _, match := range result.Assets {
		switch match.ID {
		case "own-public":
			if !match.CanMaintain || !match.HasDraft || match.Revision == 0 {
				t.Fatalf("author maintenance projection = %+v", match)
			}
		case "foreign-workspace-role", "foreign-public-draft", "foreign-public-release":
			if !match.CanMaintain || !match.HasDraft || match.Revision == 0 {
				t.Fatalf("workspace member maintenance projection = %+v", match)
			}
		default:
			t.Fatalf("invisible asset escaped authorization: %+v", match)
		}
	}
	outsider := principal("reader", "workspace-c", identity.WorkspaceMember)
	public, err := service.Search(t.Context(), outsider, assetlibrary.SearchRequest{Query: "代码审查", WorkspaceID: "workspace-c"})
	if err != nil || public.Total != 1 {
		t.Fatalf("outside workspace discovery = %+v, %v", public, err)
	}
	match := public.Assets[0]
	if match.ID != "foreign-public-release" || match.CanMaintain || match.HasDraft || match.Revision != 0 {
		t.Fatalf("public reader received maintenance fields: %+v", match)
	}
}

func searchTestPublishedAsset(t *testing.T, repository assetlibrary.Repository) {
	t.Helper()
	asset := searchTestAsset(t, repository, "foreign-public-release", "other", assetlibrary.ScopePublic)
	asset.LatestVersion = "1.0.0"
	asset.Releases = []assetlibrary.Release{{Version: "1.0.0", Scope: assetlibrary.ScopePublic, Content: asset.Draft.Content}}
	asset.Revision++
	if _, err := repository.Save(t.Context(), asset, asset.Revision-1, "fixture"); err != nil {
		t.Fatal(err)
	}
}

func searchTestIsolatedAsset(t *testing.T, repository assetlibrary.Repository) {
	t.Helper()
	asset := searchTestAsset(t, repository, "foreign-workspace", "other", assetlibrary.ScopeWorkspace)
	asset.MaintenanceWorkspaceID = "workspace-b"
	asset.Revision++
	if _, err := repository.Save(t.Context(), asset, asset.Revision-1, "fixture"); err != nil {
		t.Fatal(err)
	}
}

func TestSearchMatchesNamesKindsAndCurrentManagedRoles(t *testing.T) {
	service, repository := searchTestService(t)
	searchTestAsset(t, repository, "Mixed-Case-Reviewer", "owner", assetlibrary.ScopeWorkspace)
	for _, asset := range []assetlibrary.Asset{
		{ID: "flow", Name: "flow-reviewer", DisplayName: "Flow Reviewer", Kind: assetlibrary.KindFlow, Scope: assetlibrary.ScopeWorkspace, MaintenanceWorkspaceID: "workspace-a", Status: assetlibrary.StatusActive, AuthorUserID: "owner", Revision: 3, Draft: &assetlibrary.Draft{Content: json.RawMessage(`{"private":"do-not-export"}`)}},
		{ID: "old-agent", Name: "external-reviewer", DisplayName: "Legacy Reviewer", Kind: assetlibrary.KindAgent, Scope: assetlibrary.ScopeWorkspace, MaintenanceWorkspaceID: "workspace-a", Status: assetlibrary.StatusActive, AuthorUserID: "owner", Draft: &assetlibrary.Draft{Content: validAgentCard(t)}},
		{ID: "inactive", Name: "inactive-reviewer", DisplayName: "Inactive Reviewer", Kind: assetlibrary.KindFlow, Scope: assetlibrary.ScopeWorkspace, MaintenanceWorkspaceID: "workspace-a", Status: assetlibrary.StatusUnpublished, AuthorUserID: "owner"},
		{ID: "legacy-skill", Name: "readonly-reviewer", DisplayName: "Readonly Reviewer", Kind: assetlibrary.KindSkill, Scope: assetlibrary.ScopeWorkspace, MaintenanceWorkspaceID: "workspace-a", Status: assetlibrary.StatusActive, AuthorUserID: "owner", RegistryCapabilityID: "workspace_private:workspace-a:skill:readonly-reviewer"},
	} {
		if _, err := repository.Create(t.Context(), asset); err != nil {
			t.Fatal(err)
		}
	}
	actor := principal("owner", "workspace-a", identity.WorkspaceMember)
	for _, test := range []struct {
		query string
		kind  assetlibrary.Kind
		count int
	}{
		{"rEvIeWeR", "", 3}, {"REVIEWER", assetlibrary.KindAgent, 1}, {"reviewer", assetlibrary.KindFlow, 1}, {"not-here", "", 0}, {"readonly", assetlibrary.KindSkill, 1},
	} {
		result, err := service.Search(t.Context(), actor, assetlibrary.SearchRequest{Query: test.query, Kind: test.kind, WorkspaceID: "workspace-a"})
		if err != nil || result.Total != test.count || result.Assets == nil {
			t.Fatalf("query=%s kind=%s result=%+v err=%v", test.query, test.kind, result, err)
		}
		if test.kind == assetlibrary.KindFlow && (result.Assets[0].DraftVersion != "" || result.Assets[0].Revision != 3) {
			t.Fatalf("invented a non-agent draft version: %+v", result.Assets[0])
		}
		if test.kind == assetlibrary.KindSkill && result.Assets[0].CanMaintain {
			t.Fatalf("legacy readonly alias acquired maintenance rights: %+v", result.Assets[0])
		}
	}
}

func TestSearchMatchesAnyTokenAcrossNameAndDisplayName(t *testing.T) {
	service, repository := searchTestService(t)
	if _, err := repository.Create(t.Context(), assetlibrary.Asset{ID: "weather-mcp", Name: "weather-mcp", DisplayName: "获取实时天气", Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopeWorkspace, MaintenanceWorkspaceID: "workspace-a", Status: assetlibrary.StatusActive, AuthorUserID: "owner", Revision: 1, Draft: &assetlibrary.Draft{Content: json.RawMessage(`{"mcpServers":{"weather-mcp":{"url":"https://weather.example.test/mcp"}}}`)}}); err != nil {
		t.Fatal(err)
	}
	actor := principal("owner", "workspace-a", identity.WorkspaceMember)
	for _, test := range []struct {
		query string
		count int
	}{
		{"weather", 1}, {"天气", 1}, {"weather 天气 API", 1}, {"WEATHER", 1}, {"weather-api", 0}, {"本地", 0},
	} {
		result, err := service.Search(t.Context(), actor, assetlibrary.SearchRequest{Query: test.query, Kind: assetlibrary.KindMCP, WorkspaceID: "workspace-a"})
		if err != nil || result.Total != test.count {
			t.Fatalf("query=%q total=%d want=%d err=%v", test.query, result.Total, test.count, err)
		}
	}
}

func TestSearchLimitsDeduplicatesAndOrdersStableMatches(t *testing.T) {
	service, repository := searchTestService(t)
	for index := 21; index >= 0; index-- {
		searchTestAsset(t, repository, fmt.Sprintf("reviewer-%02d", index), "owner", assetlibrary.ScopeWorkspace)
	}
	repository.duplicate = true
	actor := principal("owner", "workspace-a", identity.WorkspaceMember)
	for _, test := range []struct{ limit, count int }{{0, 20}, {1, 1}, {50, 22}} {
		result, err := service.Search(t.Context(), actor, assetlibrary.SearchRequest{Query: "reviewer", WorkspaceID: "workspace-a", Limit: test.limit})
		if err != nil || result.Total != 22 || len(result.Assets) != test.count || result.HasMore != (test.count < 22) {
			t.Fatalf("limit=%d result=%+v err=%v", test.limit, result, err)
		}
		ids := make([]string, 0, len(result.Assets))
		for _, match := range result.Assets {
			ids = append(ids, match.ID)
		}
		if !slices.IsSorted(ids) || ids[0] != "reviewer-00" {
			t.Fatalf("unstable order: %v", ids)
		}
	}
}

func TestSearchRejectsInvalidInputsBeforeListing(t *testing.T) {
	actor := principal("owner", "workspace-a", identity.WorkspaceMember)
	for _, request := range []assetlibrary.SearchRequest{
		{Query: " ", WorkspaceID: "workspace-a"}, {Query: strings.Repeat("代", 201), WorkspaceID: "workspace-a"},
		{Query: "review", Kind: "invalid", WorkspaceID: "workspace-a"},
		{Query: "review", WorkspaceID: "workspace-a", Limit: -1}, {Query: "review", WorkspaceID: "workspace-a", Limit: 51},
	} {
		service, repository := searchTestService(t)
		if _, err := service.Search(t.Context(), actor, request); !errors.Is(err, assetlibrary.ErrInvalid) || len(repository.filters) != 0 {
			t.Fatalf("request=%+v err=%v calls=%d", request, err, len(repository.filters))
		}
	}
	for _, workspace := range []string{"", "workspace-b"} {
		service, repository := searchTestService(t)
		if _, err := service.Search(t.Context(), actor, assetlibrary.SearchRequest{Query: "review", WorkspaceID: workspace}); !errors.Is(err, assetlibrary.ErrForbidden) || len(repository.filters) != 0 {
			t.Fatalf("workspace=%s err=%v calls=%d", workspace, err, len(repository.filters))
		}
	}
	service, _ := searchTestService(t)
	if _, err := service.Search(t.Context(), actor, assetlibrary.SearchRequest{Query: strings.Repeat("代", 200), WorkspaceID: "workspace-a"}); err != nil {
		t.Fatalf("valid 200-character query rejected: %v", err)
	}
}

func TestSearchDoesNotReturnPartialMatchesOnScopeFailure(t *testing.T) {
	actor := principal("owner", "workspace-a", identity.WorkspaceMember)
	for index, scope := range []assetlibrary.Scope{assetlibrary.ScopeWorkspace, assetlibrary.ScopePublic} {
		service, repository := searchTestService(t)
		searchTestAsset(t, repository, "reviewer", "owner", assetlibrary.ScopeWorkspace)
		repository.failScope, repository.failure = scope, errors.New("dependency unavailable")
		result, err := service.Search(t.Context(), actor, assetlibrary.SearchRequest{Query: "reviewer", WorkspaceID: "workspace-a"})
		if !errors.Is(err, repository.failure) || result.Total != 0 || len(result.Assets) != 0 || len(repository.filters) != index+1 {
			t.Fatalf("failedScope=%s result=%+v err=%v filters=%+v", scope, result, err, repository.filters)
		}
	}
}

func TestSearchHonorsCancellationBeforeReading(t *testing.T) {
	service, repository := searchTestService(t)
	actor := principal("owner", "workspace-a", identity.WorkspaceMember)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err := service.Search(ctx, actor, assetlibrary.SearchRequest{Query: "review", WorkspaceID: "workspace-a"})
	if !errors.Is(err, context.Canceled) || result.Total != 0 || len(repository.filters) != 0 {
		t.Fatalf("result=%+v err=%v filters=%+v", result, err, repository.filters)
	}
}
