package state

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

// 同一意图只能由原用户/client、原来源读取，旧 grant 和 fence 不影响去重。
func TestWorkspaceReceiptSourceAndOwnerRemainImmutable(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-binding")
	ctx, now := context.Background(), time.Now().UTC()
	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "user-a/client-a")
	reserved, created, err := store.ReserveWorkspaceFile(ctx, value, "", resource.SourceFence, now)
	if err != nil || !created || reserved.SourceFence != resource.SourceFence {
		t.Fatalf("grant-free reservation: receipt=%#v created=%t err=%v", reserved, created, err)
	}
	for name, alter := range map[string]func(*WorkspaceFileReceipt){
		"holder":     func(v *WorkspaceFileReceipt) { v.HolderID = "user-a/client-b" },
		"generation": func(v *WorkspaceFileReceipt) { v.Generation++ },
		"source":     func(v *WorkspaceFileReceipt) { v.SourceFence = "source-b" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := reserved
			alter(&changed)
			if _, replay, reserveErr := store.ReserveWorkspaceFile(ctx, changed, "legacy-grant", changed.SourceFence, now); reserveErr == nil || replay {
				t.Fatalf("changed binding admitted: created=%t err=%v", replay, reserveErr)
			}
			changed.Phase = workspaceedit.PhaseApplying
			if err := store.AdvanceWorkspaceFile(ctx, changed, workspaceedit.PhaseReserved, now); err == nil {
				t.Fatal("CAS replaced original owner/source")
			}
		})
	}
	value.Fence = 900
	if _, created, err := store.ReserveWorkspaceFile(ctx, value, "expired-grant", resource.SourceFence, now); err != nil || created {
		t.Fatalf("legacy compatibility fields changed deduplication: created=%t err=%v", created, err)
	}
}

// 老数据库没有 SourceFence 字段；同代次资源可证明来源，但不能把旧意图迁到新来源。
func TestLegacyWorkspaceReceiptWithoutSourceFieldRemainsReadable(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-legacy")
	ctx, now := context.Background(), time.Now().UTC()
	value := pendingWorkspaceReceipt(resource, "legacy-request", "legacy-digest", "holder-a")
	stored, _, err := store.ReserveWorkspaceFile(ctx, value, "", resource.SourceFence, now)
	if err != nil {
		t.Fatal(err)
	}
	stored.SourceFence = ""
	raw, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`UPDATE workspace_file_receipts SET document=? WHERE resource=? AND request=?`, raw, resource.ID, value.RequestID); err != nil {
		t.Fatal(err)
	}
	if _, created, err := store.ReserveWorkspaceFile(ctx, value, "", resource.SourceFence, now); err != nil || created {
		t.Fatalf("legacy receipt not deduplicated: created=%t err=%v", created, err)
	}
	if _, created, err := store.ReserveWorkspaceFile(ctx, value, "", "source-b", now); err == nil || created {
		t.Fatalf("legacy receipt rebound to new source: created=%t err=%v", created, err)
	}
}

func TestSealWorkspaceFileRejectsChangedRootFacts(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-seal")
	changed := resource
	changed.SourceFence = "source-b"
	if _, err := store.SealWorkspaceFile(context.Background(), changed, "request-a", "holder-a", "inputs", time.Now()); err == nil {
		t.Fatal("tombstone bound to an unregistered source")
	}
}

// 新代次不能把旧收据重写成新来源的封存结果；旧收据仍可按原主体查询。
func TestSealWorkspaceFilePreservesReceiptFromPreviousGeneration(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-old-generation")
	ctx, now := context.Background(), time.Now().UTC()
	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	if _, _, err := store.ReserveWorkspaceFile(ctx, value, "", resource.SourceFence, now); err != nil {
		t.Fatal(err)
	}
	resource.Generation++
	resource.SourceFence = "new-source"
	if err := store.RegisterWorkspaceResource(ctx, resource); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SealWorkspaceFile(ctx, resource, value.RequestID, value.HolderID, "inputs", now); err == nil {
		t.Fatal("sealing rebound existing receipt to a new source")
	}
	receipt, err := store.QueryWorkspaceFile(ctx, resource.ID, value.RequestID, value.HolderID)
	if err != nil || receipt.Generation != value.Generation || receipt.SourceFence != value.SourceFence || receipt.Phase != workspaceedit.PhaseReserved {
		t.Fatalf("existing receipt changed: receipt=%#v err=%v", receipt, err)
	}
}

func TestUnknownWorkspaceReceiptDoesNotBlockIndependentCommand(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-unknown")
	ctx, now := context.Background(), time.Now().UTC()
	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	if _, _, err := store.ReserveWorkspaceFile(ctx, value, "", resource.SourceFence, now); err != nil {
		t.Fatal(err)
	}
	if err := store.RecoverWorkspaceFiles(ctx, now); err != nil {
		t.Fatal(err)
	}
	unknown, err := store.QueryWorkspaceFile(ctx, resource.ID, value.RequestID, value.HolderID)
	if err != nil || unknown.Phase != workspaceedit.PhaseUnknown || !unknown.WasUnknown {
		t.Fatalf("reserved recovery lost uncertainty: receipt=%#v err=%v", unknown, err)
	}
	other := value
	other.RequestID, other.Digest = "request-b", "digest-b"
	if _, created, err := store.ReserveWorkspaceFile(ctx, other, "", resource.SourceFence, now); err != nil || !created {
		t.Fatalf("unknown receipt blocked independent command: created=%t err=%v", created, err)
	}
	if _, created, err := store.ReserveWorkspaceFile(ctx, value, "", resource.SourceFence, now); err != nil || created {
		t.Fatalf("unknown receipt was replayed: created=%t err=%v", created, err)
	}
}
