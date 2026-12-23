package employee

import (
	"context"
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type fixedSharePublisher struct{ result ShareResult }

func (p fixedSharePublisher) ShareEmployee(context.Context, iam.Principal, Instance, ShareRequest) (ShareResult, error) {
	return p.result, nil
}

// 共享只推进发布指针，不应改变配置 revision，否则已有培养草稿会被无谓判为过期。
func TestShareKeepsConfigurationRevisionAndCultivationBase(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service := New(Config{
		Store:          store,
		SharePublisher: fixedSharePublisher{result: ShareResult{AssetID: "asset", ReleaseID: "release", Version: "1.0.1"}},
		Now:            func() time.Time { return time.Unix(0, 0).UTC() },
	})
	alice := iamPrincipal("alice", "ws")
	scope := ExecutionScope{WorkspaceID: "ws"}
	result, err := service.Share(t.Context(), alice, "share", ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope})
	if err != nil || result.AssetID != "asset" || result.Version != "1.0.1" {
		t.Fatalf("share = %#v %v", result, err)
	}
	value := store.rows["emp"]
	if value.Revision != 1 || value.ShareAssetID != "asset" || value.ShareVersion != "1.0.1" || value.ShareEmployeeRevision != 1 || value.LastEditorUserID != "alice" {
		t.Fatalf("shared employee = %#v", value)
	}
	view, err := service.Get(t.Context(), alice, "emp", scope)
	if err != nil || view.ShareUpdateAvailable {
		t.Fatalf("view = %#v %v", view, err)
	}
	if _, err = service.Share(t.Context(), alice, "stale", ShareRequest{EmployeeID: "emp", ExpectedRevision: 9, Scope: "workspace", ExecutionScope: scope}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale share = %v", err)
	}
}

// 归属 Workspace 成员可以显式共享，直接雇佣的只读实例不能共享。
func TestWorkspaceMemberSharesAuthoredEmployeeButNotReadOnlyHire(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service := New(Config{Store: store, SharePublisher: fixedSharePublisher{result: ShareResult{AssetID: "asset", ReleaseID: "release", Version: "1.0.1"}}})
	bob := memberPrincipal("bob")
	scope := ExecutionScope{WorkspaceID: "ws"}
	result, err := service.Share(t.Context(), bob, "member-share", ShareRequest{EmployeeID: "emp", ExpectedRevision: 1, Scope: "public", ExecutionScope: scope})
	if err != nil || result.AssetID != "asset" || store.rows["emp"].LastEditorUserID != "bob" {
		t.Fatalf("member share = %#v %v", result, err)
	}
	hired := testEmployee("alice", "")
	hired.EmployeeID, hired.ReadOnly = "hired", true
	store.rows["hired"] = hired
	if _, err = service.Share(t.Context(), iamPrincipal("alice", "ws"), "read-only", ShareRequest{EmployeeID: "hired", ExpectedRevision: 1, Scope: "workspace", ExecutionScope: scope}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only share = %v", err)
	}
}
