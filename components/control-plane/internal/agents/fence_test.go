package agentsservice

import (
	"errors"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 同一代次中，WriterEpoch 更小的观察来自已被接管的 Worker，核对拒绝它。
func TestReconcileRejectsStaleWriterObservation(t *testing.T) {
	original := automation.Run{ID: "run", WorkspaceID: "w", Digest: "frozen", Status: "running", ExecutionGeneration: 1, WriterEpoch: 3, Sequence: 10}
	stale := original
	stale.Status, stale.WriterEpoch, stale.Sequence = "succeeded", 2, 20
	store := &memoryStore{run: original}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{result: stale}}
	if err := service.reconcile(t.Context(), original); !errors.Is(err, ErrConflict) || store.run.Status != "running" {
		t.Fatalf("stale writer committed: %#v, %v", store.run, err)
	}
	current := stale
	current.WriterEpoch = 3
	service.Workers = &fakeWorker{result: current}
	if err := service.reconcile(t.Context(), original); err != nil || store.run.Status != "succeeded" || store.run.WriterEpoch != 3 {
		t.Fatalf("current writer: %#v, %v", store.run, err)
	}
}

// Postgres 只接受 WriterEpoch 不小于已存观察的观察；旧写入者的观察被忽略，不覆盖投影。
func TestPostgresIgnoresStaleWriterObservation(t *testing.T) {
	store := coworkTestStore(t)
	run := automation.Run{ID: "fenced", WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Status: "queued", Digest: "frozen", ExecutionGeneration: 1}
	if _, err := store.CreateRun(t.Context(), run, "fenced", "request"); err != nil {
		t.Fatal(err)
	}
	newer := run
	newer.Status, newer.WriterEpoch, newer.Sequence = "running", 3, 10
	if err := store.UpdateRun(t.Context(), newer, "queued", 1); err != nil {
		t.Fatal(err)
	}
	stale := newer
	stale.WriterEpoch, stale.Sequence, stale.Status = 2, 50, "succeeded"
	if err := store.UpdateRun(t.Context(), stale, "running", 1); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetRun(t.Context(), "w", run.ID)
	if err != nil || got.Status != "running" || got.WriterEpoch != 3 {
		t.Fatalf("stale writer overwrote: %#v, %v", got, err)
	}
	stale.WriterEpoch = 3
	if err = store.UpdateRun(t.Context(), stale, "running", 1); err != nil {
		t.Fatal(err)
	}
	if got, err = store.GetRun(t.Context(), "w", run.ID); err != nil || got.Status != "succeeded" {
		t.Fatalf("current writer ignored: %#v, %v", got, err)
	}
}
