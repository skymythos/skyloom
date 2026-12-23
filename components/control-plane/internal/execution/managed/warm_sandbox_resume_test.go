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

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestWarmSessionResumeRequiresOriginalSandbox(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		probe     func(http.ResponseWriter, *http.Request)
		wantReuse bool
	}{
		{name: "expired", probe: warmSandboxProbeStatus(http.StatusNotFound)},
		{name: "provider unavailable", probe: warmSandboxProbeStatus(http.StatusServiceUnavailable)},
		{name: "wrong sandbox", probe: func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(e2bclient.SandboxInfo{SandboxID: "wrong", State: e2bclient.StateRunning})
				return
			}
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "wrong"})
		}},
		{name: "get confirms original", wantReuse: true, probe: func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(e2bclient.SandboxInfo{SandboxID: "sbx-sess-2", State: e2bclient.StateRunning})
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("memory", func(t *testing.T) { exerciseWarmSessionResume(t, NewMemoryStore(), tc.probe, tc.wantReuse) })
			t.Run("postgres", func(t *testing.T) { exerciseWarmSessionResume(t, openIsolatedPGStore(t), tc.probe, tc.wantReuse) })
		})
	}
}

func warmSandboxProbeStatus(status int) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
}

func exerciseWarmSessionResume(t *testing.T, db Store, probe func(http.ResponseWriter, *http.Request), wantReuse bool) {
	t.Helper()
	ctx := t.Context()
	state, backend := newMockSessionE2BServer(t)
	var onResume atomic.Bool
	var probes, restores atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if onResume.Load() {
			switch r.URL.Path {
			case "/sandboxes/sbx-sess-2", "/sandboxes/sbx-sess-2/connect":
				if r.Method == http.MethodDelete {
					break
				}
				probes.Add(1)
				probe(w, r)
				return
			case "/process.Process/Start":
				restores.Add(1)
			}
		}
		backend.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	spec := warmSnapshotTestSpec("warm-resume")
	spec.Nodes[0].Env = map[string]string{"TEST_CREDENTIAL": "warm-credential"}
	blobs := transcriptstore.NewMemoryBlobSink()
	secrets := sessionTestSecrets(t, db)
	var dispatched []string
	orch, err := NewOrchestrator(Config{
		Store: db, Pool: newSessionTestPool(t, spec.ClusterID, server), Blobs: blobs, Secrets: secrets,
		NodeExecutor: func(_ context.Context, rec RunRecord, _ *e2bclient.Client, target e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			dispatched = append(dispatched, target.SandboxID)
			return NodeResult{NodeID: node.ID, State: string(StateCompleted), OutputText: rec.Result.PendingInput}, nil
		},
	})
	mustPGNoErr(t, err, "orchestrator")
	_, err = orch.SubmitSession(ctx, spec)
	mustPGNoErr(t, err, "submit session")
	if claimed, err := orch.ProcessOne(ctx); err != nil || !claimed {
		t.Fatalf("first turn: claimed=%t, err=%v", claimed, err)
	}
	cutoff := time.Now().UTC().Add(time.Hour)
	if cooled, err := orch.DemoteExpiredIdleWarm(ctx, cutoff); err != nil || cooled != 1 {
		t.Fatalf("initial cooling: demoted=%d, err=%v", cooled, err)
	}
	_, err = orch.AppendSessionTurn(ctx, spec.WorkspaceID, spec.RunID, "cold turn")
	mustPGNoErr(t, err, "queue cold turn")
	if claimed, err := orch.ProcessOne(ctx); err != nil || !claimed {
		t.Fatalf("cold turn: claimed=%t, err=%v", claimed, err)
	}

	orch.cfg.Blobs = failingPutBlobSink{BlobSink: blobs, failCheckpoint: true}
	if cooled, err := orch.DemoteExpiredIdleWarm(ctx, cutoff); err != nil || cooled != 0 {
		t.Fatalf("failed cooling: demoted=%d, err=%v", cooled, err)
	}
	warm, err := orch.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read warm session")
	if warm.WaitKind != WaitKindIdleWarm || warm.SandboxID != "sbx-sess-2" || warm.Result.CheckpointID == "" || warm.Result.CheckpointSHA256 == "" {
		t.Fatalf("missing original sandbox or previous checkpoint: %+v", warm)
	}
	_, err = orch.AppendSessionTurn(ctx, spec.WorkspaceID, spec.RunID, "warm turn")
	mustPGNoErr(t, err, "queue warm turn")
	onResume.Store(true)
	claimed, err := orch.ProcessOne(ctx)
	if !claimed || (wantReuse && err != nil) || (!wantReuse && !errors.Is(err, errDAGOutcomeUnknown)) {
		t.Fatalf("warm turn: claimed=%t, err=%v, want reuse=%t", claimed, err, wantReuse)
	}
	got, err := orch.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read session after warm resume")
	hydrated := got.Spec.RedactedCopy()
	mustPGNoErr(t, secrets.HydrateRunSpec(ctx, &hydrated), "hydrate preserved credentials")
	if hydrated.Nodes[0].Env["TEST_CREDENTIAL"] != spec.Nodes[0].Env["TEST_CREDENTIAL"] {
		t.Fatal("warm resume lost credentials")
	}
	if got.SandboxID != warm.SandboxID || got.SandboxIncarnation != warm.SandboxIncarnation ||
		got.Result.CheckpointID != warm.Result.CheckpointID || got.Result.CheckpointSHA256 != warm.Result.CheckpointSHA256 {
		t.Fatalf("warm resume changed the original binding or checkpoint: %+v", got)
	}
	if wantReuse {
		if got.WaitKind != WaitKindIdleWarm || got.Result.ReconciliationRequired || len(dispatched) != 3 || dispatched[2] != warm.SandboxID {
			t.Fatalf("same sandbox was not reused: %+v, dispatched=%v", got, dispatched)
		}
	} else if got.State != StateFailed || !got.Result.ReconciliationRequired || len(dispatched) != 2 {
		t.Fatalf("unconfirmed sandbox did not require reconciliation: %+v, dispatched=%v", got, dispatched)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if probes.Load() != 2 || restores.Load() != 0 || state.createCalls != 2 || len(state.deletedIDs) != 1 || state.deletedIDs[0] != "sbx-sess-1" {
		t.Fatalf("unexpected warm sandbox effects: probes=%d, restore commands=%d, creates=%d, deletes=%v", probes.Load(), restores.Load(), state.createCalls, state.deletedIDs)
	}
}

func TestWarmSessionSkipsInitialSandboxCheckout(t *testing.T) {
	spec := warmSnapshotTestSpec("initial-sandbox")
	spec.InitialSandboxID = "sandbox"
	rec := RunRecord{Domain: DomainSession, SandboxID: spec.InitialSandboxID, SandboxIncarnation: 1}
	if !isFreshInitialSandbox(rec, spec) {
		t.Fatal("first turn did not initialize the provided sandbox")
	}
	rec.Result.TurnCount = 1
	if isFreshInitialSandbox(rec, spec) {
		t.Fatal("warm resume would reinitialize the provided sandbox")
	}
}

func sessionTestSecrets(t *testing.T, db Store) SecretStore {
	t.Helper()
	cipher := newTestSecretCipher(t)
	if pg, ok := db.(*PostgresStore); ok {
		return &PostgresSecretStore{query: pg.query, cipher: cipher}
	}
	return NewMemorySecretStore(cipher)
}
