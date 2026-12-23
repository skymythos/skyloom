package managed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSandboxInitializationRetiresOnlyNewUnboundInstances(t *testing.T) {
	for _, tc := range []struct {
		name         string
		bundle       bool
		reused       bool
		otherBinding bool
	}{
		{name: "checkout fails"},
		{name: "bundle restore fails", bundle: true},
		{name: "reused instance remains", reused: true},
		{name: "other run binding remains", otherBinding: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openIsolatedPGStore(t)
			ctx := t.Context()
			const sandboxID = "init-candidate"
			spec := RunSpec{WorkspaceID: "workspace", RunID: "initialization", ClusterID: "test", Domain: DomainTask, Nodes: []NodeSpec{{ID: "a"}}}
			if !tc.bundle {
				spec.Git = &GitSpec{RepositoryURL: "https://example.org/fusion/source.git", WorkspacePath: "/workspace/source"}
			}
			_, _, err := store.CreateOrGetRun(ctx, spec)
			mustPGNoErr(t, err, "create run")
			rec := claimExpectedRunPG(t, store, spec.RunID)
			if tc.bundle {
				rec.Result.BundleObjectKey = "missing-bundle"
				mustPGNoErr(t, store.SaveBundleKey(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, rec.Result.BundleObjectKey), "bind missing bundle")
			}
			if tc.otherBinding {
				other := spec
				other.RunID, other.InitialSandboxID = "other", sandboxID
				_, _, err := store.CreateOrGetRun(ctx, other)
				mustPGNoErr(t, err, "create other holder")
			}
			key := e2bclient.IdempotencyKey{InstallationID: "test", WorkspaceID: rec.WorkspaceID, RunID: rec.RunID, WriterEpoch: rec.WriterEpoch, SandboxIncarnation: 1}
			var deletes atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
					if tc.reused {
						_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{{SandboxID: sandboxID, State: e2bclient.StateRunning, Metadata: key.Metadata()}})
					} else {
						_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
					}
				case r.Method == http.MethodPost && (r.URL.Path == "/sandboxes" || r.URL.Path == "/sandboxes/"+sandboxID+"/connect"):
					_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: sandboxID})
				case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/"+sandboxID:
					if deletes.Add(1) == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
					} else {
						w.WriteHeader(http.StatusNoContent)
					}
				default:
					w.WriteHeader(http.StatusBadGateway)
				}
			}))
			defer srv.Close()
			pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "test", DefaultTemplate: "template", ClientConfig: e2bclient.Config{APIURL: srv.URL, DataProxyAddr: srv.Listener.Addr().String(), DataScheme: "http"}})
			mustPGNoErr(t, err, "configure sandbox provider")
			o, err := NewOrchestrator(Config{Store: store, Pool: pool, Blobs: transcriptstore.NewMemoryBlobSink(), InstallationID: "test"})
			mustPGNoErr(t, err, "create orchestrator")
			if err := o.executeClaimed(ctx, rec); err == nil {
				t.Fatal("sandbox initialization unexpectedly succeeded")
			}
			got, err := store.GetRun(ctx, rec.WorkspaceID, rec.RunID)
			mustPGNoErr(t, err, "read run")
			if got.SandboxID != "" || got.State != StateFailed {
				t.Fatalf("failed initialization published runtime: %+v", got)
			}
			shouldRetire := !tc.reused && !tc.otherBinding
			if store.retiredSandboxDeletable(ctx, "test", sandboxID) != shouldRetire || deletes.Load() != 0 {
				t.Fatalf("unsafe retirement: reused=%v otherBinding=%v deletes=%d", tc.reused, tc.otherBinding, deletes.Load())
			}
			if shouldRetire {
				assertSandboxRetirementRetries(t, store, o, sandboxID, &deletes)
			}
		})
	}
}

func assertSandboxRetirementRetries(t *testing.T, store *PostgresStore, o *Orchestrator, sandboxID string, deletes *atomic.Int64) {
	t.Helper()
	ctx := t.Context()
	for attempt := int64(1); attempt <= 2; attempt++ {
		_, err := store.query.Exec(ctx, "UPDATE managed_sandbox_retirements SET retry_at=NOW()-interval '1 second' WHERE cluster_id='test' AND sandbox_id=$1", sandboxID)
		mustPGNoErr(t, err, "make retirement due")
		o.retryRetiredSandboxes(ctx, store)
		if deletes.Load() != attempt || store.retiredSandboxDeletable(ctx, "test", sandboxID) != (attempt == 1) {
			t.Fatalf("delete retry %d: provider calls=%d", attempt, deletes.Load())
		}
	}
}

func TestPostgresWaitingReleaseRetiresBoundInstanceAtomically(t *testing.T) {
	for _, kind := range []WaitKind{WaitKindApproval, WaitKindChildTask} {
		t.Run(string(kind), func(t *testing.T) {
			store := openIsolatedPGStore(t)
			ctx := t.Context()
			spec := RunSpec{WorkspaceID: "workspace", RunID: "waiting-release", ClusterID: "test", Domain: DomainTask, InitialSandboxID: "retire-on-wait", Nodes: []NodeSpec{{ID: "a"}}}
			_, _, err := store.CreateOrGetRun(ctx, spec)
			mustPGNoErr(t, err, "create run")
			rec := claimExpectedRunPG(t, store, spec.RunID)
			now := time.Now()
			params := SuspendParams{WaitKind: kind, SuspendedAt: now, WaitExpiresAt: now.Add(time.Minute)}
			if err := store.SuspendWaitingRun(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch-1, params); !errors.Is(err, ErrLeaseLost) {
				t.Fatalf("stale park: %v", err)
			}
			if store.retiredSandboxDeletable(ctx, rec.ClusterID, rec.SandboxID) {
				t.Fatal("stale park queued retirement")
			}
			mustPGNoErr(t, store.SuspendWaitingRun(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, params), "park and retire")
			got, err := store.GetRun(ctx, rec.WorkspaceID, rec.RunID)
			mustPGNoErr(t, err, "read parked run")
			if got.State != StateWaiting || got.SandboxID != "" || !store.retiredSandboxDeletable(ctx, rec.ClusterID, rec.SandboxID) {
				t.Fatalf("parking did not atomically persist retirement: %+v", got)
			}
		})
	}
}

func TestPostgresSandboxBindingAndRetirementSerialize(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "retirement first", true: "binding first"}[reverse], func(t *testing.T) {
			store := openIsolatedPGStore(t)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			pool := store.query.(*pgxpool.Pool)
			first, err := pool.Begin(ctx)
			mustPGNoErr(t, err, "begin first transaction")
			defer func() { _ = first.Rollback(ctx) }()
			bindingSQL := "INSERT INTO managed_runs(workspace_id,run_id,domain,cluster_id,state,sandbox_id) VALUES('workspace','other','task','test','queued','contested')"
			retireSQL := "INSERT INTO managed_sandbox_retirements(cluster_id,sandbox_id,workspace_id,run_id,sandbox_incarnation,writer_epoch) VALUES('test','contested','workspace','old',1,1)"
			firstSQL, waitingSQL := retireSQL, bindingSQL
			if reverse {
				firstSQL, waitingSQL = bindingSQL, retireSQL
			}
			initial, err := first.Exec(ctx, firstSQL)
			mustPGNoErr(t, err, "insert first claim")
			if initial.RowsAffected() != 1 {
				t.Fatal("initial ownership write did not take effect")
			}
			waiter, err := pool.Acquire(ctx)
			mustPGNoErr(t, err, "acquire competitor connection")
			defer waiter.Release()
			var pid uint32
			mustPGNoErr(t, waiter.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid), "read competitor PID")
			done := make(chan error, 1)
			go func() {
				tag, err := waiter.Exec(ctx, waitingSQL)
				if err == nil && tag.RowsAffected() != 0 {
					err = errors.New("competing write ignored committed sandbox ownership")
				}
				done <- err
			}()
			waitForSandboxOwnershipLock(t, ctx, store, pid)
			mustPGNoErr(t, first.Commit(ctx), "commit first claim")
			mustPGNoErr(t, <-done, "competing ownership write")
		})
	}
}

func waitForSandboxOwnershipLock(t *testing.T, ctx context.Context, store *PostgresStore, pid uint32) {
	t.Helper()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		err := store.query.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_locks WHERE pid=$1 AND locktype='advisory' AND NOT granted)", pid).Scan(&blocked)
		mustPGNoErr(t, err, "observe competitor lock")
		if blocked {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("competing sandbox ownership write did not wait for the first transaction")
		case <-ticker.C:
		}
	}
}

func TestPostgresWaitReleaseRetriesProviderDeletion(t *testing.T) {
	for _, kind := range []WaitKind{WaitKindApproval, WaitKindChildTask} {
		t.Run(string(kind), func(t *testing.T) {
			store := openIsolatedPGStore(t)
			ctx := t.Context()
			const sandboxID = "wait-delete"
			var pauses, deletes atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/sandboxes/"+sandboxID+"/pause" {
					pauses.Add(1)
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/"+sandboxID {
					if deletes.Add(1) == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
					} else {
						w.WriteHeader(http.StatusNoContent)
					}
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()
			pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
				ClusterID: "test", DefaultTemplate: "template",
				ClientConfig: e2bclient.Config{APIURL: srv.URL, Capabilities: e2bclient.Capabilities{SupportsPauseResume: true}},
			})
			mustPGNoErr(t, err, "configure sandbox provider")
			o, err := NewOrchestrator(Config{Store: store, Pool: pool, Blobs: transcriptstore.NewMemoryBlobSink()})
			mustPGNoErr(t, err, "create orchestrator")
			spec := RunSpec{WorkspaceID: "workspace", RunID: "wait-delete", ClusterID: "test", Domain: DomainTask, InitialSandboxID: sandboxID, Nodes: []NodeSpec{{ID: "a"}}}
			_, _, err = store.CreateOrGetRun(ctx, spec)
			mustPGNoErr(t, err, "create run")
			rec := claimExpectedRunPG(t, store, spec.RunID)
			node := NodeResult{NodeID: "a", Attempt: 1, State: string(StateWaiting), WaitingForChildTasks: kind == WaitKindChildTask}
			if kind == WaitKindApproval {
				node.PendingApproval = &ToolApprovalRequest{ApprovalID: "approval", ToolName: "test"}
			}
			results := map[string]NodeResult{"a": node}
			client, _, err := pool.Client("test")
			mustPGNoErr(t, err, "load sandbox client")
			_, state, err := o.parkAfterDAGPass(ctx, rec, spec, client, e2bclient.EnvdTarget{}, nil, results, RunResult{Nodes: results})
			mustPGNoErr(t, err, "park run")
			if state != StateWaiting || (pauses.Load() > 0) != (kind == WaitKindChildTask) || deletes.Load() != 1 ||
				!store.retiredSandboxDeletable(ctx, "test", sandboxID) {
				t.Fatalf("wait release lost retry: state=%s pauses=%d deletes=%d", state, pauses.Load(), deletes.Load())
			}
			_, err = store.query.Exec(ctx, "UPDATE managed_sandbox_retirements SET retry_at=NOW()-interval '1 second' WHERE cluster_id='test' AND sandbox_id=$1", sandboxID)
			mustPGNoErr(t, err, "make failed deletion due")
			o.retryRetiredSandboxes(ctx, store)
			if deletes.Load() != 2 || store.retiredSandboxDeletable(ctx, "test", sandboxID) {
				t.Fatalf("maintenance did not complete retirement: deletes=%d", deletes.Load())
			}
		})
	}
}
