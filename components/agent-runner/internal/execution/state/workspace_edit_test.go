package state

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func openWorkspaceEditStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, root
}

func registerEditResource(t *testing.T, store *Store, id string) WorkspaceResource {
	t.Helper()
	resource := WorkspaceResource{ID: id, Path: filepath.Join(t.TempDir(), id), Identity: "identity-" + id, SourceFence: "source-1", Generation: 1}
	if err := store.RegisterWorkspaceResource(context.Background(), resource); err != nil {
		t.Fatal(err)
	}
	return resource
}

func TestWorkspaceResourceRegistrationEnforcesIdentityAndGeneration(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	base := WorkspaceResource{ID: "resource-a", Path: filepath.Join(t.TempDir(), "root"), Identity: "identity-a", SourceFence: "source-a", Generation: 1}
	if err := store.RegisterWorkspaceResource(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	updated := base
	updated.Generation = 2
	if err := store.RegisterWorkspaceResource(context.Background(), updated); err != nil {
		t.Fatalf("new generation was rejected: %v", err)
	}
	control, err := store.QueryWorkspaceControl(context.Background(), base.ID, time.Now())
	if err != nil || control.Generation != 2 || control.State != "ready" {
		t.Fatalf("new generation did not fence old control: control=%#v err=%v", control, err)
	}
	for _, changed := range []WorkspaceResource{
		{ID: base.ID, Path: filepath.Join(t.TempDir(), "other"), Identity: base.Identity, SourceFence: base.SourceFence, Generation: 2},
		{ID: base.ID, Path: base.Path, Identity: "identity-other", SourceFence: base.SourceFence, Generation: 2},
		{ID: base.ID, Path: base.Path, Identity: base.Identity, SourceFence: "source-other", Generation: 2},
	} {
		if err = store.RegisterWorkspaceResource(context.Background(), changed); err == nil {
			t.Fatalf("changed resource identity was accepted: %#v", changed)
		}
	}
	if err = store.RegisterWorkspaceResource(context.Background(), WorkspaceResource{ID: "", Path: "path", Identity: "identity", Generation: 1}); err == nil {
		t.Fatal("invalid resource registration was accepted")
	}
	if err = store.RegisterWorkspaceResource(context.Background(), WorkspaceResource{ID: "resource-b", Path: base.Path, Identity: "identity-b", SourceFence: "source-b", Generation: 1}); err == nil {
		t.Fatal("duplicate path registration was accepted")
	}
}

// 启动迁移仅失效历史租约，不能删除旧收据；当前 metadata 不暴露历史权限。
func TestNewRootOwnerInvalidatesGrantsWithoutDeletingReceipts(t *testing.T) {
	ctx := context.Background()
	store, root := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-a")
	now := time.Now().UTC()
	seedLegacyWorkspaceControl(t, store, resource, now)
	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	if _, created, err := store.ReserveWorkspaceFile(ctx, value, "", resource.SourceFence, now); err != nil || !created {
		t.Fatalf("reserve receipt: created=%t err=%v", created, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if err = reopened.InvalidateWorkspaceGrants(ctx); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err = reopened.db.QueryRow(`SELECT document FROM workspace_edit_resources WHERE id=?`, resource.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var migrated WorkspaceResource
	if err = json.Unmarshal(raw, &migrated); err != nil {
		t.Fatal(err)
	}
	if migrated.Control.GrantID != "" || migrated.Control.HolderID != "" || migrated.Control.Fence != 42 || !migrated.Control.ExpiresAt.IsZero() {
		t.Fatalf("historical control survived migration: %#v", migrated.Control)
	}
	control, err := reopened.QueryWorkspaceControl(ctx, resource.ID, now)
	if err != nil || control.State != "ready" || control.GrantID != "" {
		t.Fatalf("new root owner exposed old grant: control=%#v err=%v", control, err)
	}
	unchanged, err := reopened.QueryWorkspaceFile(ctx, resource.ID, value.RequestID, value.HolderID)
	if err != nil || unchanged.Phase != workspaceedit.PhaseReserved {
		t.Fatalf("grant invalidation altered receipt: receipt=%#v err=%v", unchanged, err)
	}
}

func seedLegacyWorkspaceControl(t *testing.T, store *Store, resource WorkspaceResource, now time.Time) {
	t.Helper()
	resource.Control = workspaceedit.Control{ResourceID: resource.ID, Generation: resource.Generation, SourceFence: resource.SourceFence, State: "held", HolderID: "holder-a", ClientID: "client-a", GrantID: "legacy-grant", Fence: 41, ExpiresAt: now.Add(time.Hour)}
	raw, err := json.Marshal(resource)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`UPDATE workspace_edit_resources SET document=? WHERE id=?`, raw, resource.ID); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspacePendingReceiptDoesNotBlockMetadata(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-a")
	now := time.Now().UTC()
	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	if _, created, err := store.ReserveWorkspaceFile(context.Background(), value, "", resource.SourceFence, now); err != nil || !created {
		t.Fatalf("reserve receipt: created=%t err=%v", created, err)
	}
	control, err := store.QueryWorkspaceControl(context.Background(), resource.ID, now)
	if err != nil || control.State != "ready" || control.PendingRequestID != "" {
		t.Fatalf("pending receipt blocked metadata: control=%#v err=%v", control, err)
	}
}

func TestWorkspaceReceiptDeduplicatesAndRejectsChangedIdentity(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-a")
	now := time.Now().UTC()

	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	first, created, err := store.ReserveWorkspaceFile(context.Background(), value, "", resource.SourceFence, now.Add(time.Second))
	if err != nil || !created {
		t.Fatalf("initial reservation: created=%t err=%v", created, err)
	}
	if _, err = store.QueryWorkspaceFile(context.Background(), resource.ID, value.RequestID, "different-holder"); err == nil {
		t.Fatal("receipt query accepted another holder")
	}
	duplicate, created, err := store.ReserveWorkspaceFile(context.Background(), value, "expired-grant", resource.SourceFence, now.Add(2*time.Second))
	if err != nil || created || duplicate.Phase != first.Phase {
		t.Fatalf("duplicate reservation: created=%t receipt=%#v err=%v", created, duplicate, err)
	}
	for _, changed := range []WorkspaceFileReceipt{
		pendingWorkspaceReceipt(resource, "request-a", "different-digest", "holder-a"),
		pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-b"),
	} {
		if _, _, err := store.ReserveWorkspaceFile(context.Background(), changed, "", resource.SourceFence, now.Add(3*time.Second)); err == nil {
			t.Fatal("changed digest or holder reused request ID")
		}
	}
}

func TestWorkspaceReceiptRequiresCurrentSourceWithoutGrant(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	if _, _, err := store.ReserveWorkspaceFile(context.Background(), WorkspaceFileReceipt{}, "", "", time.Now()); err == nil {
		t.Fatal("empty receipt was accepted")
	}
	resource := registerEditResource(t, store, "resource-a")
	now := time.Now().UTC()
	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	changed := value
	changed.Generation++
	if _, _, err := store.ReserveWorkspaceFile(context.Background(), changed, "", resource.SourceFence, now); err == nil {
		t.Fatal("changed generation authorized receipt")
	}
	if _, _, err := store.ReserveWorkspaceFile(context.Background(), value, "", "other-source", now); err == nil {
		t.Fatal("changed source authorized receipt")
	}
	if _, created, err := store.ReserveWorkspaceFile(context.Background(), value, "", resource.SourceFence, now); err != nil || !created {
		t.Fatalf("grant-free source rejected: created=%t err=%v", created, err)
	}
	other := value
	other.RequestID, other.Digest, other.HolderID = "request-b", "digest-b", "holder-b"
	if _, created, err := store.ReserveWorkspaceFile(context.Background(), other, "obsolete-grant", resource.SourceFence, now); err != nil || !created {
		t.Fatalf("independent request blocked: created=%t err=%v", created, err)
	}
}

func TestWorkspaceReceiptCASAndUnknownResolution(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-a")
	now := time.Now().UTC()

	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	receipt, _, err := store.ReserveWorkspaceFile(context.Background(), value, "", resource.SourceFence, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	invalid := receipt
	invalid.Phase = workspaceedit.PhaseCompleted
	if err = store.AdvanceWorkspaceFile(context.Background(), invalid, workspaceedit.PhaseReserved, now.Add(2*time.Second)); err == nil {
		t.Fatal("reserved transitioned directly to completed")
	}
	for _, transition := range []struct{ from, to string }{
		{workspaceedit.PhaseReserved, workspaceedit.PhaseApplying},
		{workspaceedit.PhaseApplying, workspaceedit.PhaseUnknown},
		{workspaceedit.PhaseUnknown, workspaceedit.PhaseUnknown},
	} {
		receipt.Phase = transition.to
		receipt.Result.Phase = transition.to
		if err = store.AdvanceWorkspaceFile(context.Background(), receipt, transition.from, now.Add(3*time.Second)); err != nil {
			t.Fatalf("advance %s to %s: %v", transition.from, transition.to, err)
		}
	}
	unknown, err := store.QueryWorkspaceFile(context.Background(), resource.ID, value.RequestID, value.HolderID)
	if err != nil || !unknown.WasUnknown || unknown.Phase != workspaceedit.PhaseUnknown {
		t.Fatalf("unknown receipt lost history: %#v err=%v", unknown, err)
	}
	unknown.Resolved = true
	unknown.Result.Reconciliation = "adopted"
	if err = store.AdvanceWorkspaceFile(context.Background(), unknown, workspaceedit.PhaseUnknown, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	adopted, err := store.QueryWorkspaceFile(context.Background(), resource.ID, value.RequestID, value.HolderID)
	if err != nil || !adopted.Resolved || !adopted.WasUnknown || adopted.Phase != workspaceedit.PhaseUnknown || adopted.Result.Reconciliation != "adopted" {
		t.Fatalf("adoption rewrote original outcome: %#v err=%v", adopted, err)
	}
	control, err := store.QueryWorkspaceControl(context.Background(), resource.ID, now.Add(5*time.Second))
	if err != nil || control.PendingRequestID != "" {
		t.Fatalf("resolved unknown receipt still blocks control: %#v err=%v", control, err)
	}
}

func TestWorkspaceReceiptCASAcceptsCompletedPath(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-a")
	now := time.Now().UTC()

	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	receipt, _, err := store.ReserveWorkspaceFile(context.Background(), value, "", resource.SourceFence, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	for _, transition := range []struct{ from, to string }{
		{workspaceedit.PhaseReserved, workspaceedit.PhaseApplying},
		{workspaceedit.PhaseApplying, workspaceedit.PhaseApplied},
		{workspaceedit.PhaseApplied, workspaceedit.PhaseCompleted},
	} {
		receipt.Phase, receipt.Result.Phase = transition.to, transition.to
		if err = store.AdvanceWorkspaceFile(context.Background(), receipt, transition.from, now.Add(2*time.Second)); err != nil {
			t.Fatalf("advance %s to %s: %v", transition.from, transition.to, err)
		}
	}
	completed, err := store.QueryWorkspaceFile(context.Background(), resource.ID, value.RequestID, value.HolderID)
	if err != nil || completed.Phase != workspaceedit.PhaseCompleted {
		t.Fatalf("completed receipt phase=%q err=%v", completed.Phase, err)
	}
	completed.Phase = workspaceedit.PhaseUnknown
	if err = store.AdvanceWorkspaceFile(context.Background(), completed, workspaceedit.PhaseCompleted, now.Add(3*time.Second)); err == nil {
		t.Fatal("completed receipt accepted a backward transition")
	}
}

func TestMatchedUnknownReceiptKeepsOriginalPhaseAndUnblocksAdmission(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-a")
	now := time.Now().UTC()

	value := pendingWorkspaceReceipt(resource, "request-a", "digest-a", "holder-a")
	receipt, _, err := store.ReserveWorkspaceFile(context.Background(), value, "", resource.SourceFence, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	receipt.Phase = workspaceedit.PhaseApplying
	if err = store.AdvanceWorkspaceFile(context.Background(), receipt, workspaceedit.PhaseReserved, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	receipt.Phase = workspaceedit.PhaseUnknown
	if err = store.AdvanceWorkspaceFile(context.Background(), receipt, workspaceedit.PhaseApplying, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	receipt, err = store.QueryWorkspaceFile(context.Background(), resource.ID, value.RequestID, value.HolderID)
	if err != nil {
		t.Fatal(err)
	}
	receipt.Resolved, receipt.Result.Reconciliation = true, "matched"
	if err = store.AdvanceWorkspaceFile(context.Background(), receipt, workspaceedit.PhaseUnknown, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	matched, err := store.QueryWorkspaceFile(context.Background(), resource.ID, value.RequestID, value.HolderID)
	if err != nil || !matched.Resolved || !matched.WasUnknown || matched.Phase != workspaceedit.PhaseUnknown || matched.Result.Reconciliation != "matched" {
		t.Fatalf("matched reconciliation rewrote unknown outcome: receipt=%#v err=%v", matched, err)
	}
	control, err := store.QueryWorkspaceControl(context.Background(), resource.ID, now.Add(5*time.Second))
	if err != nil || control.PendingRequestID != "" {
		t.Fatalf("matched unknown receipt still blocks admission: control=%#v err=%v", control, err)
	}
}

func TestRecoverWorkspaceFilesIsDurableAndDoesNotReplay(t *testing.T) {
	for _, test := range []struct {
		name, phase, want string
	}{
		{name: "reserved", phase: workspaceedit.PhaseReserved, want: workspaceedit.PhaseUnknown},
		{name: "applying", phase: workspaceedit.PhaseApplying, want: workspaceedit.PhaseUnknown},
		{name: "applied", phase: workspaceedit.PhaseApplied, want: workspaceedit.PhaseCompleted},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			store, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			resource := WorkspaceResource{ID: test.name, Path: filepath.Join(t.TempDir(), test.name), Identity: "identity-" + test.name, SourceFence: "source-1", Generation: 1}
			if err = store.RegisterWorkspaceResource(ctx, resource); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()

			value := pendingWorkspaceReceipt(resource, "request-"+test.name, "digest-"+test.name, "holder-"+test.name)
			receipt, created, err := store.ReserveWorkspaceFile(ctx, value, "", resource.SourceFence, now.Add(time.Second))
			if err != nil || !created {
				t.Fatalf("reserve receipt: created=%t err=%v", created, err)
			}
			if test.phase != workspaceedit.PhaseReserved {
				receipt.Phase = workspaceedit.PhaseApplying
				if err = store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseReserved, now.Add(2*time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			if test.phase == workspaceedit.PhaseApplied {
				receipt.Phase = workspaceedit.PhaseApplied
				if err = store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseApplying, now.Add(3*time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reopened.Close() }()
			if err = reopened.InvalidateWorkspaceGrants(ctx); err != nil {
				t.Fatal(err)
			}
			if err = reopened.RecoverWorkspaceFiles(ctx, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			actual, err := reopened.QueryWorkspaceFile(ctx, resource.ID, value.RequestID, value.HolderID)
			if err != nil || actual.Phase != test.want {
				t.Fatalf("recovered phase=%q err=%v, want %q", actual.Phase, err, test.want)
			}
			if test.want == workspaceedit.PhaseUnknown && !actual.WasUnknown {
				t.Fatalf("applying receipt did not retain unknown marker: %#v", actual)
			}
			if test.want == workspaceedit.PhaseCompleted && actual.WasUnknown {
				t.Fatalf("applied receipt incorrectly became unknown: %#v", actual)
			}
		})
	}
}

func pendingWorkspaceReceipt(resource WorkspaceResource, request, digest, holder string) WorkspaceFileReceipt {
	return WorkspaceFileReceipt{
		ResourceID: resource.ID, RequestID: request, Digest: digest, HolderID: holder,
		Generation: resource.Generation, SourceFence: resource.SourceFence, Intent: []byte(`{"action":"write"}`),
	}
}

func TestRebindEphemeralWorkspaceResourcesUpdatesIdentityWithoutRebindingOldReceipts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := openWorkspaceEditStore(t)
	active := WorkspaceResource{
		ID: "resource-active", Path: filepath.Join(t.TempDir(), "active"),
		Identity: "54:34:2147483648", SourceFence: "old-fence", Generation: 1,
	}
	deleted := WorkspaceResource{
		ID: "resource-deleted", Path: filepath.Join(t.TempDir(), "deleted"),
		Identity: "54:35:2147483648", SourceFence: "deleted-fence", Generation: 1,
	}
	for _, res := range []WorkspaceResource{active, deleted} {
		if err := store.RegisterWorkspaceResource(ctx, res); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	oldReceipt := pendingWorkspaceReceipt(active, "old-request", "old-digest", "holder-a")
	if _, created, err := store.ReserveWorkspaceFile(ctx, oldReceipt, "", active.SourceFence, now); err != nil || !created {
		t.Fatalf("seed old receipt: created=%t err=%v", created, err)
	}
	fenceFn := func(id, identity string, generation uint64) string {
		return id + ":" + identity + ":gen1"
	}
	if err := store.RebindEphemeralWorkspaceResources(ctx, nil, fenceFn); err == nil {
		t.Fatal("nil inspect accepted")
	}
	if err := store.RebindEphemeralWorkspaceResources(ctx, func(path string) (string, bool) {
		if path == active.Path {
			return "54:29731:2147483648", true
		}
		return "", false
	}, fenceFn); err != nil {
		t.Fatal(err)
	}
	rebound := active
	rebound.Identity = "54:29731:2147483648"
	rebound.SourceFence = fenceFn(rebound.ID, rebound.Identity, rebound.Generation)
	if err := store.CheckWorkspaceResource(ctx, rebound); err != nil {
		t.Fatalf("rebound resource check failed: %v", err)
	}
	control, err := store.QueryWorkspaceControl(ctx, active.ID, now)
	if err != nil || control.SourceFence != rebound.SourceFence || control.State != "ready" {
		t.Fatalf("rebound control mismatch: control=%#v err=%v", control, err)
	}
	if _, created, err := store.ReserveWorkspaceFile(ctx, oldReceipt, "", rebound.SourceFence, now); err == nil || created {
		t.Fatalf("old receipt rebound to new source fence: created=%t err=%v", created, err)
	}
	staleNewRequest := pendingWorkspaceReceipt(active, "new-request-with-old-fence", "new-digest", "holder-a")
	if _, created, err := store.ReserveWorkspaceFile(ctx, staleNewRequest, "", active.SourceFence, now); err == nil || created {
		t.Fatalf("new request admitted with stale fence: created=%t err=%v", created, err)
	}
	storedReceipt, err := store.QueryWorkspaceFile(ctx, active.ID, oldReceipt.RequestID, oldReceipt.HolderID)
	if err != nil || storedReceipt.SourceFence != active.SourceFence {
		t.Fatalf("old receipt fence was mutated: receipt=%#v err=%v", storedReceipt, err)
	}
	if err := store.CheckWorkspaceResource(ctx, deleted); err != nil {
		t.Fatalf("missing resource unexpectedly modified: %v", err)
	}
}
