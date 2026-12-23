package agentconversation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type purgeExecutionBarrier struct {
	started, canceled           chan string
	inputStarted, inputCanceled chan string
	hold                        map[string]bool
	release                     chan struct{}
	once                        sync.Once
}

func newPurgeExecutionBarrier(hold ...string) *purgeExecutionBarrier {
	e := &purgeExecutionBarrier{started: make(chan string, 8), canceled: make(chan string, 8), inputStarted: make(chan string, 8), inputCanceled: make(chan string, 8), hold: map[string]bool{}, release: make(chan struct{})}
	for _, id := range hold {
		e.hold[id] = true
	}
	return e
}

func (e *purgeExecutionBarrier) Run(ctx context.Context, q native.RunRequest, emit func(native.Event) error) error {
	if err := emit(native.Event{Sequence: 1, Kind: "session", NativeSessionID: "purge-native"}); err != nil {
		return err
	}
	e.started <- q.TurnID
	<-ctx.Done()
	e.canceled <- q.TurnID
	if e.hold[q.TurnID] {
		<-e.release
	}
	return ctx.Err()
}

func (*purgeExecutionBarrier) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func (e *purgeExecutionBarrier) Steer(ctx context.Context, q native.InputRequest) (native.InputReceipt, error) {
	e.inputStarted <- q.InputID
	<-ctx.Done()
	e.inputCanceled <- q.InputID
	<-e.release
	return native.InputReceipt{}, ctx.Err()
}

func (e *purgeExecutionBarrier) unblock() { e.once.Do(func() { close(e.release) }) }

func awaitPurgeExecution(t *testing.T, events <-chan string, want string) {
	t.Helper()
	select {
	case id := <-events:
		if id != want {
			t.Fatalf("execution event=%q, want=%q", id, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("execution event missing: %s", want)
	}
}

type purgeExecutionResult struct {
	value any
	err   error
}

func startPurgeExecution(ctx context.Context, store *Store, command api.Request) <-chan purgeExecutionResult {
	done := make(chan purgeExecutionResult, 1)
	go func() {
		value, err := store.ProjectOperation(ctx, command)
		done <- purgeExecutionResult{value: value, err: err}
	}()
	return done
}

func requirePurgeExecutionFinished(t *testing.T, done <-chan purgeExecutionResult) {
	t.Helper()
	select {
	case result := <-done:
		if result.err != nil || !result.value.(api.ProjectPurgeResult).Purged {
			t.Fatalf("purge failed: %#v %v", result.value, result.err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("purge did not finish after execution exit")
	}
}

func requirePurgeProjectRetained(t *testing.T, store *Store, project string, done <-chan purgeExecutionResult) {
	t.Helper()
	select {
	case result := <-done:
		t.Fatalf("purge passed a live execution: %#v %v", result.value, result.err)
	default:
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM projects WHERE id=?`, project).Scan(&count); err != nil || count != 1 {
		t.Fatalf("live execution lost project records: count=%d err=%v", count, err)
	}
}

func TestProjectPurgeCancelsRunningAndQueuedTurnsBeforeErasingRecords(t *testing.T) {
	t.Parallel()
	executor := newPurgeExecutionBarrier("target-running")
	runner := openProjectGRPCFixture(t, executor)
	t.Cleanup(executor.unblock)
	project := grpcProject(t, runner, "execution-purge")
	conversation := grpcPrepareConversation(t, runner, project.ID, "execution-target")
	other := grpcPrepareConversation(t, runner, "", "execution-other")
	grpcAcceptTurn(t, runner, conversation, "target-running")
	awaitPurgeExecution(t, executor.started, "target-running")
	grpcAcceptTurn(t, runner, conversation, "target-queued")
	waitProjectTurn(t, runner.store, conversation.ID, "target-queued", "queued")
	grpcAcceptTurn(t, runner, other, "other-running")
	awaitPurgeExecution(t, executor.started, "other-running")
	project = archivePurgeFixture(t, runner.store, project)
	runner.store.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	done := startPurgeExecution(t.Context(), runner.store, purgeRequest(project))
	awaitPurgeExecution(t, executor.canceled, "target-running")
	requirePurgeProjectRetained(t, runner.store, project.ID, done)
	if _, err := runner.store.db.Exec(`UPDATE turns SET status='running' WHERE id='target-queued'`); err == nil {
		t.Fatal("queued execution crossed durable purge admission fence")
	}
	executor.unblock()
	requirePurgeExecutionFinished(t, done)
	runner.server.mu.Lock()
	otherRunning := runner.server.running["other-running"] != nil
	queuedRunning := runner.server.running["target-queued"] != nil
	runner.server.mu.Unlock()
	if !otherRunning || queuedRunning {
		t.Fatal("purge failed to drain queued wrapper or stopped unrelated execution")
	}
	select {
	case id := <-executor.started:
		t.Fatalf("queued target entered executor: %s", id)
	default:
	}
	if _, err := runner.store.Binding(t.Context(), other.WorkspaceID, other.ID); err != nil {
		t.Fatalf("unrelated conversation was deleted: %v", err)
	}
}

func TestProjectPurgeExecutionTimeoutRetainsIntentForSameCommandRetry(t *testing.T) {
	t.Parallel()
	executor := newPurgeExecutionBarrier("held-turn")
	runner := openProjectGRPCFixture(t, executor)
	t.Cleanup(executor.unblock)
	project := grpcProject(t, runner, "execution-retry")
	conversation := grpcPrepareConversation(t, runner, project.ID, "retry-target")
	grpcAcceptTurn(t, runner, conversation, "held-turn")
	awaitPurgeExecution(t, executor.started, "held-turn")
	project = archivePurgeFixture(t, runner.store, project)
	runner.store.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	command := purgeRequest(project)
	ctx, cancel := context.WithCancel(t.Context())
	done := startPurgeExecution(ctx, runner.store, command)
	awaitPurgeExecution(t, executor.canceled, "held-turn")
	cancel()
	select {
	case result := <-done:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("interrupted execution wait lost cancellation: %v", result.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("purge execution wait ignored cancellation")
	}
	raw, err := runner.store.ProjectOperation(t.Context(), api.Request{Operation: "project.get", WorkspaceID: project.WorkspaceID, ProjectID: project.ID})
	if err != nil || raw.(api.Project).PurgeState != "failed" {
		t.Fatalf("failed stop lost durable continuation: %#v %v", raw, err)
	}
	retry := startPurgeExecution(t.Context(), runner.store, command)
	requirePurgeProjectRetained(t, runner.store, project.ID, retry)
	executor.unblock()
	requirePurgeExecutionFinished(t, retry)
}

func TestProjectPurgeWaitsForIndependentMainInputWorkerExit(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project := createProjectFixture(t, store, "input-worker-purge")
	conversation := fixture("input-main").Conversation
	conversation.ProjectID, conversation.ProjectRole = project.ID, "main"
	conversation.RuntimeID, conversation.EnvironmentGeneration = "pi", 7
	conversation, err := store.Prepare(t.Context(), conversation)
	if err != nil {
		t.Fatal(err)
	}
	executor := newPurgeExecutionBarrier()
	server, err := NewServer(t.Context(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	t.Cleanup(executor.unblock)
	original := callMainInput(t, server, conversation, "input-original")
	awaitPurgeExecution(t, executor.started, original.Turn.ID)
	supplement := callMainInput(t, server, conversation, "input-supplement")
	awaitPurgeExecution(t, executor.inputStarted, supplement.MainInput.ID)
	project = archivePurgeFixture(t, store, project)
	store.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	done := startPurgeExecution(t.Context(), store, purgeRequest(project))
	awaitPurgeExecution(t, executor.inputCanceled, supplement.MainInput.ID)
	requirePurgeProjectRetained(t, store, project.ID, done)
	server.mu.Lock()
	workerStillExiting := server.inputWorkers[supplement.MainInput.ID]
	server.mu.Unlock()
	if !workerStillExiting {
		t.Fatal("test did not retain an independently exiting input worker")
	}
	executor.unblock()
	requirePurgeExecutionFinished(t, done)
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.inputWorkers[supplement.MainInput.ID] || server.inputWorkerCancels[supplement.MainInput.ID] != nil {
		t.Fatal("purged main input worker survived cleanup")
	}
}

type purgeThreadBarrier struct {
	entered, canceled, release chan struct{}
	once                       sync.Once
}

func (b *purgeThreadBarrier) wait(ctx context.Context, thread api.Thread) (api.Thread, error) {
	close(b.entered)
	<-ctx.Done()
	close(b.canceled)
	<-b.release
	return thread, ctx.Err()
}

func (b *purgeThreadBarrier) unblock() { b.once.Do(func() { close(b.release) }) }

func preparePurgeThreadBarrier(t *testing.T, store *Store, kind string) (api.Project, api.Request, *purgeThreadBarrier) {
	t.Helper()
	project, parent, workspace := threadFixture(t, store)
	command := threadCreateRequest(project, parent, "thread-in-flight")
	if kind == "cleanup" {
		command = cleanupRequest(createThreadFixture(t, store, command), "cleanup-in-flight", true)
	}
	barrier := &purgeThreadBarrier{entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(barrier.unblock)
	if kind == "prepare" {
		workspace.prepare = barrier.wait
	} else {
		workspace.cleanup = func(ctx context.Context, th api.Thread, _ bool) (api.Thread, error) { return barrier.wait(ctx, th) }
	}
	return project, command, barrier
}

func TestProjectPurgeWaitsForThreadPreparationAndCleanupExit(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"prepare", "cleanup"} {
		t.Run(kind, func(t *testing.T) {
			store := openTest(t)
			project, command, barrier := preparePurgeThreadBarrier(t, store, kind)
			threadDone := make(chan error, 1)
			go func() { _, err := store.ThreadOperation(t.Context(), command); threadDone <- err }()
			select {
			case <-barrier.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("thread filesystem operation did not start")
			}
			project = archivePurgeFixture(t, store, project)
			removed := make(chan struct{})
			store.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { close(removed); return nil }})
			done := startPurgeExecution(t.Context(), store, purgeRequest(project))
			select {
			case <-barrier.canceled:
			case <-time.After(3 * time.Second):
				t.Fatal("purge did not cancel thread operation")
			}
			requirePurgeProjectRetained(t, store, project.ID, done)
			select {
			case <-removed:
				t.Fatal("files deleted before thread operation exited")
			default:
			}
			late := command
			late.IdempotencyKey = "late-thread-command"
			lateContext, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if _, err := store.ThreadOperation(lateContext, late); !errors.Is(err, ErrConflict) {
				t.Fatalf("new thread mutation entered purge: %v", err)
			}
			barrier.unblock()
			if err := <-threadDone; err == nil {
				t.Fatal("canceled thread filesystem operation succeeded")
			}
			requirePurgeExecutionFinished(t, done)
		})
	}
}
