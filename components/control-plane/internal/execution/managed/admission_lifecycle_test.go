package managed

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresRunAdmissionFreezesSecrets(t *testing.T) {
	t.Parallel()
	db := openIsolatedPGStore(t)
	sec, err := NewPostgresSecretStore(db.query.(*pgxpool.Pool), newTestSecretCipher(t))
	mustPGNoErr(t, err, "cipher")
	ctx := t.Context()
	orch := &Orchestrator{cfg: Config{Store: db, Secrets: sec}}
	spec := sampleRunSpecWithSecrets()
	spec.Nodes[0].Materialize.MemorySnapshots = []store.SnapshotFile{{VirtualPath: "memory.md", Content: "first"}}
	rec, err := orch.SubmitRun(ctx, spec)
	mustPGNoErr(t, err, "admission")
	if !rec.Spec.RequiresSecrets || rec.Spec.Nodes[0].Materialize != nil || rec.Spec.Nodes[0].Model.APIKey != "" {
		t.Fatal("unredacted or unmarked managed run")
	}
	spec.Nodes[0].Model.APIKey = "duplicate"
	spec.Nodes[0].Materialize.MemorySnapshots[0].Content = "duplicate"
	_, err = orch.SubmitRun(ctx, spec)
	mustPGNoErr(t, err, "duplicate")
	claimed := claimExpectedRunPG(t, db, spec.RunID)
	mustPGNoErr(t, sec.HydrateRunSpec(ctx, &claimed.Spec), "hydrate")
	assertHydratedSpecSecrets(t, claimed.Spec)
	if got := claimed.Spec.Nodes[0].Materialize.MemorySnapshots; len(got) != 1 || got[0].Content != "first" {
		t.Fatal("transient snapshot not frozen")
	}
	mustPGNoErr(t, sec.DeleteRunSecrets(ctx, spec.WorkspaceID, spec.RunID), "delete")
	if err = sec.HydrateRunSpec(ctx, &rec.Spec); err == nil {
		t.Fatal("missing required material accepted")
	}
	st, srv := newMockSessionE2BServer(t)
	recovered, err := NewOrchestrator(Config{Store: db, Secrets: sec, Pool: newSessionTestPool(t, spec.ClusterID, srv), Blobs: transcriptstore.NewMemoryBlobSink()})
	mustPGNoErr(t, err, "replacement worker")
	if err = recovered.executeClaimed(ctx, claimed); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("missing material error = %v", err)
	}
	failed, err := db.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read failed run")
	if failed.State != StateFailed || !failed.Result.ReconciliationRequired {
		t.Fatalf("missing material left in %s without reconciliation", failed.State)
	}
	if _, ok, err := db.ClaimNextRun(ctx, "another", time.Minute, time.Now().Add(time.Hour)); ok || err != nil {
		t.Fatalf("irrecoverable material was retried: %t, %v", ok, err)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.createCalls != 0 {
		t.Fatal("missing material started a sandbox")
	}
}

func TestPostgresEarlierExpiryPrecedesFreshRun(t *testing.T) {
	t.Parallel()
	db := openIsolatedPGStore(t)
	spec := sampleRunSpecWithSecrets().RedactedCopy()
	_, _, err := db.CreateOrGetRun(t.Context(), spec)
	mustPGNoErr(t, err, "create")
	first := claimExpectedRunPG(t, db, spec.RunID)
	_, err = db.query.Exec(t.Context(), "UPDATE managed_runs SET lease_until=NOW()-INTERVAL '1 second' WHERE run_id=$1", spec.RunID)
	mustPGNoErr(t, err, "expire")
	spec.RunID = "new"
	_, _, err = db.CreateOrGetRun(t.Context(), spec)
	mustPGNoErr(t, err, "enqueue")
	second := claimExpectedRunPG(t, db, first.RunID)
	if second.WriterEpoch <= first.WriterEpoch {
		t.Fatal("claim failed to advance epoch")
	}
	claimExpectedRunPG(t, db, spec.RunID)
}

func TestWarmSessionDemotionRequiresOriginalBinding(t *testing.T) {
	t.Parallel()
	t.Run("memory", func(t *testing.T) { exerciseWarmSessionBinding(t, NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) { exerciseWarmSessionBinding(t, openIsolatedPGStore(t)) })
}

func exerciseWarmSessionBinding(t *testing.T, db Store) {
	t.Helper()
	ctx := t.Context()
	st, srv := newMockSessionE2BServer(t)
	pool := newSessionTestPool(t, "c1", srv)
	secrets := &trackedDAGSecrets{}
	o, err := NewOrchestrator(Config{Store: db, Pool: pool, Secrets: secrets, Blobs: transcriptstore.NewMemoryBlobSink()})
	mustPGNoErr(t, err, "orchestrator")
	spec := RunSpec{WorkspaceID: "ws", RunID: "turn", Domain: DomainSession, ClusterID: "c1", Nodes: []NodeSpec{{ID: "chat"}}}
	_, _, err = db.CreateOrGetRun(ctx, spec)
	mustPGNoErr(t, err, "create")
	rec, ok, err := db.ClaimNextRun(ctx, "one", time.Minute, time.Now())
	if !ok || err != nil {
		t.Fatal("claim", err)
	}
	err = db.ParkSessionIdleWarm(ctx, "ws", "turn", rec.WriterEpoch, SuspendParams{SandboxID: "sb-warm", SuspendedAt: time.Now(), WaitExpiresAt: time.Now()})
	mustPGNoErr(t, err, "warm")
	warm, err := db.GetRun(ctx, "ws", "turn")
	mustPGNoErr(t, err, "get warm")
	stale := warm
	stale.SandboxIncarnation++
	if o.demoteSingleWarmSession(ctx, stale, time.Now()) {
		t.Fatal("stale incarnation won")
	}
	o.failDemoteOnSnapshotError(ctx, stale)
	_, err = db.AppendSessionTurn(ctx, "ws", "turn", "continue")
	mustPGNoErr(t, err, "append")
	if o.demoteSingleWarmSession(ctx, warm, time.Now()) {
		t.Fatal("demoted resumed session")
	}
	o.failDemoteOnSnapshotError(ctx, warm)
	got, err := db.GetRun(ctx, "ws", "turn")
	mustPGNoErr(t, err, "reload")
	st.mu.Lock()
	defer st.mu.Unlock()
	if got.State != StateQueued || got.SandboxID != "sb-warm" || len(st.deletedIDs) != 0 || secrets.deleted {
		t.Fatalf("lost live session: %s, %s, %v", got.State, got.SandboxID, st.deletedIDs)
	}
}

func TestWorkspaceUsesCommittedSnapshotOnly(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	blobs := transcriptstore.NewMemoryBlobSink()
	scope := workspacesync.TenantScope{OrgID: "o", WorkspaceID: "ws", UserID: "sess"}
	engine := workspacesync.NewSnapshotEngine(blobs)
	files := []workspacesync.LocalFile{{Layer: workspacesync.LayerInputs, RelPath: "inputs/a", Content: []byte("first")}}
	first, err := engine.SyncIncremental(ctx, scope, 1, 1, nil, files)
	mustPGNoErr(t, err, "first snapshot")
	files[0].Content = []byte("newer")
	next, err := engine.SyncIncremental(ctx, scope, 2, 2, &first.Manifest, files)
	mustPGNoErr(t, err, "next snapshot")
	if next.Manifest.ParentID != first.Manifest.CheckpointID || next.Manifest.Files[0].ObjectKey == first.Manifest.Files[0].ObjectKey {
		t.Fatal("overwrote committed content")
	}
	o := &Orchestrator{cfg: Config{Blobs: blobs}}
	raw, err := json.Marshal(first.Manifest)
	mustPGNoErr(t, err, "marshal")
	rec := RunRecord{Domain: DomainSession, Result: RunResult{CheckpointID: first.Manifest.CheckpointID, CheckpointSHA256: fmt.Sprintf("%x", sha256.Sum256(raw))}}
	spec := RunSpec{WorkspaceScope: &scope}
	manifest, err := o.workspaceBaseline(ctx, rec, spec)
	mustPGNoErr(t, err, "load")
	got, err := engine.HydrateFile(ctx, manifest.Files[0])
	if err != nil || string(got) != "first" {
		t.Fatal("did not hydrate committed version", err)
	}
	key, err := scope.ObjectKey(workspacesync.LayerCheckpoints, first.Manifest.CheckpointID+".json")
	mustPGNoErr(t, err, "manifest key")
	mustPGNoErr(t, blobs.PutSegment(ctx, key, []byte("{}")), "corrupt")
	if _, err = o.workspaceBaseline(ctx, rec, spec); err == nil {
		t.Fatal("accepted corrupt manifest")
	}
	other := scope
	other.WorkspaceID = "other"
	otherKey, err := other.ObjectKey(workspacesync.LayerCheckpoints, first.Manifest.CheckpointID+".json")
	mustPGNoErr(t, err, "other key")
	mustPGNoErr(t, blobs.PutSegment(ctx, otherKey, raw), "copy")
	if _, err = o.workspaceBaseline(ctx, rec, RunSpec{WorkspaceScope: &other}); err == nil {
		t.Fatal("accepted cross-workspace reference")
	}
}

func TestPostgresResumeMaterialAndRunAreAtomic(t *testing.T) {
	t.Parallel()
	db := openIsolatedPGStore(t)
	ctx := t.Context()
	sec, err := NewPostgresSecretStore(db.query.(*pgxpool.Pool), newTestSecretCipher(t))
	mustPGNoErr(t, err, "cipher")
	o := &Orchestrator{cfg: Config{Store: db, Secrets: sec}}
	spec := sampleRunSpecWithSecrets()
	spec.Nodes[0].Materialize.TaskRequirement = "approved requirement"
	spec.Nodes[0].TaskRequirementDigest = fmt.Sprintf("%x", sha256.Sum256([]byte("approved requirement")))
	_, err = o.SubmitRun(ctx, spec)
	mustPGNoErr(t, err, "submit")
	claimed := claimExpectedRunPG(t, db, spec.RunID)
	mustPGNoErr(t, db.FailRun(ctx, spec.WorkspaceID, spec.RunID, claimed.WriterEpoch, "first attempt", RunResult{}), "fail")
	o.purgeRunSecrets(ctx, spec.WorkspaceID, spec.RunID)
	if err = sec.HydrateRunSpec(ctx, &claimed.Spec); err == nil {
		t.Fatal("terminal ciphertext not purged")
	}
	p := ResumeStageParams{WorkspaceID: spec.WorkspaceID, RunID: spec.RunID, CommandID: "retry", WorkNodeID: "n1", ReplacementSpec: &spec}
	testResumeRollback(t, db, o, p)
	spec.Nodes[0].Model.APIKey = "fresh model credential"
	got, receipt, err := o.ResumeStage(ctx, p)
	mustPGNoErr(t, err, "resume")
	if got.State != StateQueued || receipt.CommandID != "retry" {
		t.Fatal("no receipt for queued run")
	}
	o.purgeRunSecrets(ctx, spec.WorkspaceID, spec.RunID)
	rec := claimExpectedRunPG(t, db, spec.RunID)
	mustPGNoErr(t, sec.HydrateRunSpec(ctx, &rec.Spec), "replica hydration")
	mustPGNoErr(t, rec.Spec.validateMaterial(), "material after resume")
	if rec.Spec.Nodes[0].Model.APIKey != "fresh model credential" || rec.Spec.Nodes[0].Materialize.TaskRequirement != "approved requirement" {
		t.Fatal("wrong restored material")
	}
	_, dup, err := o.ResumeStage(ctx, p)
	if err != nil || dup != receipt {
		t.Fatalf("resume duplicate: %+v, %v", dup, err)
	}
}

func testResumeRollback(t *testing.T, db *PostgresStore, o *Orchestrator, p ResumeStageParams) {
	t.Helper()
	ctx := t.Context()
	spec := p.ReplacementSpec
	headers := spec.Nodes[0].Materialize.MCPServers[0].Headers
	spec.Nodes[0].Materialize.MCPServers[0].Headers = nil
	if _, _, err := o.ResumeStage(ctx, p); err == nil {
		t.Fatal("accepted incomplete MCP material")
	}
	spec.Nodes[0].Materialize.MCPServers[0].Headers = headers
	_, err := db.query.Exec(ctx, "ALTER TABLE managed_run_secrets ADD CONSTRAINT test_wrap_failure CHECK (false)")
	mustPGNoErr(t, err, "inject")
	if _, _, err = o.ResumeStage(ctx, p); err == nil {
		t.Fatal("resume succeeded despite storage failure")
	}
	rec, err := db.GetRun(ctx, p.WorkspaceID, p.RunID)
	mustPGNoErr(t, err, "read after rollback")
	if rec.State != StateFailed || len(rec.Result.ResumeReceipts) > 0 {
		t.Fatal("published incomplete run")
	}
	_, err = db.query.Exec(ctx, "ALTER TABLE managed_run_secrets DROP CONSTRAINT test_wrap_failure")
	mustPGNoErr(t, err, "remove failure")
}

func TestPostgresWarmRetirementRetriesOnlyDetachedInstance(t *testing.T) {
	t.Parallel()
	db := openIsolatedPGStore(t)
	ctx := t.Context()
	st, srv := newMockSessionE2BServer(t)
	o, err := NewOrchestrator(Config{Store: db, Pool: newSessionTestPool(t, "c1", srv), Blobs: transcriptstore.NewMemoryBlobSink()})
	mustPGNoErr(t, err, "orchestrator")
	spec := RunSpec{WorkspaceID: "ws", RunID: "warm", ClusterID: "c1", Domain: DomainSession, Nodes: []NodeSpec{{ID: "n1"}}, InitialSandboxID: "retired"}
	_, _, err = db.CreateOrGetRun(ctx, spec)
	mustPGNoErr(t, err, "admit")
	first := claimExpectedRunPG(t, db, spec.RunID)
	mustPGNoErr(t, db.ParkSessionIdleWarm(ctx, "ws", "warm", first.WriterEpoch, SuspendParams{SandboxID: first.SandboxID, SuspendedAt: time.Now(), WaitExpiresAt: time.Now()}), "park")
	warm, err := db.GetRun(ctx, "ws", "warm")
	mustPGNoErr(t, err, "read warm")
	cold, won, err := db.MarkSessionIdleCold(ctx, warm)
	if err != nil || !won || cold.SandboxID != "" {
		t.Fatal("cold", won, err)
	}
	if _, err = db.BindRestoredSandbox(ctx, "ws", "warm", "retired", 2, 1); err == nil {
		t.Fatal("retired sandbox rebound")
	}
	_, err = db.BindRestoredSandbox(ctx, "ws", "warm", "replacement", 2, 1)
	mustPGNoErr(t, err, "rebind replacement")
	_, err = db.query.Exec(ctx, "UPDATE managed_sandbox_retirements SET retry_at=NOW()-INTERVAL '5 seconds'")
	mustPGNoErr(t, err, "make retry due")
	o.retryRetiredSandboxes(ctx, db)
	var deleted bool
	mustPGNoErr(t, db.query.QueryRow(ctx, "SELECT deleted_at IS NOT NULL FROM managed_sandbox_retirements WHERE sandbox_id='retired'").Scan(&deleted), "acknowledgement")
	st.mu.Lock()
	defer st.mu.Unlock()
	if !deleted || len(st.deletedIDs) != 1 || st.deletedIDs[0] != "retired" {
		t.Fatalf("retirement ack=%t, deletes=%v", deleted, st.deletedIDs)
	}
}
