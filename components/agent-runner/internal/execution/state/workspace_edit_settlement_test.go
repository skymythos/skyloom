package state

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func TestCheckWorkspaceResourceRejectsEveryChangedSourceFact(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-settlement")
	if err := store.CheckWorkspaceResource(context.Background(), resource); err != nil {
		t.Fatalf("matching workspace resource failed: %v", err)
	}
	for name, alter := range map[string]func(*WorkspaceResource){
		"path":         func(value *WorkspaceResource) { value.Path += "-changed" },
		"identity":     func(value *WorkspaceResource) { value.Identity += "-changed" },
		"generation":   func(value *WorkspaceResource) { value.Generation++ },
		"source fence": func(value *WorkspaceResource) { value.SourceFence += "-changed" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := resource
			alter(&changed)
			var failure *WorkspaceEditError
			err := store.CheckWorkspaceResource(context.Background(), changed)
			if !errors.As(err, &failure) || failure.Code != "source_changed" {
				t.Fatalf("changed source fact err=%v, want source_changed", err)
			}
		})
	}
}

func TestWorkspaceSettlementDatabaseFailuresRemainVisible(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-settlement")
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckWorkspaceResource(context.Background(), resource); err == nil {
		t.Fatal("closed database query was hidden during resource check")
	}
	if _, err := store.SealWorkspaceFile(context.Background(), resource, "request-a", "holder-a", "inputs", time.Now().UTC()); err == nil {
		t.Fatal("closed database query was hidden during request sealing")
	}
}

func TestSealWorkspaceFileIsStableAndBlocksLateReservation(t *testing.T) {
	ctx := context.Background()
	store, root := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-settlement")
	firstTime := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	first, err := store.SealWorkspaceFile(ctx, resource, "request-a", "holder-a", "inputs", firstTime)
	if err != nil {
		t.Fatal(err)
	}
	assertNotStartedReceipt(t, first, resource.ID, "request-a", "holder-a", firstTime)

	duplicate, err := store.SealWorkspaceFile(ctx, resource, "request-a", "holder-a", "artifacts", firstTime.Add(time.Minute))
	if err != nil || duplicate.Phase != first.Phase || duplicate.Result.Code != first.Result.Code || duplicate.CreatedAt != first.CreatedAt || duplicate.UpdatedAt != first.UpdatedAt {
		t.Fatalf("same holder changed settlement: first=%#v duplicate=%#v err=%v", first, duplicate, err)
	}

	late := WorkspaceFileReceipt{ResourceID: resource.ID, RequestID: "request-a", Digest: "late-digest", HolderID: "holder-a", Generation: resource.Generation, Fence: 1, Intent: []byte(`{"action":"write"}`)}
	if receipt, created, reserveErr := store.ReserveWorkspaceFile(ctx, late, "grant-a", resource.SourceFence, firstTime.Add(2*time.Minute)); created || reserveErr == nil || receipt.Phase != workspaceedit.PhaseRejected {
		t.Fatalf("late reservation was admitted: created=%t receipt=%#v err=%v", created, receipt, reserveErr)
	}
	if _, err = store.QueryWorkspaceFile(ctx, resource.ID, "request-a", "holder-b"); err == nil {
		t.Fatal("another holder queried the sealed request")
	}
	if _, err = store.SealWorkspaceFile(ctx, resource, "request-a", "holder-b", "inputs", firstTime.Add(3*time.Minute)); err == nil {
		t.Fatal("another holder replaced the sealed request")
	}
	if _, created, reserveErr := store.ReserveWorkspaceFile(ctx, WorkspaceFileReceipt{ResourceID: resource.ID, RequestID: "request-a", Digest: "foreign-digest", HolderID: "holder-b", Generation: resource.Generation, Fence: 1}, "grant-b", resource.SourceFence, firstTime.Add(4*time.Minute)); created || reserveErr == nil {
		t.Fatalf("another holder overwrote the sealed request: created=%t err=%v", created, reserveErr)
	}

	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	persisted, err := reopened.QueryWorkspaceFile(ctx, resource.ID, "request-a", "holder-a")
	if err != nil {
		t.Fatal(err)
	}
	assertNotStartedReceipt(t, persisted, resource.ID, "request-a", "holder-a", firstTime)
}

func TestSealWorkspaceFilePreservesExistingCompletedAndUnknownReceipts(t *testing.T) {
	for _, phase := range []string{workspaceedit.PhaseCompleted, workspaceedit.PhaseUnknown} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			store, root := openWorkspaceEditStore(t)
			resource := registerEditResource(t, store, "resource-settlement")
			now := time.Date(2026, 10, 15, 9, 0, 0, 0, time.UTC)

			expected := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
			if _, created, err := store.ReserveWorkspaceFile(ctx, expected, "", resource.SourceFence, now); err != nil || !created {
				t.Fatalf("initial receipt: created=%t err=%v", created, err)
			}
			advanceSettlementReceipt(t, store, expected, workspaceedit.PhaseReserved, workspaceedit.PhaseApplying, now.Add(time.Second))
			if phase == workspaceedit.PhaseCompleted {
				advanceSettlementReceipt(t, store, expected, workspaceedit.PhaseApplying, workspaceedit.PhaseApplied, now.Add(2*time.Second))
				advanceSettlementReceipt(t, store, expected, workspaceedit.PhaseApplied, workspaceedit.PhaseCompleted, now.Add(3*time.Second))
			} else {
				expected.Result.Code = "interrupted"
				advanceSettlementReceipt(t, store, expected, workspaceedit.PhaseApplying, workspaceedit.PhaseUnknown, now.Add(2*time.Second))
			}
			before, err := store.QueryWorkspaceFile(ctx, resource.ID, expected.RequestID, expected.HolderID)
			if err != nil {
				t.Fatal(err)
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reopened.Close() }()
			sealed, err := reopened.SealWorkspaceFile(ctx, resource, expected.RequestID, expected.HolderID, "inputs", now.Add(time.Hour))
			if err != nil || sealed.Phase != phase || sealed.Result.Code != before.Result.Code || sealed.UpdatedAt != before.UpdatedAt || sealed.WasUnknown != before.WasUnknown {
				t.Fatalf("seal replaced existing %s receipt: before=%#v after=%#v err=%v", phase, before, sealed, err)
			}
		})
	}
}

func assertNotStartedReceipt(t *testing.T, receipt WorkspaceFileReceipt, resourceID, requestID, holder string, timestamp time.Time) {
	t.Helper()
	if receipt.ResourceID != resourceID || receipt.RequestID != requestID || receipt.HolderID != holder || receipt.Phase != workspaceedit.PhaseRejected || !receipt.Resolved || receipt.CreatedAt != timestamp || receipt.UpdatedAt != timestamp {
		t.Fatalf("unexpected not-started tombstone: %#v", receipt)
	}
	if receipt.Result.ResourceID != resourceID || receipt.Result.RequestID != requestID || receipt.Result.Phase != workspaceedit.PhaseRejected || receipt.Result.Code != "not_started" || receipt.Result.UpdatedAt != timestamp {
		t.Fatalf("unexpected not-started result: %#v", receipt.Result)
	}
}

func advanceSettlementReceipt(t *testing.T, store *Store, receipt WorkspaceFileReceipt, from, to string, now time.Time) {
	t.Helper()
	receipt.Phase, receipt.Result.Phase = to, to
	if err := store.AdvanceWorkspaceFile(context.Background(), receipt, from, now); err != nil {
		t.Fatalf("advance receipt %s -> %s: %v", from, to, err)
	}
}
