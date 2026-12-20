package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// failingLoadCultivationStore 模拟事务内读取草稿失败；目标解析阶段的 Load 仍可用。
type failingLoadCultivationStore struct {
	*memoryCultivationStore
	err error
}

func (s failingLoadCultivationStore) Transaction(ctx context.Context, employeeID string, run func(CultivationTransaction) error) error {
	return s.memoryCultivationStore.Transaction(ctx, employeeID, func(tx CultivationTransaction) error {
		return run(failingLoadCultivationTx{CultivationTransaction: tx, err: s.err})
	})
}

type failingLoadCultivationTx struct {
	CultivationTransaction
	err error
}

func (t failingLoadCultivationTx) Load() (Cultivation, error) { return Cultivation{}, t.err }

// racingCultivationStore 在重放检查之后、命令事务中返回并发写入的同 key 回执。
type racingCultivationStore struct {
	*memoryCultivationStore
	transactions int
	key          string
	action       string
}

func (s *racingCultivationStore) Transaction(ctx context.Context, employeeID string, run func(CultivationTransaction) error) error {
	s.transactions++
	return s.memoryCultivationStore.Transaction(ctx, employeeID, func(tx CultivationTransaction) error {
		if s.transactions == 2 {
			return run(racingCultivationTx{CultivationTransaction: tx, key: s.key, action: s.action})
		}
		return run(tx)
	})
}

type racingCultivationTx struct {
	CultivationTransaction
	key    string
	action string
}

func (t racingCultivationTx) Receipt(key string) (CultivationReceipt, error) {
	if key == t.key {
		return CultivationReceipt{Action: t.action, Fingerprint: "concurrent"}, nil
	}
	return t.CultivationTransaction.Receipt(key)
}

func TestCultivationCommandRejectsReceiptRacedAfterReplay(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	racing := &racingCultivationStore{memoryCultivationStore: newMemoryCultivationStore(), key: "save", action: "save"}
	service := New(Config{Store: store, Cultivation: racing})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	if _, err := service.CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充边界", ExecutionScope: scope}); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("raced receipt = %v", err)
	}
	if len(racing.rows) != 0 || len(racing.receipts) != 0 {
		t.Fatal("conflicting command wrote draft state")
	}
}

type cultivationGuardCommand struct {
	name string
	run  func(principal iam.Principal, employeeID string) error
}

func cultivationGuardCommands(ctx context.Context, service *Service, scope ExecutionScope) []cultivationGuardCommand {
	return []cultivationGuardCommand{
		{"save", func(p iam.Principal, id string) error {
			_, err := service.CultivationSave(ctx, p, "guard-save", CultivationSaveRequest{EmployeeID: id, ExecutionScope: scope})
			return err
		}},
		{"edit", func(p iam.Principal, id string) error {
			_, err := service.CultivationEdit(ctx, p, "guard-edit", CultivationEditRequest{EmployeeID: id, ExecutionScope: scope})
			return err
		}},
		{"propose", func(p iam.Principal, id string) error {
			_, err := service.CultivationPropose(ctx, p, "guard-propose", CultivationProposeRequest{EmployeeID: id, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
			return err
		}},
		{"prepare", func(p iam.Principal, id string) error {
			_, err := service.CultivationPrepare(ctx, p, "guard-prepare", CultivationPrepareRequest{EmployeeID: id, ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
			return err
		}},
		{"verify", func(p iam.Principal, id string) error {
			_, err := service.CultivationVerify(ctx, p, "guard-verify", CultivationVerifyRequest{EmployeeID: id, ExpectedRevision: 1, ExecutionScope: scope})
			return err
		}},
		{"apply", func(p iam.Principal, id string) error {
			_, err := service.CultivationApply(ctx, p, "guard-apply", CultivationApplyRequest{EmployeeID: id, ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
			return err
		}},
	}
}

func TestCultivationCommandsRejectUnauthorizedAndUnreadyTargets(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	private := testEmployee("alice", "")
	private.EmployeeID = "private"
	readOnly := testEmployee("alice", "ws")
	readOnly.EmployeeID, readOnly.ReadOnly = "hire", true
	unconfigured := testEmployee("alice", "ws")
	unconfigured.EmployeeID, unconfigured.Configuration = "unconfigured", nil
	root := testEmployee("alice", "ws")
	root.EmployeeID, root.Kind = "root", Root
	for _, value := range []Instance{private, readOnly, unconfigured, root} {
		store.rows[value.EmployeeID] = value
	}
	cultivation := newMemoryCultivationStore()
	service := New(Config{Store: store, Cultivation: cultivation, Planner: &countingPlanner{}})
	scope := ExecutionScope{WorkspaceID: "ws"}
	alice, bob := iamPrincipal("alice", "ws"), iamPrincipal("bob", "ws")
	commands := cultivationGuardCommands(t.Context(), service, scope)
	cases := []struct {
		name      string
		principal iam.Principal
		id        string
		want      error
	}{
		{"anonymous", iam.Principal{}, "emp", ErrForbidden},
		{"invisible", bob, "private", ErrNotFound},
		{"read only", alice, "hire", ErrReadOnly},
		{"unready", alice, "unconfigured", ErrNotReady},
		{"root", alice, "root", ErrInvalid},
	}
	for _, check := range cases {
		for _, command := range commands {
			t.Run(check.name+"/"+command.name, func(t *testing.T) {
				if err := command.run(check.principal, check.id); !errors.Is(err, check.want) {
					t.Fatalf("target error = %v, want %v", err, check.want)
				}
			})
		}
	}
	if len(cultivation.rows) != 0 || len(cultivation.receipts) != 0 || store.rows["emp"].Revision != 1 {
		t.Fatal("rejected cultivation command wrote state")
	}
}

func TestCultivationPrepareReportsDraftReadFailure(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	memory := newMemoryCultivationStore()
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	if _, err := New(Config{Store: store, Cultivation: memory}).CultivationSave(t.Context(), alice, "seed", CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充边界", ExecutionScope: scope}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("draft read failed")
	planner := &countingPlanner{changes: []CultivationChange{{Target: CultivationTargetRole, Title: "建议", After: "new instructions"}}}
	service := New(Config{Store: store, Cultivation: failingLoadCultivationStore{memoryCultivationStore: memory, err: boom}, Planner: planner})
	if _, err := service.CultivationPrepare(t.Context(), alice, "prepare", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: scope}); !errors.Is(err, boom) {
		t.Fatalf("draft read failure = %v", err)
	}
	if len(memory.rows["emp"].Changes) != 0 || memory.rows["emp"].Revision != 1 {
		t.Fatal("failed preparation wrote draft state")
	}
}
