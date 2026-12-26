package remotetask

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

type failingApprovalRunner struct {
	*fakeRunner
	err error
}

func (r failingApprovalRunner) GetExecution(context.Context, runnerport.ExecutionScope) (runnerport.Execution, error) {
	return runnerport.Execution{}, r.err
}

func TestPostgresInteractionPaginationReadsAllDurableTasksAndErrors(t *testing.T) {
	repository, pool, workspace := newPostgresCreationFixture(t, "interaction-page")
	for n := range 205 {
		_, err := repository.Create(t.Context(), persistedRecord{TaskID: fmt.Sprintf("task-%03d", n), WorkspaceID: workspace, SandboxID: fmt.Sprintf("sandbox-%03d", n), Request: CreateRequest{Title: "Approval task", CreatedByUserID: "owner"}})
		if err != nil {
			t.Fatal(err)
		}
	}
	// 没有 routes/records 缓存也必须完整枚举。
	manager := &Manager{repository: repository}
	cursor := ""
	seen := map[string]bool{}
	for {
		page, err := manager.ListInteractionTasks(t.Context(), cursor, 37)
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range page.Tasks {
			if seen[task.TaskID] || task.WorkspaceID != workspace || task.CreatedByUserID != "owner" {
				t.Fatalf("bad task %+v", task)
			}
			seen[task.TaskID] = true
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	if len(seen) != 205 {
		t.Fatalf("truncated scan: %d", len(seen))
	}
	pool.Close()
	if page, err := manager.ListInteractionTasks(t.Context(), "", 37); err == nil {
		t.Fatalf("database failure hidden as empty page: %+v", page)
	}
}
func TestInteractionTaskGenerationsReadOnlyPage(t *testing.T) {
	repo, pool, workspace := newPostgresCreationFixture(t, "interaction-generations")
	manager := &Manager{repository: repo}
	ctx := t.Context()
	for _, id := range []string{"current", "private", "lost", "archived", "deleting", "local", "restoring"} {
		record := persistedRecord{TaskID: id, WorkspaceID: workspace, SandboxID: "box-" + id, ActiveExecutionGeneration: 3,
			Request: CreateRequest{CreatedByUserID: "owner"}, SandboxDeleted: id == "archived", DeletionPending: id == "deleting", Lost: id == "lost"}
		if id == "private" {
			record.Request.ModelSource = "subscription"
		}
		record.LocalFrozen = id == "local"
		if id == "restoring" {
			record.Restore = &persistedRestore{State: RestorePreparing}
		}
		if _, err := repo.Create(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	ids := []string{"current", "private", "missing", "current", "lost", "archived", "deleting", "local", "restoring"}
	check := func(actor, ws string, want map[string]uint64) {
		t.Helper()
		got, err := manager.InteractionTaskGenerations(ctx, actor, ws, ids)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("read for %s/%s = %v, %v", actor, ws, got, err)
		}
	}
	check("owner", workspace, map[string]uint64{"private": 3, "current": 3})
	check("other", workspace, map[string]uint64{"current": 3})
	check("other", "other-workspace", nil)
	if _, err := manager.InteractionTaskGenerations(ctx, "owner", workspace, make([]string, 101)); err == nil {
		t.Fatal("unbounded batch allowed")
	}
	if _, err := pool.Exec(ctx, "UPDATE task_orchestration_records SET active_execution_generation=9 WHERE task_id='current'"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.InteractionTaskGenerations(ctx, "owner", workspace, ids); err == nil {
		t.Fatal("mismatched generation accepted")
	}
}

func TestApprovalAuthorizedRechecksImmediatelyBeforeRunner(t *testing.T) {
	input, manager, runner, _ := approvalResultFixture(t, 4, "approve")
	denied := errors.New("authorization revoked")
	if _, err := manager.DecideCompletionApprovalAuthorized(t.Context(), input, func(context.Context) error { return denied }); !errors.Is(err, denied) || runner.applyCalls != 0 {
		t.Fatalf("revoked command dispatched %d %v", runner.applyCalls, err)
	}
}

func TestManagerActionsHandleNilOrArchivedRouteRunnerWithoutPanic(t *testing.T) {
	manager := &Manager{
		routes: map[string]*route{
			"task-nil":      {workspaceID: "ws-1"},
			"task-archived": {workspaceID: "ws-1", archived: true},
		},
		records: map[string]persistedRecord{},
	}
	for _, taskID := range []string{"task-nil", "task-archived"} {
		if _, err := manager.ListStageFiles(t.Context(), "ws-1", taskID, "node-1", taskcontract.StageFileCode); !errors.Is(err, ErrStageFilesUnavailable) {
			t.Fatalf("ListStageFiles(%s) err=%v, want ErrStageFilesUnavailable", taskID, err)
		}
		if _, err := manager.ReadStageFile(t.Context(), "ws-1", taskID, "node-1", taskcontract.StageFileCode, "a.go", 0, 1024); !errors.Is(err, ErrStageFilesUnavailable) {
			t.Fatalf("ReadStageFile(%s) err=%v, want ErrStageFilesUnavailable", taskID, err)
		}
		if _, err := manager.ReadTaskDiff(t.Context(), "ws-1", taskID, "node-1", 0, 1024); !errors.Is(err, ErrStageFilesUnavailable) {
			t.Fatalf("ReadTaskDiff(%s) err=%v, want ErrStageFilesUnavailable", taskID, err)
		}
		if err := manager.PauseTask(t.Context(), "ws-1", taskID, "u-1"); !errors.Is(err, ErrSandboxRouteUnavailable) {
			t.Fatalf("PauseTask(%s) err=%v, want ErrSandboxRouteUnavailable", taskID, err)
		}
		if err := manager.Intervene(t.Context(), "ws-1", taskID, "node-1", "hi"); !errors.Is(err, ErrSandboxRouteUnavailable) {
			t.Fatalf("Intervene(%s) err=%v, want ErrSandboxRouteUnavailable", taskID, err)
		}
		if _, err := manager.PublishMergeRequest(t.Context(), "ws-1", taskID, "u-1"); !errors.Is(err, ErrSandboxRouteUnavailable) {
			t.Fatalf("PublishMergeRequest(%s) err=%v, want ErrSandboxRouteUnavailable", taskID, err)
		}
		if err := manager.ApplyIDEIntent(t.Context(), "ws-1", taskID, "node-1", "u-1", "stop", ""); !errors.Is(err, ErrSandboxRouteUnavailable) {
			t.Fatalf("ApplyIDEIntent(%s) err=%v, want ErrSandboxRouteUnavailable", taskID, err)
		}
	}
}

func TestGetApprovalExecutionHandlesOfflineClosedVsActiveTasks(t *testing.T) {
	now := time.Now().UTC()
	closedTerminal := persistedRecord{
		TaskID: "task-terminal", WorkspaceID: "ws-1",
		Creation:   CreationState{Status: CreationSucceeded},
		TerminalAt: &now,
	}
	closedArchived := persistedRecord{
		TaskID: "task-archived", WorkspaceID: "ws-1",
		Creation:       CreationState{Status: CreationSucceeded},
		SandboxDeleted: true,
	}
	activeOffline := persistedRecord{
		TaskID: "task-active", WorkspaceID: "ws-1",
		Creation: CreationState{Status: CreationSucceeded},
	}
	closedWithFailingRunner := persistedRecord{
		TaskID: "task-closed-relay-err", WorkspaceID: "ws-1",
		Creation:   CreationState{Status: CreationSucceeded},
		TerminalAt: &now,
	}
	activeWithFailingRunner := persistedRecord{
		TaskID: "task-active-relay-err", WorkspaceID: "ws-1",
		Creation: CreationState{Status: CreationSucceeded},
	}
	repo := &memoryRecordRepository{records: map[string]persistedRecord{
		closedTerminal.TaskID:          closedTerminal,
		closedArchived.TaskID:          closedArchived,
		closedWithFailingRunner.TaskID: closedWithFailingRunner,
		activeOffline.TaskID:           activeOffline,
		activeWithFailingRunner.TaskID: activeWithFailingRunner,
	}}
	failRunner := failingApprovalRunner{fakeRunner: &fakeRunner{}, err: runnerport.ErrRemoteFailure}
	manager := &Manager{
		repository: repo,
		routes: map[string]*route{
			closedArchived.TaskID:          {workspaceID: "ws-1", archived: true},
			closedWithFailingRunner.TaskID: {workspaceID: "ws-1", runner: failRunner},
			activeOffline.TaskID:           {workspaceID: "ws-1", lost: true},
			activeWithFailingRunner.TaskID: {workspaceID: "ws-1", runner: failRunner},
		},
		records: map[string]persistedRecord{
			closedTerminal.TaskID:          closedTerminal,
			closedArchived.TaskID:          closedArchived,
			closedWithFailingRunner.TaskID: closedWithFailingRunner,
			activeOffline.TaskID:           activeOffline,
			activeWithFailingRunner.TaskID: activeWithFailingRunner,
		},
	}
	for _, id := range []string{closedTerminal.TaskID, closedArchived.TaskID, closedWithFailingRunner.TaskID} {
		exec, err := manager.GetApprovalExecution(t.Context(), "ws-1", id)
		if err != nil || exec.PendingApproval != nil || exec.TaskID != id {
			t.Fatalf("closed task %s got exec=%+v err=%v, want nil err & empty pending", id, exec, err)
		}
	}
	for _, id := range []string{activeOffline.TaskID, activeWithFailingRunner.TaskID} {
		if _, err := manager.GetApprovalExecution(t.Context(), "ws-1", id); !errors.Is(err, runnerport.ErrRemoteFailure) {
			t.Fatalf("active offline task %s err=%v, want ErrRemoteFailure", id, err)
		}
	}
}
