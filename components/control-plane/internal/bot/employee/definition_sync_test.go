package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type pointerFailureStore struct {
	*memoryEmployeeStore
	fail bool
}

func (s *pointerFailureStore) SaveShare(ctx context.Context, owner, id, assetID, version string, employeeRevision, expectedRevision uint64, editor string) error {
	if s.fail {
		s.fail = false
		return ErrUnavailable
	}
	return s.memoryEmployeeStore.SaveShare(ctx, owner, id, assetID, version, employeeRevision, expectedRevision, editor)
}

func TestDefinitionSyncRetriesPointerFailureWithoutCreatingAnotherEmployee(t *testing.T) {
	store := &pointerFailureStore{memoryEmployeeStore: newMemoryEmployeeStore(), fail: true}
	calls := 0
	var id string
	service := New(Config{Store: store, SharePublisher: currentDefinitionPublisher{save: func(_ context.Context, _ iam.Principal, value Instance) (ShareResult, error) {
		calls++
		if id != "" && id != value.EmployeeID {
			t.Fatal("pointer retry created another employee")
		}
		id = value.EmployeeID
		return ShareResult{AssetID: "asset", ReleaseID: "release", Version: "current"}, nil
	}}})
	if _, err := service.Save(t.Context(), memberPrincipal("alice"), "create", definitionSaveRequest()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("pointer failure = %v", err)
	}
	if len(store.rows) != 1 || store.rows[id].ShareAssetID != "" {
		t.Fatalf("partial pointer save = %#v", store.rows)
	}
	retried, err := service.Save(t.Context(), memberPrincipal("alice"), "create", definitionSaveRequest())
	if err != nil || calls != 2 || retried.EmployeeID != id || retried.ShareAssetID != "asset" || retried.Revision != 1 {
		t.Fatalf("pointer retry = %#v err=%v calls=%d", retried, err, calls)
	}
}

func TestSetAvatarRetriesDefinitionSyncAfterPointerFailure(t *testing.T) {
	store := &pointerFailureStore{memoryEmployeeStore: newMemoryEmployeeStore(Instance{EmployeeID: "employee", OwnerUserID: "alice", Kind: Professional, Lifecycle: Active, Revision: 1, AuthoringWorkspaceID: "ws", ShareAssetID: "asset", Configuration: &Configuration{Instructions: "核对来源"}}), fail: true}
	calls := 0
	service := New(Config{Store: store, SharePublisher: currentDefinitionPublisher{save: func(_ context.Context, _ iam.Principal, value Instance) (ShareResult, error) {
		calls++
		if value.EmployeeID != "employee" || value.ShareAssetID != "asset" || value.AvatarPreset != "sphere-rose" || value.Revision != 2 {
			t.Fatalf("definition = %#v", value)
		}
		return ShareResult{AssetID: "asset", ReleaseID: "release", Version: "current"}, nil
	}}})
	request := SetAvatarRequest{EmployeeID: "employee", ExpectedRevision: 1, AvatarPreset: "sphere-rose"}
	if _, err := service.SetAvatar(t.Context(), memberPrincipal("alice"), "avatar", request); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("pointer failure = %v", err)
	}
	if value := store.rows["employee"]; value.Revision != 2 || value.AvatarPreset != "sphere-rose" {
		t.Fatalf("committed avatar = %#v", value)
	}
	value, err := service.SetAvatar(t.Context(), memberPrincipal("alice"), "avatar", request)
	if err != nil || calls != 2 || value.Revision != 2 || value.ShareAssetID != "asset" || value.ShareEmployeeRevision != 2 {
		t.Fatalf("retry = %#v err=%v calls=%d", value, err, calls)
	}
}

type currentDefinitionPublisher struct {
	fixedSharePublisher
	save func(context.Context, iam.Principal, Instance) (ShareResult, error)
}

func (p currentDefinitionPublisher) SaveEmployeeDefinition(ctx context.Context, principal iam.Principal, value Instance) (ShareResult, error) {
	return p.save(ctx, principal, value)
}

func definitionSaveRequest() SaveRequest {
	return SaveRequest{DisplayName: "Workspace 员工", Configuration: Configuration{Instructions: "核对来源"}, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
}

func TestWorkspaceEmployeeCreationRetriesDefinitionFailureWithSameIdentity(t *testing.T) {
	store := newMemoryEmployeeStore()
	calls := 0
	var id string
	publisher := currentDefinitionPublisher{save: func(_ context.Context, _ iam.Principal, value Instance) (ShareResult, error) {
		calls++
		if value.AuthoringWorkspaceID != "ws" || value.Revision != 1 {
			t.Fatalf("definition value = %#v", value)
		}
		if calls == 1 {
			id = value.EmployeeID
			return ShareResult{}, ErrUnavailable
		}
		if value.EmployeeID != id {
			t.Fatalf("retry created a different employee: %q != %q", value.EmployeeID, id)
		}
		return ShareResult{AssetID: "asset", ReleaseID: "release", Version: "current"}, nil
	}}
	service := New(Config{Store: store, SharePublisher: publisher})
	request := definitionSaveRequest()
	if _, err := service.Save(t.Context(), memberPrincipal("alice"), "create", request); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("partial failure = %v", err)
	}
	if len(store.rows) != 1 || store.rows[id].ShareAssetID != "" {
		t.Fatalf("partial creation = %#v", store.rows)
	}
	created, err := service.Save(t.Context(), memberPrincipal("alice"), "create", request)
	if err != nil || created.EmployeeID != id || created.Revision != 1 || created.ShareAssetID != "asset" || created.ShareEmployeeRevision != 1 || len(store.rows) != 1 {
		t.Fatalf("retry = %#v err=%v rows=%d", created, err, len(store.rows))
	}
}

func TestLegacyWorkspaceEmployeeSaveReconcilesWithoutReadSideEffects(t *testing.T) {
	store := newMemoryEmployeeStore(Instance{EmployeeID: "legacy", OwnerUserID: "alice", Kind: Professional, Lifecycle: Active, Revision: 1, AuthoringWorkspaceID: "ws", DisplayName: "旧员工", Configuration: &Configuration{Instructions: "旧职责"}})
	calls := 0
	service := New(Config{Store: store, SharePublisher: currentDefinitionPublisher{save: func(_ context.Context, p iam.Principal, value Instance) (ShareResult, error) {
		calls++
		if p.SubjectID != "bob" || value.EmployeeID != "legacy" || value.AuthoringWorkspaceID != "ws" {
			t.Fatalf("reconcile = %#v caller=%#v", value, p)
		}
		return ShareResult{AssetID: "legacy-asset", ReleaseID: "release", Version: "current"}, nil
	}}})
	p := memberPrincipal("bob")
	before, err := service.Get(t.Context(), p, "legacy", ExecutionScope{WorkspaceID: "ws"})
	if err != nil || calls != 0 || before.ShareAssetID != "" {
		t.Fatalf("read unexpectedly wrote definition: %#v err=%v calls=%d", before, err, calls)
	}
	updated, err := service.Save(t.Context(), p, "reconcile-legacy", SaveRequest{EmployeeID: before.EmployeeID, ExpectedRevision: before.Revision, DisplayName: before.DisplayName, Configuration: *before.Configuration, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || calls != 1 || updated.ShareAssetID != "legacy-asset" || updated.Revision != 2 || updated.ShareEmployeeRevision != 2 || updated.OwnerUserID != "alice" {
		t.Fatalf("explicit save reconcile = %#v err=%v calls=%d", updated, err, calls)
	}
}

func TestPrivateEmployeeSaveDoesNotPublishWorkspaceDefinition(t *testing.T) {
	service := New(Config{Store: newMemoryEmployeeStore(), SharePublisher: currentDefinitionPublisher{save: func(context.Context, iam.Principal, Instance) (ShareResult, error) {
		t.Fatal("private employee unexpectedly published")
		return ShareResult{}, nil
	}}})
	request := definitionSaveRequest()
	request.WorkspaceID = ""
	value, err := service.Save(t.Context(), memberPrincipal("alice"), "private", request)
	if err != nil || value.AuthoringWorkspaceID != "" || value.ShareAssetID != "" {
		t.Fatalf("private employee = %#v err=%v", value, err)
	}
}

func TestDefinitionSyncReloadsNewConfigurationAfterPointerCASConflict(t *testing.T) {
	store := newMemoryEmployeeStore()
	calls := 0
	service := New(Config{Store: store, SharePublisher: currentDefinitionPublisher{save: func(_ context.Context, _ iam.Principal, value Instance) (ShareResult, error) {
		calls++
		if calls == 1 {
			// 资产写入期间另一个配置命令已提交，第一次指针 CAS 必须失败并重新同步。
			current := store.rows[value.EmployeeID]
			current.Revision++
			configuration := *current.Configuration
			configuration.Instructions = "新配置"
			current.Configuration = &configuration
			store.rows[value.EmployeeID] = current
		} else if value.Revision != 2 || value.Configuration.Instructions != "新配置" {
			t.Fatalf("retry used stale configuration: %#v", value)
		}
		return ShareResult{AssetID: "asset", ReleaseID: "release", Version: "current"}, nil
	}}})
	value, err := service.Save(t.Context(), memberPrincipal("alice"), "create", definitionSaveRequest())
	if err != nil || calls != 2 || value.Revision != 2 || value.ShareEmployeeRevision != 2 {
		t.Fatalf("concurrent sync = %#v err=%v calls=%d", value, err, calls)
	}
}
