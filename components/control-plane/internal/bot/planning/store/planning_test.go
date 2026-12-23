package planningstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	workflowschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workflow"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type planningRepository interface {
	BeginPlanning(context.Context, planningstate.BeginRequest) (planningstate.Request, error)
	SavePlanningCheckpoint(context.Context, planningstate.CheckpointRequest) (planningstate.Request, error)
	CommitPlanning(context.Context, planningstate.CommitRequest, flowplanner.Snapshot) (planningstate.Receipt, error)
	CancelPlanning(context.Context, string, string) (planningstate.Request, error)
	GetPlanning(context.Context, string, string) (planningstate.Request, error)
	LoadPlanningSnapshot(context.Context, planningstate.Receipt) (flowplanner.Snapshot, error)
	ListGenerated(context.Context, string, string) ([]GeneratedSnapshot, error)
}

func TestMemoryPlanningContract(t *testing.T) { planningContract(t, NewMemory(), "memory") }
func TestPostgresPlanningContract(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, _ := NewPostgresRepository(pool)
	if err = workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	workspace := fmt.Sprintf("planning-%x", time.Now().UnixNano())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM workflow_planning_outbox WHERE workspace_id=$1`, workspace)
		_, _ = pool.Exec(ctx, `DELETE FROM workflow_planning_requests WHERE workspace_id=$1`, workspace)
		_, _ = pool.Exec(ctx, `DELETE FROM workflow_generated_flow_snapshots WHERE workspace_id=$1`, workspace)
	})
	planningContract(t, repo, workspace)
	var count int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM workflow_planning_outbox WHERE workspace_id=$1`, workspace).Scan(&count); err != nil || count < 1 {
		t.Fatalf("outbox count=%d err=%v", count, err)
	}
}

func planningContract(t *testing.T, repo planningRepository, workspace string) {
	ctx := t.Context()
	snapshot := generatedSnapshotForWorkspace(t, workspace, true)
	begin := planningstate.BeginRequest{WorkspaceID: workspace, RequestID: "one", TaskID: snapshot.TaskID, OwnerID: "owner", InputSHA256: strings.Repeat("a", 64)}
	request, err := repo.BeginPlanning(ctx, begin)
	if err != nil || request.Generation != 1 {
		t.Fatalf("begin=%+v %v", request, err)
	}
	if _, err = repo.BeginPlanning(ctx, begin); !errors.Is(err, planningstate.ErrFenced) {
		t.Fatalf("active duplicate=%v", err)
	}
	checkpoint := planningstate.CheckpointRequest{WorkspaceID: workspace, RequestID: "one", Generation: 1, OperationID: "cp-1", CandidateID: "candidate", Stage: "failed", Payload: []byte(`{"proposal":{},"evidence":[]}`)}
	request, err = repo.SavePlanningCheckpoint(ctx, checkpoint)
	if err != nil || request.Checkpoint.Revision != 1 {
		t.Fatalf("checkpoint=%+v %v", request, err)
	}
	if _, err = repo.SavePlanningCheckpoint(ctx, checkpoint); err != nil {
		t.Fatal(err)
	}
	conflict := checkpoint
	conflict.Payload = []byte(`{"proposal":{"changed":true}}`)
	if _, err = repo.SavePlanningCheckpoint(ctx, conflict); !errors.Is(err, planningstate.ErrConflict) {
		t.Fatalf("operation conflict=%v", err)
	}
	begin.ExpectedGeneration = 1
	request, err = repo.BeginPlanning(ctx, begin)
	if err != nil || request.Generation != 2 {
		t.Fatalf("resume=%+v %v", request, err)
	}
	if _, err = repo.SavePlanningCheckpoint(ctx, checkpoint); !errors.Is(err, planningstate.ErrFenced) {
		t.Fatalf("old generation=%v", err)
	}
	checkpoint.Generation = 2
	checkpoint.ExpectedRevision = 1
	checkpoint.OperationID = "ready"
	checkpoint.Stage = "ready"
	if _, err = repo.SavePlanningCheckpoint(ctx, checkpoint); err != nil {
		t.Fatal(err)
	}
	commit := planningstate.CommitRequest{WorkspaceID: workspace, RequestID: "one", Generation: 2, OperationID: "commit", CandidateRevision: 2, QualityReport: planningQuality(checkpoint.Payload, snapshot)}
	invalidQuality := commit
	invalidQuality.QualityReport = []byte(`{}`)
	if _, err = repo.CommitPlanning(ctx, invalidQuality, snapshot); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unbound quality accepted: %v", err)
	}
	receipt, err := repo.CommitPlanning(ctx, commit, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟成功回包丢失：重新读取请求和重复提交都返回同一事实，不能新增 Snapshot。
	recovered, err := repo.GetPlanning(ctx, workspace, "one")
	if err != nil || recovered.Receipt.SnapshotSHA256 != receipt.SnapshotSHA256 {
		t.Fatalf("recover=%+v %v", recovered, err)
	}
	replay, err := repo.CommitPlanning(ctx, commit, snapshot)
	if err != nil || replay.EventID != receipt.EventID {
		t.Fatalf("replay=%+v %v", replay, err)
	}
	different := commit
	different.OperationID = "other-finalize"
	differentSnapshot := generatedSnapshotForWorkspace(t, workspace, false)
	if _, err = repo.CommitPlanning(ctx, different, differentSnapshot); !errors.Is(err, planningstate.ErrConflict) {
		t.Fatalf("different snapshot accepted: %v", err)
	}
	commit.QualityReport = []byte(`{"different":true}`)
	if _, err = repo.CommitPlanning(ctx, commit, snapshot); !errors.Is(err, planningstate.ErrConflict) {
		t.Fatalf("commit key conflict=%v", err)
	}
	canceled, err := repo.CancelPlanning(ctx, workspace, "one")
	if err != nil || canceled.State != "committed" {
		t.Fatalf("late cancel=%+v %v", canceled, err)
	}
	if _, err = repo.LoadPlanningSnapshot(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	generated, err := repo.ListGenerated(ctx, workspace, snapshot.TaskID)
	if err != nil || len(generated) != 1 {
		t.Fatalf("snapshot count=%d %v", len(generated), err)
	}
	begin.ExpectedGeneration = 0
	begin.OwnerID = "other"
	if _, err = repo.BeginPlanning(ctx, begin); !errors.Is(err, planningstate.ErrConflict) {
		t.Fatalf("committed owner conflict=%v", err)
	}

	// 取消和提交共享同一仲裁锁；不论谁先到，只允许 canceled 或 committed 终态。
	begin.OwnerID = "owner"
	begin.RequestID = "race"
	if _, err = repo.BeginPlanning(ctx, begin); err != nil {
		t.Fatal(err)
	}
	checkpoint.RequestID = "race"
	checkpoint.Generation = 1
	checkpoint.ExpectedRevision = 0
	if _, err = repo.SavePlanningCheckpoint(ctx, checkpoint); err != nil {
		t.Fatal(err)
	}
	commit.QualityReport = planningQuality(checkpoint.Payload, snapshot)
	commit.RequestID = "race"
	commit.Generation = 1
	commit.CandidateRevision = 1
	var wg sync.WaitGroup
	start := make(chan struct{})
	var commitErr, cancelErr error
	wg.Add(2)
	go func() { defer wg.Done(); <-start; _, commitErr = repo.CommitPlanning(ctx, commit, snapshot) }()
	go func() { defer wg.Done(); <-start; _, cancelErr = repo.CancelPlanning(ctx, workspace, "race") }()
	close(start)
	wg.Wait()
	if cancelErr != nil {
		t.Fatal(cancelErr)
	}
	value, err := repo.GetPlanning(ctx, workspace, "race")
	if err != nil {
		t.Fatal(err)
	}
	if value.State == "canceled" && !errors.Is(commitErr, planningstate.ErrCanceled) {
		t.Fatalf("canceled commit=%v", commitErr)
	}
	if value.State == "committed" && commitErr != nil {
		t.Fatal(commitErr)
	}
	if value.State != "canceled" && value.State != "committed" {
		t.Fatalf("invalid terminal=%s", value.State)
	}
}

// outbox 写入失败必须回滚先写入的 Snapshot 和请求 receipt，避免半提交。
func TestPostgresPlanningRollbackAndUnavailableRead(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo, _ := NewPostgresRepository(pool)
	if err = workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	snapshot := generatedSnapshotForWorkspace(t, "rollback", true)
	_, err = repo.BeginPlanning(t.Context(), planningstate.BeginRequest{WorkspaceID: "rollback", RequestID: "r", TaskID: snapshot.TaskID, OwnerID: "owner", InputSHA256: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.SavePlanningCheckpoint(t.Context(), planningstate.CheckpointRequest{WorkspaceID: "rollback", RequestID: "r", Generation: 1, OperationID: "ready", CandidateID: "c", Stage: "ready", Payload: []byte(`{"proposal":{}}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `CREATE FUNCTION reject_planning_outbox() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected outbox failure'; END $$; CREATE TRIGGER reject_planning_outbox BEFORE INSERT ON workflow_planning_outbox FOR EACH ROW EXECUTE FUNCTION reject_planning_outbox()`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.CommitPlanning(t.Context(), planningstate.CommitRequest{WorkspaceID: "rollback", RequestID: "r", Generation: 1, OperationID: "commit", CandidateRevision: 1, QualityReport: planningQuality([]byte(`{"proposal":{}}`), snapshot)}, snapshot)
	if err == nil {
		t.Fatal("injected failure accepted")
	}
	state, err := repo.GetPlanning(t.Context(), "rollback", "r")
	if err != nil || state.Receipt != nil || state.State != "ready" {
		t.Fatalf("partial commit: %+v %v", state, err)
	}
	generated, err := repo.ListGenerated(t.Context(), "rollback", snapshot.TaskID)
	if err != nil || len(generated) != 0 {
		t.Fatalf("snapshot survived rollback: %d %v", len(generated), err)
	}
	pool.Close()
	if _, err = repo.GetPlanning(t.Context(), "rollback", "r"); !errors.Is(err, planningstate.ErrCommitUnknown) {
		t.Fatalf("unreadable DB must be unknown: %v", err)
	}
}

func planningQuality(payload []byte, snapshot flowplanner.Snapshot) []byte {
	raw, _ := json.Marshal(map[string]string{"validatorVersion": "contract/v1", "candidateDigest": planningstate.Digest(payload), "snapshotDigest": snapshot.SHA256, "requirementDigest": strings.Repeat("a", 64), "structuralStatus": "passed", "semanticStatus": "not_evaluated"})
	return raw
}
