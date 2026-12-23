package remotetask

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 真 PostgreSQL 重连后读取同一冻结scope，并只读确认Runner已提交的原回执。
func TestResumePostgresScopeAndCheckpointSurviveReconnect(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := recovery.PostgresStore{Pool: pool}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	manager, runner, _, _, _ := resumeRecoveryFixture(t)
	manager.recoveries = store
	runner.loseResponse = true
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	pending, err := store.Get(t.Context(), resumeKey())
	if err != nil || pending.Status != "pending" {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	var payload resumePayload
	if err := json.Unmarshal(pending.Payload, &payload); err != nil || payload.Scope == nil {
		t.Fatalf("payload=%+v err=%v", payload, err)
	}
	pool.Close()
	reopened, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	manager.recoveries = recovery.PostgresStore{Pool: reopened}
	record := manager.records[resumeInput().TaskID]
	record.ActiveExecutionGeneration = 6
	record.RetentionExecutionGeneration = 6
	record.SnapshotID = "keep-six"
	manager.records[record.TaskID] = record
	runner.snapshot.ExecutionGeneration = 99
	runner.snapshot.RuntimeGeneration = 99
	// Retry 调用 Execute 不等待后台 next_attempt_at，但仍使用数据库原 lease 与命令。
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	status, err := manager.RecoveryStatus(t.Context(), "w", resumeInput().TaskID, "resume-fixed")
	if err != nil || status.Status != "applied" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	var receipt struct {
		Generation uint64          `json:"generation"`
		Checkpoint json.RawMessage `json:"checkpoint"`
	}
	if err := json.Unmarshal(status.Receipt, &receipt); err != nil || receipt.Generation != 5 || len(receipt.Checkpoint) == 0 {
		t.Fatalf("receipt=%s err=%v", status.Receipt, err)
	}
	calls := runner.requests()
	runner.mu.Lock()
	query := runner.lookups[len(runner.lookups)-1]
	runner.mu.Unlock()
	if len(calls) != 1 || !reflect.DeepEqual(normalizeResumeLookup(calls[0]), normalizeResumeLookup(query)) {
		t.Fatalf("calls=%+v", calls)
	}
	if !reflect.DeepEqual(manager.records[record.TaskID], record) {
		t.Fatal("receipt recovery changed later generation retention")
	}
}
