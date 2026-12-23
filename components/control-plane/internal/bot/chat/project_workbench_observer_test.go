package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workbench"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

type workbenchObserverSource struct {
	*chattest.MemoryRepository
	projects map[string]api.Project
	snapshot func(context.Context, api.Request) (json.RawMessage, error)
}

func (s *workbenchObserverSource) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	project, ok := s.projects[request.ProjectID]
	if !ok || user != project.UserID || request.WorkspaceID != project.WorkspaceID {
		return nil, workspaceagent.ErrForbidden
	}
	switch request.Operation {
	case "project.get":
		return json.Marshal(project)
	case "project.thread.snapshot":
		return s.snapshot(ctx, request)
	default:
		return nil, workspaceagent.ErrInvalid
	}
}

type observedWorkbenchReads struct {
	*workspaceagent.PostgresRepository
	calls atomic.Int32
}

func (r *observedWorkbenchReads) ReadWorkbench(ctx context.Context, target workspaceagent.WorkbenchTarget, after uint64, limit int) (workspaceagent.WorkbenchRecord, api.ProjectWorkbenchEvents, error) {
	r.calls.Add(1)
	return r.PostgresRepository.ReadWorkbench(ctx, target, after, limit)
}

func TestProjectWorkbenchObserverIsolatesFailedAndSlowProjectsAndReleasesOnShutdown(t *testing.T) {
	r, pool, _, _ := newPostgresFixture(t, "workbench-observer-isolation")
	slowStarted := make(chan struct{}, 1)
	sourceFailure := errors.New("project source unavailable")
	app, targets := newWorkbenchObserverFixture(t, r, func(ctx context.Context, request api.Request) (json.RawMessage, error) {
		switch request.ProjectID {
		case "slow":
			select {
			case slowStarted <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return nil, ctx.Err()
		case "failed":
			return nil, sourceFailure
		default:
			return json.Marshal(api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, ParentConversationID: request.ConversationID, ObservedAt: time.Now().UTC()})
		}
	}, "slow", "failed", "healthy")
	seedWorkbenchClaim(t, r, pool, targets["failed"])
	reads := &observedWorkbenchReads{PostgresRepository: r}
	*app.DispatchesPtrForTest() = reads
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	completed := make(chan error, 8)
	go func() {
		defer close(done)
		workbench.RunObserver(ctx, func(attempt context.Context) (bool, error) {
			worked, err := app.ObserveProjectWorkbench(attempt)
			if worked {
				select {
				case completed <- err:
				case <-attempt.Done():
				}
			}
			return worked, err
		}, app.SupportsProjectWorkbenchClaims())
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("observer did not stop during test cleanup")
		}
	}()
	select {
	case <-slowStarted:
	case <-ctx.Done():
		t.Fatal("slow target did not reach its independent source call")
	}
	var failure, success bool
	for !failure || !success {
		select {
		case err := <-completed:
			switch {
			case err == nil:
				success = true
			case errors.Is(err, sourceFailure):
				failure = true
			default:
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatalf("targets stalled behind slow source: success=%t, failure=%t", success, failure)
		}
	}
	healthy, _ := readBatchedWorkbench(t, r, targets["healthy"], 0)
	failed, _ := readBatchedWorkbench(t, r, targets["failed"], 0)
	if healthy.Snapshot.Watermark != 1 || healthy.Snapshot.Stale || !failed.Snapshot.Stale || failed.Snapshot.StaleReason != "source_unavailable" {
		t.Fatalf("background snapshots: healthy=%+v, failed=%+v", healthy.Snapshot, failed.Snapshot)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("observer did not join its slots on shutdown")
	}
	if got := reads.calls.Load(); got != 0 {
		t.Fatalf("observer performed %d projection reads after receiving claimed records", got)
	}
	assertNoActiveWorkbenchClaims(t, pool)
}

func TestProjectWorkbenchObserverReleasesClaimAfterDeadline(t *testing.T) {
	r, pool, _, _ := newPostgresFixture(t, "workbench-observer-deadline")
	called := false
	app, _ := newWorkbenchObserverFixture(t, r, func(ctx context.Context, _ api.Request) (json.RawMessage, error) {
		called = true
		<-ctx.Done()
		return nil, ctx.Err()
	}, "timed-out")
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if worked, err := app.ObserveProjectWorkbench(ctx); !worked || !called || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("observed deadline: worked=%v, called=%v, error=%v", worked, called, err)
	}
	assertNoActiveWorkbenchClaims(t, pool)
}

func TestProjectWorkbenchObserverReleasesCorruptTargetAndSkipsStoppedSandbox(t *testing.T) {
	r, pool, _, _ := newPostgresFixture(t, "workbench-observer-skip")
	called := false
	app, targets := newWorkbenchObserverFixture(t, r, func(context.Context, api.Request) (json.RawMessage, error) {
		called = true
		return nil, errors.New("stopped sandbox source must not be called")
	}, "stopped")
	seedWorkbenchClaim(t, r, pool, targets["stopped"])
	coordinator := &wakeStubCoordinator{}
	coordinator.setColdStopped()
	*app.SandboxCoordinatorPtrForTest() = coordinator
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspace_agent_project_workbenches(id,target,refreshed_at) VALUES('corrupt','{"ID":"wrong-id"}','epoch')`); err != nil {
		t.Fatal(err)
	}
	if worked, err := app.ObserveProjectWorkbench(t.Context()); !worked || !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("corrupt target: worked=%v, error=%v", worked, err)
	}
	assertNoActiveWorkbenchClaims(t, pool)
	if worked, err := app.ObserveProjectWorkbench(t.Context()); !worked || err != nil {
		t.Fatalf("stopped sandbox: worked=%v, error=%v", worked, err)
	}
	record, _ := readBatchedWorkbench(t, r, targets["stopped"], 0)
	if called || coordinator.ensureCalls != 0 || record.Snapshot.Stale || record.Version != 1 {
		t.Fatalf("stopped workbench was touched: called=%t, wakes=%d, projection=%+v", called, coordinator.ensureCalls, record)
	}
	assertNoActiveWorkbenchClaims(t, pool)
}

func newWorkbenchObserverFixture(t *testing.T, r *workspaceagent.PostgresRepository, snapshot func(context.Context, api.Request) (json.RawMessage, error), projects ...string) (*workspaceagent.Application, map[string]workspaceagent.WorkbenchTarget) {
	t.Helper()
	f := newThreadToolFixture(t)
	source := &workbenchObserverSource{MemoryRepository: f.repo.MemoryRepository, projects: map[string]api.Project{}, snapshot: snapshot}
	turns, err := workspaceagent.New(source)
	if err != nil {
		t.Fatal(err)
	}
	*f.app.TurnsPtrForTest() = turns
	if err = f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	main, err := source.GetConversationBinding(t.Context(), f.principal.SubjectID, f.repo.project.MainConversationID)
	if err != nil {
		t.Fatal(err)
	}
	targets := map[string]workspaceagent.WorkbenchTarget{}
	for _, id := range projects {
		project := f.repo.project
		project.ID = id
		project.MainConversationID = id + "-main"
		source.projects[id] = project
		parent := main
		parent.ID, parent.ProjectID = project.MainConversationID, id
		if _, err = source.PrepareConversation(t.Context(), parent); err != nil {
			t.Fatal(err)
		}
		q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: project.WorkspaceID, ProjectID: id, ParentConversationID: parent.ID}
		_, _, target, err := f.app.WorkbenchAccessForTest(t.Context(), f.principal, q)
		if err != nil {
			t.Fatal(err)
		}
		registerClaimTarget(t, r, target)
		targets[id] = target
	}
	return f.app, targets
}

func assertNoActiveWorkbenchClaims(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_project_workbenches WHERE refreshed_at>clock_timestamp()`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("active workbench claims=%d, %v", count, err)
	}
}
