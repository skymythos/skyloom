package assetlibrary_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func builtinRemotePolicyDefinitions() []assetlibrary.BuiltinMCPDefinition {
	definitions := builtinFixture()
	definitions[0].Name, definitions[0].DisplayName = "remote-tools", "remote-tools"
	for i := range definitions[0].Releases {
		definitions[0].Releases[i].Source = &api.Source{Type: "remote_mcp", URL: "https://mcp.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	}
	return definitions
}

func builtinPolicyFixture(t *testing.T) (*assetlibrary.Service, iam.Principal, iam.Principal, string) {
	t.Helper()
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	definitions := builtinRemotePolicyDefinitions()
	if err := service.SetBuiltinMCPs(definitions); err != nil {
		t.Fatal(err)
	}
	return service, iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}, principal("member", "workspace-a", iam.WorkspaceMember), definitions[0].ID
}

func enableBuiltinPolicy(t *testing.T, s *assetlibrary.Service, id string) {
	t.Helper()
	_, err := s.SaveBuiltinMCPPolicy(t.Context(), iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: id, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBuiltinPolicyDefaultsClosedForEveryReader(t *testing.T) {
	service, admin, member, id := builtinPolicyFixture(t)
	admin.WorkspaceIDs = []string{"workspace-a"}
	for _, p := range []iam.Principal{member, admin} {
		if _, err := service.Get(t.Context(), p, id); !errors.Is(err, assetlibrary.ErrForbidden) {
			t.Fatalf("Get = %v", err)
		}
		list, err := service.List(t.Context(), p, assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindMCP})
		if err != nil || len(list) != 0 {
			t.Fatalf("List = %+v,%v", list, err)
		}
		if _, err := service.ResolveCapability(t.Context(), p, "workspace-a", automation.CapabilityRef{Kind: "mcp", AssetID: id, Version: "1.0.0"}); !errors.Is(err, assetlibrary.ErrForbidden) {
			t.Fatalf("Resolve = %v", err)
		}
	}
	views, err := service.ListBuiltinMCPPolicies(t.Context(), admin)
	if err != nil || len(views) != 1 || views[0].Enabled || views[0].Revision != 0 || !reflect.DeepEqual(views[0].Tools, []string{"new_tool", "old_tool"}) {
		t.Fatalf("admin list = %+v,%v", views, err)
	}
	if _, err := service.ListBuiltinMCPPolicies(t.Context(), member); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestBuiltinPolicyTransitionsRestrictToolsWithoutChangingRelease(t *testing.T) {
	service, admin, member, id := builtinPolicyFixture(t)
	original, _ := assetlibrary.GetRepository(service).Get(t.Context(), id)
	view, err := service.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: id, Enabled: true, AllowedTools: []string{"old_tool"}})
	if err != nil || view.Revision != 1 || view.UpdatedBy != admin.SubjectID {
		t.Fatalf("save = %+v,%v", view, err)
	}
	if err := service.AuthorizeBuiltinTool(t.Context(), id, "old_tool"); err != nil {
		t.Fatal(err)
	}
	if err := service.AuthorizeBuiltinTool(t.Context(), id, "new_tool"); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal(err)
	}
	visible, err := service.Get(t.Context(), member, id)
	if err != nil || !reflect.DeepEqual(original.Releases, visible.Releases) {
		t.Fatalf("release changed: %v", err)
	}
	_, err = service.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: id, Enabled: false, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.AuthorizeBuiltinTool(t.Context(), id, "old_tool"); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := service.Get(t.Context(), member, id); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestBuiltinPolicyValidatesPermissionsCASAndUnknownTools(t *testing.T) {
	service, admin, member, id := builtinPolicyFixture(t)
	for _, p := range []iam.Principal{member, {SubjectID: "ops", PlatformRole: iam.PlatformRoleOperations}, {SubjectID: "svc", Kind: iam.UserKindService, PlatformRole: iam.PlatformRoleAdmin}} {
		if _, err := service.SaveBuiltinMCPPolicy(t.Context(), p, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: id, Enabled: true}); !errors.Is(err, assetlibrary.ErrForbidden) {
			t.Fatal(err)
		}
	}
	for _, tools := range [][]string{{"unknown"}, {"old_tool", "old_tool"}, {"bad name"}} {
		if _, err := service.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: id, Enabled: true, AllowedTools: tools}); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatal(err)
		}
	}
	enableBuiltinPolicy(t, service, id)
	if _, err := service.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: id, Enabled: false}); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatal(err)
	}
	if err := service.AuthorizeBuiltinTool(t.Context(), id, "unknown"); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := service.BuiltinMCPToolPolicy(t.Context(), "unknown"); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatal(err)
	}
	if err := service.UseBuiltinMCPPolicyStore(nil); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestBuiltinPolicyDistinguishesNullEmptyAndOrdinaryAssets(t *testing.T) {
	service, admin, member, id := builtinPolicyFixture(t)
	enableBuiltinPolicy(t, service, id)
	if err := service.AuthorizeBuiltinTool(t.Context(), id, "new_tool"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: id, Enabled: true, AllowedTools: []string{}, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	policy, err := service.BuiltinMCPToolPolicy(t.Context(), id)
	if err != nil || policy.AllowedTools == nil {
		t.Fatalf("policy = %+v,%v", policy, err)
	}
	if err := service.AuthorizeBuiltinTool(t.Context(), id, "old_tool"); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal(err)
	}
	asset, err := service.Create(t.Context(), member, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "ordinary", DisplayName: "Ordinary", Content: []byte(`{"mcpServers":{"ordinary":{"url":"https://mcp.example.test/mcp"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := service.BuiltinMCPToolPolicy(t.Context(), asset.ID)
	if err != nil || ordinary.Builtin || !ordinary.Enabled {
		t.Fatalf("ordinary = %+v,%v", ordinary, err)
	}
	if _, err := service.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: asset.ID, Enabled: true}); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := service.Get(t.Context(), member, asset.ID); err != nil {
		t.Fatal(err)
	}
}

type failingBuiltinPolicyStore struct{ err error }

func (s failingBuiltinPolicyStore) GetBuiltinMCPPolicy(context.Context, string) (assetlibrary.BuiltinMCPPolicy, error) {
	return assetlibrary.BuiltinMCPPolicy{}, s.err
}
func (s failingBuiltinPolicyStore) SaveBuiltinMCPPolicy(context.Context, assetlibrary.BuiltinMCPPolicy, uint64) (assetlibrary.BuiltinMCPPolicy, error) {
	return assetlibrary.BuiltinMCPPolicy{}, s.err
}

func TestBuiltinPolicyStorageFailureClosesEveryPath(t *testing.T) {
	service, admin, member, id := builtinPolicyFixture(t)
	failure := errors.New("policy unavailable")
	if err := service.UseBuiltinMCPPolicyStore(failingBuiltinPolicyStore{failure}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(t.Context(), member, id); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err := service.List(t.Context(), member, assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err := service.ListBuiltinMCPPolicies(t.Context(), admin); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err := service.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: id}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := service.AuthorizeBuiltinTool(t.Context(), id, "old_tool"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

// 两位管理员并发首次开放，仅一笔提交且对应一条审计，过期页面不能恢复旧权限。
func TestBuiltinPolicyConcurrentCASAndDefensiveCopies(t *testing.T) {
	store := assetlibrary.NewMemoryBuiltinMCPPolicyStore()
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			_, err := store.SaveBuiltinMCPPolicy(t.Context(), assetlibrary.BuiltinMCPPolicy{AssetID: "id", Revision: 1, AllowedTools: []string{"read"}}, 0)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, assetlibrary.ErrRevisionConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 || store.AuditCountForTest() != 1 {
		t.Fatalf("success=%d conflicts=%d audit=%d", success, conflicts, store.AuditCountForTest())
	}
	first, _ := store.GetBuiltinMCPPolicy(t.Context(), "id")
	first.AllowedTools[0] = "write"
	second, _ := store.GetBuiltinMCPPolicy(t.Context(), "id")
	if second.AllowedTools[0] != "read" {
		t.Fatal("mutable read")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.GetBuiltinMCPPolicy(ctx, "id"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := store.SaveBuiltinMCPPolicy(ctx, second, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestBuiltinPolicyAdminDirectoryKeepsUnconfiguredAssetsAndSkipsUserAssets(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	definitions := builtinRemotePolicyDefinitions()
	second := definitions[0]
	second.ID, second.Name, second.DisplayName = "a9e6e7e2-07db-4b15-a2b4-80228b76d93a", "a-tools", "a-tools"
	definitions = append(definitions, second)
	if err := service.SetBuiltinMCPs(definitions); err != nil {
		t.Fatal(err)
	}
	ordinary := assetlibrary.Asset{ID: "ordinary", Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopePublic, Status: assetlibrary.StatusActive, Name: "ordinary", Releases: []assetlibrary.Release{{Scope: assetlibrary.ScopePublic}}}
	if _, err := assetlibrary.GetRepository(service).Create(t.Context(), ordinary); err != nil {
		t.Fatal(err)
	}
	views, err := service.ListBuiltinMCPPolicies(t.Context(), admin)
	if err != nil || len(views) != 2 || views[0].Name != "a-tools" || views[1].Name != "remote-tools" {
		t.Fatalf("directory=%+v,%v", views, err)
	}
	for _, view := range views {
		if view.Enabled || view.Revision != 0 {
			t.Fatalf("registration granted access: %+v", view)
		}
	}
	if err := service.AuthorizeBuiltinAsset(t.Context(), ordinary.ID); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal(err)
	}
	if err := service.AuthorizeBuiltinTool(t.Context(), ordinary.ID, "read"); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatal(err)
	}
}
