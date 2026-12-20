package remotetask

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// 观察原 repository 真正成功的 Save，不伪造持久化或替换其 revision 检查。
type summaryPersistenceRepository struct {
	recordRepository
	persisted chan struct{}
}

func (r *summaryPersistenceRepository) Save(ctx context.Context, record persistedRecord, expected uint64) (persistedRecord, error) {
	saved, err := r.recordRepository.Save(ctx, record, expected)
	if err == nil && saved.ListSnapshot != nil {
		select {
		case r.persisted <- struct{}{}:
		default:
		}
	}
	return saved, err
}

type summaryCancellationRunner struct {
	*summaryProbeRunner
	result chan error
}

func (r *summaryCancellationRunner) GetExecution(ctx context.Context, scope runnerport.ExecutionScope) (runnerport.Execution, error) {
	value, err := r.summaryProbeRunner.GetExecution(ctx, scope)
	r.result <- err
	return value, err
}

func TestSummaryRefreshCancellationBeforeProbeResultDoesNotPersist(t *testing.T) {
	manager, runner, repository := summaryProbeFixture(t, 1)
	result := make(chan error, 1)
	manager.routes["task-0"].runner = &summaryCancellationRunner{summaryProbeRunner: runner, result: result}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deadline := time.NewTimer(7 * time.Second)
	defer deadline.Stop()
	done := make(chan struct{})
	go func() { manager.refreshTaskSummaries(ctx); close(done) }()
	select {
	case <-runner.started:
	case <-deadline.C:
		t.Fatal("summary probe did not start")
	}
	// release 保持未关闭，取消是 GetExecution 唯一可完成的分支。
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("probe did not observe cancellation: %v", err)
		}
	case <-deadline.C:
		t.Fatal("summary probe did not stop with its context")
	}
	select {
	case <-done:
	case <-deadline.C:
		t.Fatal("summary refresh did not stop after probe cancellation")
	}
	record, err := repository.Get(t.Context(), "task-0")
	if err != nil || runner.calls.Load() != 0 || runner.active.Load() != 0 || record.ListSnapshot != nil {
		t.Fatalf("canceled probe produced a successful summary: calls=%d active=%d snapshot=%+v err=%v", runner.calls.Load(), runner.active.Load(), record.ListSnapshot, err)
	}
}

type durableTaskProbeRunner struct {
	fakeRunner
	runtime atomic.Uint64
	calls   atomic.Int64
}

func (r *durableTaskProbeRunner) GetExecution(_ context.Context, scope runnerport.ExecutionScope) (runnerport.Execution, error) {
	r.calls.Add(1)
	return runnerport.Execution{TaskID: scope.TaskID, WorkspaceID: scope.WorkspaceID, Status: runnerport.ExecutionCompleted, RuntimeGeneration: r.runtime.Load(), ExecutionGeneration: 1}, nil
}

func TestPostgresDurableTaskObservationConvergesWithoutTaskReads(t *testing.T) {
	repository, _, workspace := newPostgresCreationFixture(t, "durable-task-observation")
	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runner := &durableTaskProbeRunner{}
	runner.runtime.Store(1)
	var dials atomic.Int64
	manager := &Manager{
		ctx: ctx, now: time.Now, repository: repository, records: make(map[string]persistedRecord), routes: make(map[string]*route),
		provider: &fakeProvider{}, dialRunnerAccess: func(sandbox.RunnerAccess, string) (runnerport.Client, error) {
			dials.Add(1)
			return runner, nil
		},
	}
	reader := &Manager{ctx: ctx, now: time.Now, repository: repository, records: make(map[string]persistedRecord), routes: make(map[string]*route)}
	reader.summaryWorkerActive.Store(true)
	manager.summaryWorkerActive.Store(true)
	record, err := repository.Create(ctx, persistedRecord{
		TaskID: "cross-replica-task", WorkspaceID: workspace, SandboxID: "cross-replica-sandbox",
		RuntimeGeneration: 2, ActiveExecutionGeneration: 1, Request: CreateRequest{Title: "Task"},
		Creation: CreationState{Status: CreationSucceeded, RunID: "creation-current", AcceptedAt: now},
		Sandbox:  sandbox.Handle{ID: "test:current", TaskID: "cross-replica-sandbox", WorkspaceID: workspace},
	})
	if err != nil {
		t.Fatal(err)
	}
	revoked := iam.WithPrincipal(ctx, iam.Principal{SubjectID: "former-member", WorkspaceIDs: []string{"different-workspace"}})
	if _, err := reader.Snapshot(revoked, workspace, record.TaskID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("durable snapshot read after workspace access was removed: %v", err)
	}

	for range 2 {
		snapshot, err := reader.Snapshot(ctx, workspace, record.TaskID)
		if err != nil || snapshot.Status != TaskRunning {
			t.Fatalf("snapshot before background completion: status=%s err=%v", snapshot.Status, err)
		}
	}
	manager.refreshTaskSummaries(ctx)
	stale, err := repository.Get(ctx, record.TaskID)
	if err != nil || stale.Revision != record.Revision || stale.TerminalAt != nil || runner.calls.Load() != 1 {
		t.Fatalf("a read or obsolete runtime altered Task: revision=%d terminal=%v runner calls=%d err=%v", stale.Revision, stale.TerminalAt, runner.calls.Load(), err)
	}
	if _, cached := manager.routes[record.TaskID]; cached {
		t.Fatal("wrong-generation Runner route was published")
	}

	runner.runtime.Store(2)
	manager.wg.Add(1)
	go manager.runSummaryRefresh(ctx)
	t.Cleanup(func() { cancel(); manager.wg.Wait() })
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	probe := time.NewTicker(50 * time.Millisecond)
	defer probe.Stop()
	for {
		select {
		case <-timeout.C:
			t.Fatal("no replica closed the Task in the background")
		case <-probe.C:
		}
		current, err := repository.Get(ctx, record.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if current.TerminalAt == nil {
			continue
		}
		if current.ListSnapshot == nil || current.ListSnapshot.Status != TaskCompleted || dials.Load() != 2 {
			t.Fatalf("unconfirmed Task close: snapshot=%+v dials=%d", current.ListSnapshot, dials.Load())
		}
		snapshot, err := reader.Snapshot(ctx, workspace, record.TaskID)
		if err != nil || snapshot.Status != TaskCompleted || runner.calls.Load() != 2 {
			t.Fatalf("reader did not see committed terminal snapshot: status=%s runner calls=%d err=%v", snapshot.Status, runner.calls.Load(), err)
		}
		return
	}
}

func TestPostgresActiveTaskObservationPageUsesIndexAndSkipsTerminalRows(t *testing.T) {
	repository, pool, workspace := newPostgresCreationFixture(t, "durable-observation-page")
	now := time.Now()
	for _, id := range []string{"task-a", "task-b", "task-c"} {
		record := persistedRecord{
			TaskID: id, WorkspaceID: workspace, SandboxID: "sandbox-" + id,
			Creation: CreationState{Status: CreationSucceeded, RunID: "creation-" + id},
			Sandbox:  sandbox.Handle{ID: "test:" + id, TaskID: "sandbox-" + id},
		}
		if id == "task-b" {
			record.TerminalAt = &now
		}
		if _, err := repository.Create(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	page1, err := repository.listActiveTaskObservations(t.Context(), "", 1)
	if err != nil || !reflect.DeepEqual(page1, []activeTaskObservation{{"task-a", workspace, 1}}) {
		t.Fatalf("first probe page=%+v err=%v", page1, err)
	}
	page2, err := repository.listActiveTaskObservations(t.Context(), "task-a", 1)
	if err != nil || !reflect.DeepEqual(page2, []activeTaskObservation{{"task-c", workspace, 1}}) {
		t.Fatalf("second probe page=%+v err=%v", page2, err)
	}
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(t.Context(), "EXPLAIN "+activeTaskObservationsSQL, "task-a", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if rendered := strings.Join(plan, "\\n"); !strings.Contains(rendered, "Index Only Scan using task_orchestration_records_active_observation_idx") {
		t.Fatalf("expected indexed metadata-only probe, found %s", rendered)
	}
}

type historyTaskProbeRunner struct {
	fakeRunner
	status  runnerport.ExecutionStatus
	runtime uint64
	calls   int
}

func (r *historyTaskProbeRunner) GetExecution(_ context.Context, scope runnerport.ExecutionScope) (runnerport.Execution, error) {
	r.calls++
	return runnerport.Execution{
		TaskID: scope.TaskID, WorkspaceID: scope.WorkspaceID, Status: r.status,
		RuntimeGeneration: r.runtime, ExecutionGeneration: 1,
	}, nil
}

func TestPostgresDurableTaskObservationUsesManagedHistoryAfterSandboxDisappears(t *testing.T) {
	repository, _, workspace := newPostgresCreationFixture(t, "managed-history-observation")
	ctx := t.Context()
	runner := &historyTaskProbeRunner{status: runnerport.ExecutionRunning, runtime: 2}
	replica := func() *Manager {
		return &Manager{
			ctx: ctx, now: time.Now, repository: repository, records: make(map[string]persistedRecord), routes: make(map[string]*route),
			provider:            &fakeProvider{getErr: sandbox.ErrNotFound},
			usesInProcessRunner: func(sandbox.Handle, sandbox.RunnerAccess) bool { return true },
			dialRunnerAccess:    func(sandbox.RunnerAccess, string) (runnerport.Client, error) { return runner, nil },
		}
	}
	record, err := repository.Create(ctx, persistedRecord{
		TaskID: "history-task", WorkspaceID: workspace, SandboxID: "history-sandbox",
		RuntimeGeneration: 2, ActiveExecutionGeneration: 1, Request: CreateRequest{Title: "Task", CreatedByUserID: "task-owner"},
		Creation: CreationState{Status: CreationSucceeded, RunID: "creation-history", AcceptedAt: time.Now().UTC()},
		Sandbox:  sandbox.Handle{ID: "test:history", TaskID: "history-sandbox", WorkspaceID: workspace, Endpoint: "http://runner:8081"},
	})
	if err != nil {
		t.Fatal(err)
	}
	active := activeTaskObservation{record.TaskID, workspace, record.Revision}
	first, second := replica(), replica()
	if _, err = first.loadTaskForObservation(ctx, active); err != nil {
		t.Fatal(err)
	}
	if err = first.recover(ctx); err != nil {
		t.Fatal(err)
	}
	if route := first.routes[record.TaskID]; route == nil || route.last.Status == TaskFailed {
		t.Fatalf("startup synthesized a failure without a terminal outcome: %+v", route)
	}
	if _, err := first.Subscribe(ctx, workspace, record.TaskID, 0); !errors.Is(err, errRunnerNotPublished) {
		t.Fatalf("subscription for a missing runtime: %v", err)
	}
	first.refreshDurableTaskObservation(ctx, active)
	current, err := repository.Get(ctx, record.TaskID)
	if err != nil || current.TerminalAt != nil || current.Revision != record.Revision {
		t.Fatalf("nonterminal history changed durable Task: %+v, %v", current, err)
	}
	runner.status, runner.runtime = runnerport.ExecutionCompleted, 1
	first.refreshDurableTaskObservation(ctx, active)
	current, err = repository.Get(ctx, record.TaskID)
	if err != nil || current.TerminalAt != nil || current.Revision != record.Revision {
		t.Fatalf("old runtime history changed durable Task: %+v, %v", current, err)
	}

	runner.runtime = 2
	second.refreshDurableTaskObservation(ctx, active)
	current, err = repository.Get(ctx, record.TaskID)
	if err != nil || current.TerminalAt == nil || current.ListSnapshot == nil ||
		current.ListSnapshot.Status != TaskCompleted || current.ListSnapshot.RuntimeAvailable {
		t.Fatalf("managed terminal outcome not persisted: %+v, %v", current, err)
	}
	first.refreshDurableTaskObservation(ctx, active)
	second.refreshDurableTaskObservation(ctx, active)
	verifyManagedHistoryNotification(t, repository, workspace, record.TaskID)
	if runner.calls < 3 {
		t.Fatalf("expected history probes for all outcomes, got %d", runner.calls)
	}
}

func verifyManagedHistoryNotification(t *testing.T, repository *PostgresRepository, workspaceID, taskID string) {
	t.Helper()
	notified := 0
	notify := func(_ context.Context, event TaskTerminalNotification) error {
		notified++
		if event.WorkspaceID != workspaceID || event.TaskID != taskID || event.OwnerUserID != "task-owner" || event.Status != TaskCompleted {
			t.Fatalf("notification scope or outcome mismatch: %+v", event)
		}
		return nil
	}
	for i := range 2 {
		more, err := deliverTerminalNotification(t.Context(), repository, notify)
		if err != nil || more != (i == 0) {
			t.Fatalf("notification read %d: found=%t, err=%v", i, more, err)
		}
	}
	if notified != 1 {
		t.Fatalf("expected one terminal notification, got %d", notified)
	}
}
