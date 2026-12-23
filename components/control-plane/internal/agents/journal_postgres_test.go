package agentsservice

import (
	"errors"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func saveJournalTx(t *testing.T, store PostgresStore, journal automation.RunJournal) error {
	t.Helper()
	tx, err := store.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if err = saveJournal(t.Context(), tx, journal); err != nil {
		return err
	}
	return tx.Commit(t.Context())
}

// journal 只按 (执行代次, WriterEpoch, Sequence) 向前写入；比较键相同而内容不同时拒绝。
func TestPostgresJournalCAS(t *testing.T) {
	store := coworkTestStore(t)
	run := automation.Run{ID: journalRunID, WorkspaceID: "w", Status: automation.StatusWaiting, ExecutionGeneration: 2, WriterEpoch: 3, Sequence: 10}
	journal := journalFor(run)
	if _, err := store.GetJournal(t.Context(), "w", run.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := saveJournalTx(t, store, journal); err != nil {
		t.Fatal(err)
	}
	if err := saveJournalTx(t, store, journal); err != nil {
		t.Fatalf("same journal: %v", err)
	}
	changed := journal
	changed.Run.Status = "failed"
	if err := saveJournalTx(t, store, changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("same key, different content: %v", err)
	}
	for name, change := range map[string]func(*automation.RunJournal){
		"generation": func(j *automation.RunJournal) {
			j.Run.ExecutionGeneration, j.Run.WriterEpoch, j.Run.Sequence = 1, 9, 90
		},
		"epoch":    func(j *automation.RunJournal) { j.Run.WriterEpoch, j.Run.Sequence = 2, 90 },
		"sequence": func(j *automation.RunJournal) { j.Run.Sequence = 9 },
	} {
		older := journalFor(run)
		change(&older)
		if err := saveJournalTx(t, store, older); !errors.Is(err, ErrConflict) {
			t.Fatalf("older %s: %v", name, err)
		}
	}
	newer := journalFor(run)
	newer.Run.WriterEpoch, newer.Run.Sequence = 4, 2
	if err := saveJournalTx(t, store, newer); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetJournal(t.Context(), "w", run.ID)
	if err != nil || got.Run.WriterEpoch != 4 || got.Run.Sequence != 2 {
		t.Fatalf("stored = %#v, %v", got, err)
	}
	if _, err = store.GetJournal(t.Context(), "other", run.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("workspace isolation: %v", err)
	}
}

// 核对观察到 waiting 时，Postgres 在同一事务中保存观察和 journal；
// journal 的 CAS 拒绝时观察也不保存。
func TestPostgresReconcileExportsJournalOnWaiting(t *testing.T) {
	store := coworkTestStore(t)
	run := automation.Run{ID: journalRunID, WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Status: "running", Digest: "frozen", ExecutionGeneration: 1, WriterEpoch: 1, Sequence: 3}
	if _, err := store.CreateRun(t.Context(), run, "journal", "request"); err != nil {
		t.Fatal(err)
	}
	observed := run
	observed.Status, observed.WriterEpoch, observed.Sequence = automation.StatusWaiting, 1, 8
	worker := &journalWorker{exported: journalFor(observed)}
	worker.result = observed
	service := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Journals: store, Workers: worker}
	// 已保存的 journal 有相同比较键但内容不同：整个事务回滚，Run 仍是 running。
	conflicting := journalFor(observed)
	conflicting.Run.PlanDigest = "other"
	if err := saveJournalTx(t, store, conflicting); err != nil {
		t.Fatal(err)
	}
	if err := service.reconcile(t.Context(), run); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting journal: %v", err)
	}
	if got, _ := store.GetRun(t.Context(), "w", run.ID); got.Status != "running" {
		t.Fatalf("observation saved without its journal: %#v", got)
	}
	if _, err := store.Pool.Exec(t.Context(), `DELETE FROM cowork_run_journals`); err != nil {
		t.Fatal(err)
	}
	if err := service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetRun(t.Context(), "w", run.ID)
	if err != nil || got.Status != automation.StatusWaiting || got.Sequence != 8 {
		t.Fatalf("run = %#v, %v", got, err)
	}
	journal, err := store.GetJournal(t.Context(), "w", run.ID)
	if err != nil || journal.Run.Status != automation.StatusWaiting || journal.Run.Sequence != 8 {
		t.Fatalf("journal = %#v, %v", journal, err)
	}
}
