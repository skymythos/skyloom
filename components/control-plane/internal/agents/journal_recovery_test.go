package agentsservice

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/recoverytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// emptyDiskWorker 在导入 journal 之前对恢复返回 ErrNotFound，像丢失了磁盘的 Worker。
func emptyDiskWorker(recovered automation.Run) *journalWorker {
	worker := &journalWorker{}
	worker.recover = func(_ context.Context, request automation.ExecuteRequest) (automation.Run, error) {
		if len(worker.imported) == 0 {
			return automation.Run{}, ErrNotFound
		}
		return recovered, nil
	}
	return worker
}

func journalRecoveryFixture(t *testing.T) (*Service, *memoryStore, *journalStore, automation.Run) {
	t.Helper()
	service, store, _ := recoveryFixture(t)
	recovered := store.run
	recovered.ExecutionGeneration, recovered.Status, recovered.Sequence = 2, "running", 12
	journals := &journalStore{memoryStore: store, journals: map[string]automation.RunJournal{}}
	service.Journals = journals
	service.Workers = emptyDiskWorker(recovered)
	return service, store, journals, recovered
}

// Worker 没有这个 Run 时，恢复先导入保存的同一代次 journal，再请求一次。
func TestRecoveryImportsStoredJournalIntoEmptyWorker(t *testing.T) {
	service, store, journals, _ := journalRecoveryFixture(t)
	journals.journals[store.run.ID] = journalFor(store.run)
	op, err := service.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-1", 1)
	worker := service.Workers.(*journalWorker)
	if err != nil || op.Status != "applied" || store.run.ExecutionGeneration != 2 || len(worker.imported) != 1 || worker.imported[0].Run.RunID != store.run.ID {
		t.Fatalf("op = %#v, %v, run = %#v, imported = %d", op, err, store.run, len(worker.imported))
	}
}

// 没有保存的 journal、journal 属于其他代次或 journal 存储缺少时，恢复与升级前相同地被拒绝；
// 导入暂时失败时，恢复命令保持 pending。
func TestRecoveryWithoutUsableJournal(t *testing.T) {
	for name, prepare := range map[string]func(*Service, *journalStore, automation.Run){
		"missing": func(*Service, *journalStore, automation.Run) {},
		"generation": func(_ *Service, j *journalStore, run automation.Run) {
			run.ExecutionGeneration = 2
			j.journals[run.ID] = journalFor(run)
		},
		"no store": func(s *Service, j *journalStore, run automation.Run) {
			j.journals[run.ID] = journalFor(run)
			s.Journals = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, store, journals, _ := journalRecoveryFixture(t)
			prepare(service, journals, store.run)
			_, err := service.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-1", 1)
			if !errors.Is(err, ErrNotFound) || len(service.Workers.(*journalWorker).imported) != 0 || store.run.ExecutionGeneration != 1 {
				t.Fatalf("err = %v, run = %#v", err, store.run)
			}
		})
	}
	service, store, journals, _ := journalRecoveryFixture(t)
	journals.journals[store.run.ID] = journalFor(store.run)
	service.Workers.(*journalWorker).importErr = ErrUnavailable
	op, err := service.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-1", 1)
	if err != nil || op.Status != "pending" || store.run.ExecutionGeneration != 1 {
		t.Fatalf("transient import: %#v, %v", op, err)
	}
	service.Workers.(*journalWorker).importErr = nil
	service.reconcileRecoveries(t.Context())
	if store.run.ExecutionGeneration != 2 {
		t.Fatalf("retry did not import: %#v", store.run)
	}
}

// 端到端地使用 Postgres：Run 失败时核对保存 journal；Worker 丢失磁盘后，
// 用户恢复导入这份 journal，Worker 继续 Run 的下一代。
func TestPostgresRecoveryAfterWorkerLosesJournal(t *testing.T) {
	store := coworkTestStore(t)
	def := definition()
	def.Revision = 1
	if _, err := store.SaveDefinition(t.Context(), def, 0); err != nil {
		t.Fatal(err)
	}
	revision, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(t.Context(), revision); err != nil {
		t.Fatal(err)
	}
	run := automation.Run{Models: fixtureBindings(t, def), ID: journalRunID, WorkspaceID: "w", DefinitionID: def.ID, Revision: 1, Digest: revision.Digest, Status: "running", CreatedBy: "member", RunAs: "member", ExecutionGeneration: 1, WriterEpoch: 1, Sequence: 3}
	if _, err = store.CreateRun(t.Context(), run, "journal-loss", "request"); err != nil {
		t.Fatal(err)
	}
	failed := run
	failed.Status, failed.Sequence = "failed", 6
	recovered := run
	recovered.ExecutionGeneration, recovered.WriterEpoch, recovered.Sequence = 2, 2, 8
	worker := emptyDiskWorker(recovered)
	worker.result, worker.exported = failed, journalFor(failed)
	service := &Service{Gate: fixtureGate(), Agents: fixtureHubAgents{}, Store: store, Journals: store, Workers: worker, Recoveries: recoverytest.New(), Credentials: newFakeCredentials(),
		Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
			return nil, nil
		},
		Principals: func(context.Context, string) (iam.Principal, error) { return principal(iam.WorkspaceMember), nil }}
	if err = service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	op, err := service.Recover(t.Context(), principal(iam.WorkspaceMember), "w", run.ID, "recover-1", 1)
	if err != nil || op.Status != "applied" {
		t.Fatalf("op = %#v, %v", op, err)
	}
	got, err := store.GetRun(t.Context(), "w", run.ID)
	if err != nil || got.ExecutionGeneration != 2 || got.Status != "running" {
		t.Fatalf("run = %#v, %v", got, err)
	}
	if len(worker.imported) != 1 || worker.imported[0].Run.Sequence != 6 || worker.imported[0].Run.Status != "failed" {
		t.Fatalf("imported = %#v", worker.imported)
	}
}
