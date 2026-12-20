package application

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

type shareAssetsFixture struct {
	get    func(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
	list   func(context.Context, identity.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error)
	create func(context.Context, identity.Principal, assetlibrary.CreateRequest) (assetlibrary.Asset, error)
	save   func(context.Context, identity.Principal, assetlibrary.SaveDraftRequest) (assetlibrary.Asset, error)
}

func (f shareAssetsFixture) Get(ctx context.Context, p identity.Principal, id string) (assetlibrary.Asset, error) {
	if f.get == nil {
		return assetlibrary.Asset{}, errors.New("unexpected get")
	}
	return f.get(ctx, p, id)
}

func (f shareAssetsFixture) List(ctx context.Context, p identity.Principal, request assetlibrary.ListRequest) ([]assetlibrary.Asset, error) {
	if f.list == nil {
		return nil, errors.New("unexpected list")
	}
	return f.list(ctx, p, request)
}

func (f shareAssetsFixture) Create(ctx context.Context, p identity.Principal, request assetlibrary.CreateRequest) (assetlibrary.Asset, error) {
	if f.create == nil {
		return assetlibrary.Asset{}, errors.New("unexpected create")
	}
	return f.create(ctx, p, request)
}

func (f shareAssetsFixture) SaveDraft(ctx context.Context, p identity.Principal, request assetlibrary.SaveDraftRequest) (assetlibrary.Asset, error) {
	if f.save == nil {
		return assetlibrary.Asset{}, errors.New("unexpected save")
	}
	return f.save(ctx, p, request)
}

func shareTestValue() employee.Instance {
	return employee.Instance{EmployeeID: "emp-1", AuthoringWorkspaceID: "ws", DisplayName: "员工", Configuration: &employee.Configuration{Responsibility: "职责", Instructions: "步骤", Capabilities: []employee.CapabilityRef{}}}
}

func shareTestPrincipal() identity.Principal {
	return identity.Principal{SubjectID: "alice", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
}

func newEmployeeShareLibrary(t *testing.T) *assetlibrary.Service {
	t.Helper()
	service, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetAgentCapabilityValidator(allowManagedCapabilities{}); err != nil {
		t.Fatal(err)
	}
	return service
}

func TestEmployeeDefinitionSaveCreatesAvailableWorkspaceAssetAndReplays(t *testing.T) {
	t.Parallel()
	service := newEmployeeShareLibrary(t)
	publisher := employeeSharePublisher{assets: service}
	value := shareTestValue()
	result, err := publisher.SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value)
	if err != nil {
		t.Fatal(err)
	}
	if result.AssetID == "" || result.ReleaseID == "" || result.Version == "" {
		t.Fatalf("missing executable definition: %#v", result)
	}
	list, err := service.List(t.Context(), shareTestPrincipal(), assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "ws", Kind: assetlibrary.KindAgent})
	if err != nil || len(list) != 1 || list[0].ID != result.AssetID {
		t.Fatalf("workspace catalogue = %#v err=%v", list, err)
	}
	asset := list[0]
	if asset.Name != "employee-emp-1" || asset.MaintenanceWorkspaceID != "ws" || asset.Status != assetlibrary.StatusActive || asset.LatestVersion != result.Version || !sameEmployeeDefinition(latestSharedRelease(asset).Content, value) {
		t.Fatalf("saved definition = %#v", asset)
	}
	// 模拟资产已成功、员工指针尚未保存的重试，不能创建第二份资产或快照。
	replayed, err := publisher.SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value)
	if err != nil || replayed != result {
		t.Fatalf("replay = %#v err=%v", replayed, err)
	}
}

func TestEmployeeDefinitionAvatarUpdatesSameAsset(t *testing.T) {
	t.Parallel()
	service := newEmployeeShareLibrary(t)
	publisher := employeeSharePublisher{assets: service}
	value := shareTestValue()
	first, err := publisher.SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value)
	if err != nil {
		t.Fatal(err)
	}
	value.ShareAssetID = first.AssetID
	value.AvatarPreset = "sphere-rose"
	updated, err := publisher.SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value)
	if err != nil || updated.AssetID != first.AssetID || updated.ReleaseID == first.ReleaseID {
		t.Fatalf("updated = %#v first=%#v err=%v", updated, first, err)
	}
	asset, err := service.Get(t.Context(), shareTestPrincipal(), first.AssetID)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := assetlibrary.ParseAgentContent(latestSharedRelease(asset).Content)
	if err != nil || parsed.ManagedRole == nil || parsed.ManagedRole.AvatarPreset != "sphere-rose" {
		t.Fatalf("definition = %#v err=%v", parsed, err)
	}
	replay, err := publisher.SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value)
	if err != nil || replay != updated {
		t.Fatalf("replay = %#v err=%v", replay, err)
	}
}

func TestEmployeeShareChangesVisibilityOnSameAssetAndPreservesPublicOnSave(t *testing.T) {
	t.Parallel()
	service := newEmployeeShareLibrary(t)
	publisher := employeeSharePublisher{assets: service}
	value := shareTestValue()
	workspace, err := publisher.SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value)
	if err != nil {
		t.Fatal(err)
	}
	value.ShareAssetID = workspace.AssetID
	public, err := publisher.ShareEmployee(t.Context(), shareTestPrincipal(), value, employee.ShareRequest{Scope: "public", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || public.AssetID != workspace.AssetID || public.ReleaseID == workspace.ReleaseID {
		t.Fatalf("public = %#v workspace=%#v err=%v", public, workspace, err)
	}
	value.DisplayName = "更新员工"
	value.Configuration.Instructions = "更新步骤"
	updated, err := publisher.SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value)
	if err != nil || updated.AssetID != public.AssetID || updated.ReleaseID == public.ReleaseID {
		t.Fatalf("updated = %#v err=%v", updated, err)
	}
	asset, err := service.Get(t.Context(), shareTestPrincipal(), updated.AssetID)
	if err != nil || asset.Scope != assetlibrary.ScopePublic || asset.MaintenanceWorkspaceID != "ws" || asset.DisplayName != value.DisplayName || !sameEmployeeDefinition(asset.Draft.Content, value) {
		t.Fatalf("public asset = %#v err=%v", asset, err)
	}
	publicList, err := service.List(t.Context(), shareTestPrincipal(), assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindAgent})
	if err != nil || len(publicList) != 1 || publicList[0].ID != workspace.AssetID {
		t.Fatalf("public catalogue = %#v err=%v", publicList, err)
	}
	workspaceList, err := service.List(t.Context(), shareTestPrincipal(), assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "ws", Kind: assetlibrary.KindAgent})
	if err != nil || len(workspaceList) != 0 {
		t.Fatalf("old workspace duplicate = %#v err=%v", workspaceList, err)
	}
	returned, err := publisher.ShareEmployee(t.Context(), shareTestPrincipal(), value, employee.ShareRequest{Scope: "workspace", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || returned.AssetID != workspace.AssetID {
		t.Fatalf("return workspace = %#v err=%v", returned, err)
	}
	asset, err = service.Get(t.Context(), shareTestPrincipal(), returned.AssetID)
	if err != nil || asset.Scope != assetlibrary.ScopeWorkspace || asset.MaintenanceWorkspaceID != "ws" {
		t.Fatalf("returned asset = %#v err=%v", asset, err)
	}
}

func TestEmployeeDefinitionRecoversLegacyPublicAsset(t *testing.T) {
	t.Parallel()
	for _, withPointer := range []bool{false, true} {
		t.Run(map[bool]string{false: "name recovery", true: "stored pointer"}[withPointer], func(t *testing.T) {
			service := newEmployeeShareLibrary(t)
			value := shareTestValue()
			content, err := employeeDefinitionContent(value, "1.0.0")
			if err != nil {
				t.Fatal(err)
			}
			legacy, err := service.Create(t.Context(), shareTestPrincipal(), assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindAgent, Name: "employee-emp-1-public", DisplayName: value.DisplayName, Content: content, Scope: assetlibrary.ScopePublic, WorkspaceID: "ws"})
			if err != nil {
				t.Fatal(err)
			}
			if withPointer {
				value.ShareAssetID = legacy.ID
			}
			result, err := (employeeSharePublisher{assets: service}).SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value)
			if err != nil || result.AssetID != legacy.ID || result.Version != legacy.LatestVersion {
				t.Fatalf("legacy recovery = %#v err=%v", result, err)
			}
		})
	}
}

func TestEmployeeShareRejectsMissingDependenciesAndForeignWorkspace(t *testing.T) {
	t.Parallel()
	value := shareTestValue()
	if _, err := (employeeSharePublisher{}).SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("nil assets error = %v", err)
	}
	value.Configuration = nil
	if _, err := (employeeSharePublisher{assets: shareAssetsFixture{}}).SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), value); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("nil configuration error = %v", err)
	}
	fixture := shareAssetsFixture{list: func(context.Context, identity.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error) {
		return []assetlibrary.Asset{{ID: "asset-1", Name: "employee-emp-1", MaintenanceWorkspaceID: "other"}}, nil
	}}
	if _, err := (employeeSharePublisher{assets: fixture}).SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), shareTestValue()); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("foreign maintenance error = %v", err)
	}
}

func TestEmployeeDefinitionMapsDependencyFailures(t *testing.T) {
	t.Parallel()
	listEmpty := func(context.Context, identity.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error) {
		return nil, nil
	}
	cases := []struct {
		name   string
		assets shareAssetsFixture
		want   error
	}{
		{name: "list", assets: shareAssetsFixture{list: func(context.Context, identity.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error) {
			return nil, assetlibrary.ErrForbidden
		}}, want: employee.ErrForbidden},
		{name: "create", assets: shareAssetsFixture{list: listEmpty, create: func(context.Context, identity.Principal, assetlibrary.CreateRequest) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{}, assetlibrary.ErrInvalid
		}}, want: employee.ErrInvalid},
		{name: "missing executable release", assets: shareAssetsFixture{list: listEmpty, create: func(context.Context, identity.Principal, assetlibrary.CreateRequest) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{ID: "asset-1"}, nil
		}}, want: employee.ErrUnavailable},
		{name: "save", assets: shareAssetsFixture{list: func(context.Context, identity.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error) {
			return []assetlibrary.Asset{{ID: "asset-1", Name: "employee-emp-1", Scope: assetlibrary.ScopeWorkspace, MaintenanceWorkspaceID: "ws"}}, nil
		}, save: func(context.Context, identity.Principal, assetlibrary.SaveDraftRequest) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{}, assetlibrary.ErrInvalid
		}}, want: employee.ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := (employeeSharePublisher{assets: tc.assets}).SaveEmployeeDefinition(t.Context(), shareTestPrincipal(), shareTestValue()); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v want=%v", err, tc.want)
			}
		})
	}
}

func TestEmployeeShareDefinitionHelpersRejectMalformedInput(t *testing.T) {
	t.Parallel()
	if _, err := employeeDefinitionContent(employee.Instance{EmployeeID: "emp-1"}, "1.0.0"); !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("nil configuration error = %v", err)
	}
	for _, raw := range []string{"not-json", "{}"} {
		if sameEmployeeDefinition([]byte(raw), shareTestValue()) {
			t.Fatalf("malformed definition accepted: %s", raw)
		}
	}
	asset := assetlibrary.Asset{LatestVersion: "missing", Releases: []assetlibrary.Release{{ID: "first", Version: "1.0.0"}}}
	if latestSharedRelease(asset) != nil {
		t.Fatal("missing executable version accepted")
	}
}
