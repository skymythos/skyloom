package remotetask

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

func TestPostgresTaskListPaginatesAndFiltersBeforeLimiting(t *testing.T) {
	repository, _, workspaceID := newPostgresCreationFixture(t, "list-pages")
	for n := range 21 {
		record := persistedRecord{TaskID: fmt.Sprintf("task-%02d", n), WorkspaceID: workspaceID, SandboxID: fmt.Sprintf("sandbox-%02d", n), Request: CreateRequest{Title: fmt.Sprintf("Title %02d", n)}}
		if n == 0 {
			record.Request.Title = "Needle 100% match"
			record.ListSnapshot = &TaskSnapshot{TaskID: record.TaskID, Status: TaskPaused, ExecutionGeneration: 1, RuntimeGeneration: 1}
		}
		if _, err := repository.Create(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	query := taskcontract.ListQuery{WorkspaceID: workspaceID, Page: 1, Size: 20}
	first, err := repository.ListPage(t.Context(), query)
	if err != nil || first.Total != 21 || len(first.Records) != 20 {
		t.Fatalf("first page=%+v err=%v", first, err)
	}
	query.Page = 2
	last, err := repository.ListPage(t.Context(), query)
	if err != nil || last.Total != 21 || len(last.Records) != 1 || last.Records[0].TaskID != "task-00" {
		t.Fatalf("last page=%+v err=%v", last, err)
	}
	query.Page, query.Query, query.Status = 1, "NEEDLE 100%", TaskPaused
	matched, err := repository.ListPage(t.Context(), query)
	if err != nil || matched.Total != 1 || len(matched.Records) != 1 || matched.Records[0].TaskID != "task-00" {
		t.Fatalf("filtered page=%+v err=%v", matched, err)
	}
	query.WorkspaceID = "another-workspace"
	other, err := repository.ListPage(t.Context(), query)
	if err != nil || other.Total != 0 || len(other.Records) != 0 {
		t.Fatalf("workspace isolation=%+v err=%v", other, err)
	}
}

type summaryProbeRunner struct {
	fakeRunner
	active, maximum, calls atomic.Int64
	started                chan struct{}
	release                chan struct{}
}

func (r *summaryProbeRunner) GetExecution(ctx context.Context, scope runnerport.ExecutionScope) (runnerport.Execution, error) {
	active := r.active.Add(1)
	defer r.active.Add(-1)
	for old := r.maximum.Load(); active > old; old = r.maximum.Load() {
		if r.maximum.CompareAndSwap(old, active) {
			break
		}
	}
	r.started <- struct{}{}
	select {
	case <-ctx.Done():
		return runnerport.Execution{}, ctx.Err()
	case <-r.release:
	}
	r.calls.Add(1)
	return runnerport.Execution{TaskID: scope.TaskID, WorkspaceID: scope.WorkspaceID, Status: runnerport.ExecutionPaused, ExecutionGeneration: 1, RuntimeGeneration: 1}, nil
}

func summaryProbeFixture(t *testing.T, count int) (*Manager, *summaryProbeRunner, *memoryRecordRepository) {
	t.Helper()
	repository := newMemoryRecordRepository()
	runner := &summaryProbeRunner{started: make(chan struct{}, count), release: make(chan struct{})}
	manager := &Manager{repository: repository, records: map[string]persistedRecord{}, routes: map[string]*route{}, provider: &fakeProvider{}}
	for n := range count {
		id := fmt.Sprintf("task-%d", n)
		record, err := repository.Create(t.Context(), persistedRecord{TaskID: id, WorkspaceID: "workspace"})
		if err != nil {
			t.Fatal(err)
		}
		manager.records[id] = record
		manager.routes[id] = &route{workspaceID: "workspace", runner: runner}
	}
	return manager, runner, repository
}

func TestSummaryRefreshBoundsRunnerConcurrencyAndDoesNotBlockList(t *testing.T) {
	manager, runner, repository := summaryProbeFixture(t, 5)
	done := make(chan struct{})
	go func() { manager.refreshTaskSummaries(t.Context()); close(done) }()
	for range 4 {
		select {
		case <-runner.started:
		case <-time.After(time.Second):
			t.Fatal("background probes did not start")
		}
	}
	page, err := manager.List(t.Context(), taskcontract.ListQuery{WorkspaceID: "workspace", Page: 1, Size: 20})
	if err != nil || page.Total != 5 || runner.active.Load() != 4 {
		t.Fatalf("list depended on blocked Runner probes: %+v %v", page, err)
	}
	close(runner.release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("refresh did not finish")
	}
	record, _ := repository.Get(t.Context(), "task-0")
	if runner.maximum.Load() != 4 || runner.calls.Load() != 5 || record.ListSnapshot == nil || record.ListSnapshot.Status != TaskPaused {
		t.Fatalf("unbounded or unpersisted summary: max=%d calls=%d snapshot=%+v", runner.maximum.Load(), runner.calls.Load(), record.ListSnapshot)
	}
}

func TestSummaryWorkerRefreshesOnTickAndStopsWithManagerContext(t *testing.T) {
	manager, runner, repository := summaryProbeFixture(t, 1)
	persisted := make(chan struct{}, 1)
	manager.repository = &summaryPersistenceRepository{recordRepository: repository, persisted: persisted}
	close(runner.release)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deadline := time.NewTimer(7 * time.Second)
	defer deadline.Stop()
	manager.wg.Add(1)
	go manager.runSummaryRefresh(ctx)
	select {
	case <-runner.started:
	case <-deadline.C:
		t.Fatal("summary worker did not refresh on its timer")
	}
	// Runner 已进入不代表摘要已保存；两次观察共用原总预算，完成后才测试关闭。
	select {
	case <-persisted:
	case <-deadline.C:
		t.Fatal("summary worker did not persist before shutdown")
	}
	cancel()
	manager.wg.Wait()
	record, _ := repository.Get(t.Context(), "task-0")
	if record.ListSnapshot == nil {
		t.Fatal("worker stopped without persisting the summary")
	}
}

func TestPostgresListStatusMatchesLostAndGenerationFences(t *testing.T) {
	repository, _, workspaceID := newPostgresCreationFixture(t, "list-status")
	record := persistedRecord{TaskID: "lost-task", WorkspaceID: workspaceID, SandboxID: "lost-sandbox", Lost: true, ListSnapshot: &TaskSnapshot{Status: TaskRunning, ExecutionGeneration: 1, RuntimeGeneration: 1}}
	if _, err := repository.Create(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	record = persistedRecord{TaskID: "terminal-task", WorkspaceID: workspaceID, SandboxID: "terminal-sandbox", ListSnapshot: &TaskSnapshot{Status: TaskRunning, ExecutionGeneration: 1, RuntimeGeneration: 1}, FinalSnapshot: &TaskSnapshot{Status: TaskCompleted}}
	if _, err := repository.Create(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	record = persistedRecord{TaskID: "new-runtime", WorkspaceID: workspaceID, SandboxID: "new-sandbox", RuntimeGeneration: 2, FinalSnapshot: &TaskSnapshot{Status: TaskCompleted, ExecutionGeneration: 1, RuntimeGeneration: 1}}
	if _, err := repository.Create(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status TaskStatus
		wantID string
	}{{TaskFailed, "lost-task"}, {TaskRunning, "new-runtime"}, {TaskCompleted, "terminal-task"}} {
		page, err := repository.ListPage(t.Context(), taskcontract.ListQuery{WorkspaceID: workspaceID, Status: tc.status, Page: 1, Size: 20})
		if err != nil || page.Total != 1 || len(page.Records) != 1 || page.Records[0].TaskID != tc.wantID || listedSnapshot(page.Records[0]).Status != tc.status {
			t.Fatalf("status %s: page=%+v err=%v", tc.status, page, err)
		}
	}
}

type failingTaskListRepository struct{ *memoryRecordRepository }

func (*failingTaskListRepository) ListPage(context.Context, taskcontract.ListQuery) (taskRecordPage, error) {
	return taskRecordPage{}, errors.New("database unavailable")
}

func TestManagerListKeepsUnreachableTasksWithoutRunnerCallsAndPropagatesReadFailure(t *testing.T) {
	record := normalizePersistedRecord(persistedRecord{TaskID: "lost", WorkspaceID: "workspace", Lost: true})
	repository := newMemoryRecordRepository(record)
	// 没有初始化 Runner 或 Manager 路由；持久列表必须仍能返回任务。
	manager := &Manager{repository: repository}
	query := taskcontract.ListQuery{WorkspaceID: "workspace", Page: 1, Size: 20}
	page, err := manager.List(t.Context(), query)
	if err != nil || page.Total != 1 || len(page.Tasks) != 1 || page.Tasks[0].Status != TaskFailed || page.Tasks[0].RuntimeAvailable {
		t.Fatalf("unreachable task disappeared: %+v %v", page, err)
	}
	manager.repository = &failingTaskListRepository{repository}
	if _, err = manager.List(t.Context(), query); err == nil {
		t.Fatal("database failure became an empty success")
	}
}

func TestPersistedListSummaryDoesNotRegressOrLeakPrivateReceipt(t *testing.T) {
	record := normalizePersistedRecord(persistedRecord{TaskID: "task", WorkspaceID: "workspace"})
	repository := newMemoryRecordRepository(record)
	record, _ = repository.Get(t.Context(), record.TaskID)
	manager := &Manager{repository: repository, records: map[string]persistedRecord{record.TaskID: record}}
	expectedRevision := record.Revision + 1
	completed := TaskSnapshot{TaskID: record.TaskID, Status: TaskCompleted, ExecutionGeneration: 1, RuntimeGeneration: 1, MemoryContribution: &taskcontract.MemoryContributionStatus{Status: "private-receipt"}}
	if err := manager.persistListSnapshot(t.Context(), completed); err != nil {
		t.Fatal(err)
	}
	for _, stale := range []TaskSnapshot{
		{TaskID: record.TaskID, Status: TaskRunning, ExecutionGeneration: 1, RuntimeGeneration: 1},
		{TaskID: record.TaskID, Status: TaskRunning, ExecutionGeneration: 2, RuntimeGeneration: 1},
		{TaskID: record.TaskID, Status: TaskRunning, ExecutionGeneration: 1, RuntimeGeneration: 2},
	} {
		if err := manager.persistListSnapshot(t.Context(), stale); err != nil {
			t.Fatal(err)
		}
	}
	stored, _ := repository.Get(t.Context(), record.TaskID)
	if stored.ListSnapshot == nil || stored.ListSnapshot.Status != TaskCompleted || stored.ListSnapshot.MemoryContribution != nil || stored.Revision != expectedRevision {
		t.Fatalf("summary regressed: %+v", stored.ListSnapshot)
	}
	if err := manager.persistListSnapshot(t.Context(), completed); err != nil {
		t.Fatal(err)
	}
	stored, _ = repository.Get(t.Context(), record.TaskID)
	if stored.Revision != expectedRevision {
		t.Fatal("unchanged summary caused another write")
	}
}

func TestPublishedMergeRequestUpdatesTerminalListWithoutRegressingExecution(t *testing.T) {
	record := normalizePersistedRecord(persistedRecord{TaskID: "task", WorkspaceID: "workspace", FinalSnapshot: &TaskSnapshot{Status: TaskCompleted, ExecutionGeneration: 1, RuntimeGeneration: 1}})
	repository := newMemoryRecordRepository(record)
	manager := &Manager{repository: repository, records: map[string]persistedRecord{record.TaskID: record}}
	published := taskcontract.MergeRequestSnapshot{Provider: "github", URL: "https://github.com/example/repo/pull/1", Number: 1}
	if err := manager.persistPublishedMergeRequest(t.Context(), record, published); err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.Get(t.Context(), record.TaskID)
	summary := listedSnapshot(stored)
	if summary.Status != TaskCompleted || summary.MergeRequest == nil || summary.MergeRequest.URL != published.URL {
		t.Fatalf("terminal metadata was frozen or execution regressed: %+v", summary)
	}
	previous := record
	record.ActiveExecutionGeneration = 2
	manager.records[record.TaskID] = record
	if err := manager.persistPublishedMergeRequest(t.Context(), previous, published); err != nil {
		t.Fatal(err)
	}
	if manager.records[record.TaskID].ListSnapshot != nil {
		t.Fatal("old publication changed a new execution generation")
	}
}

func TestSummaryRefreshExpiresPersonalTaskWithoutReadingDetail(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	record := persistedRecord{TaskID: "personal", WorkspaceID: "workspace", SandboxID: "personal", Request: CreateRequest{CreatedByUserID: "owner", ModelSource: "subscription"}, PersonalDeadline: now.Add(-time.Second), Creation: CreationState{Status: CreationSucceeded}, ListSnapshot: &TaskSnapshot{TaskID: "personal", WorkspaceID: "workspace", Status: TaskRunning, PersonalSubscription: &taskcontract.PersonalSubscription{RuntimeID: "codex", Prompt: "hello"}}}
	repository := newMemoryRecordRepository(record)
	record, err := repository.Get(t.Context(), record.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{repository: repository, records: map[string]persistedRecord{record.TaskID: record}, routes: map[string]*route{}, now: func() time.Time { return now }}
	manager.refreshTaskSummaries(t.Context())
	stored, err := repository.Get(t.Context(), record.TaskID)
	if err != nil || stored.FinalSnapshot == nil || stored.FinalSnapshot.Status != TaskFailed || stored.FinalSnapshot.PersonalSubscription.Error == "" || stored.TerminalAt == nil {
		t.Fatalf("personal expiry did not converge: %+v %v", stored.FinalSnapshot, err)
	}
}
