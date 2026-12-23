package agentsservice

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestAutomationMigrationCheckpointsBatchAcrossWorkspaces(t *testing.T) {
	store, sink := coworkTestStore(t), migrationProbe(t)
	for index := range 201 {
		saveMigrationRun(t, store, migrationRun(fmt.Sprintf("w-%03d", index), "same-run"))
	}
	assertMigrationCounts(t, store, sink, 201, 3, 3)
	assertMigrationCounts(t, store, sink, 201, 6, 3)
	batch, err := store.observationMigrationBatch(t.Context(), factMigrationCursor{})
	if err != nil || len(batch) != 100 {
		t.Fatalf("source batch=%d %v", len(batch), err)
	}
	run := batch[5].run
	run.ActiveMillis++
	saveMigrationRun(t, store, run)
	assertMigrationCounts(t, store, sink, 202, 9, 4)
}

func TestAutomationMigrationInvalidatesRunAndWholeWorkerJournal(t *testing.T) {
	store, sink := coworkTestStore(t), migrationProbe(t)
	run := migrationRun("worker-workspace", "worker-run")
	saveMigrationRun(t, store, run)
	assertMigrationCounts(t, store, sink, 1, 1, 1)
	run.ActiveMillis = 700
	worker, err := json.Marshal(map[string]any{"run": map[string]any{"projection": map[string]any{"run": run}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Pool.Exec(t.Context(), `INSERT INTO cowork_run_journals(workspace_id,run_id,execution_generation,runtime_generation,writer_epoch,sequence,record) VALUES($1,$2,1,1,1,1,$3)`, run.WorkspaceID, run.ID, worker); err != nil {
		t.Fatal(err)
	}
	assertMigrationCounts(t, store, sink, 2, 2, 2)
	if _, err = store.Pool.Exec(t.Context(), `UPDATE cowork_run_journals SET record=jsonb_set(record,'{extra}','true') WHERE workspace_id=$1 AND run_id=$2`, run.WorkspaceID, run.ID); err != nil {
		t.Fatal(err)
	}
	assertMigrationCounts(t, store, sink, 3, 3, 3)
	assertMigrationCounts(t, store, sink, 3, 4, 3)
	values, err := sink.Read(t.Context(), run.WorkspaceID, []string{run.ID})
	if err != nil || values[run.ID].ActiveMillis != 700 || values[run.ID].InputTokens != 12 {
		t.Fatalf("replayed facts=%+v %v", values, err)
	}
}

func TestAutomationMigrationResumesFailedBatchAndConfirmation(t *testing.T) {
	store, sink := coworkTestStore(t), migrationProbe(t)
	for index := range 103 {
		saveMigrationRun(t, store, migrationRun("resume-workspace", fmt.Sprintf("run-%03d", index)))
	}
	sink.failWriteAt = 102
	if err := store.MigrateFacts(t.Context(), sink); err == nil {
		t.Fatal("write failure acknowledged")
	}
	if sink.confirms != 1 {
		t.Fatalf("partially written batch confirmed: %d", sink.confirms)
	}
	sink.failWriteAt = 0
	assertMigrationCounts(t, store, sink, 105, 4, 2)
	assertMigrationCounts(t, store, sink, 105, 6, 2)
	assertMigrationSinkFailures(t, store, sink)
}

func assertMigrationSinkFailures(t *testing.T, store PostgresStore, sink *migrationSinkProbe) {
	t.Helper()
	saveMigrationRun(t, store, migrationRun("resume-workspace", "run-new"))
	sink.failCheck = true
	if err := store.MigrateFacts(t.Context(), sink); err == nil || sink.writes != 105 {
		t.Fatalf("check failure caused writes: %d %v", sink.writes, err)
	}
	sink.failCheck = false
	sink.failConfirm = true
	if err := store.MigrateFacts(t.Context(), sink); err == nil {
		t.Fatal("confirm failure acknowledged")
	}
	sink.failConfirm = false
	writes, checks, confirms := sink.writes, sink.checks, sink.confirms
	assertMigrationCounts(t, store, sink, writes+1, checks+2, confirms+1)
	assertMigrationCounts(t, store, sink, writes+1, checks+4, confirms+1)
}

func TestAutomationMigrationRepairsTargetLossAndRebuiltSink(t *testing.T) {
	store, sink := coworkTestStore(t), migrationProbe(t)
	saveMigrationRun(t, store, migrationRun("loss-workspace", "loss-run"))
	assertMigrationCounts(t, store, sink, 1, 1, 1)
	migrationSQL(t, sink, "DELETE FROM fusion_execution_facts_v1 WHERE workspace_id='loss-workspace' AND execution_id='loss-run'")
	assertMigrationCounts(t, store, sink, 2, 2, 2)
	migrationSQL(t, sink, "DELETE FROM fusion_flow_executions_v1 WHERE workspace_id='loss-workspace' AND execution_id='loss-run'")
	assertMigrationCounts(t, store, sink, 3, 3, 3)
	rebuilt := migrationProbe(t)
	assertMigrationCounts(t, store, rebuilt, 1, 1, 1)
	assertMigrationCounts(t, store, rebuilt, 1, 2, 1)
}

func TestAutomationMigrationRecoversLostConfirmationResponse(t *testing.T) {
	store, sink := coworkTestStore(t), migrationProbe(t)
	saveMigrationRun(t, store, migrationRun("lost-ack-workspace", "lost-ack-run"))
	sink.failConfirmAfterWrite = true
	if err := store.MigrateFacts(t.Context(), sink); err == nil {
		t.Fatal("lost confirmation response acknowledged")
	}
	sink.failConfirmAfterWrite = false
	assertMigrationCounts(t, store, sink, 1, 2, 1)
}
