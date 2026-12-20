package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type concurrentWorkbenchSource struct {
	*threadToolRepository
	mu sync.Mutex
}

func (s *concurrentWorkbenchSource) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.threadToolRepository.CallProject(ctx, user, request)
}

func testWorkbenchTarget(workspace, user string) workspaceagent.WorkbenchTarget {
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: workspace, ProjectID: "project", ParentConversationID: "main"}
	return workspaceagent.MakeWorkbenchTarget(user, "org", q, "machine", 1, environment.RuntimeConstraint{})
}

func TestProjectWorkbenchPostgresJournalAndScopeReset(t *testing.T) {
	r, _, workspace, user := newPostgresFixture(t, "workbench-journal")
	target := testWorkbenchTarget(workspace, user)
	if err := r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _, err := r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	source := api.ProjectSourceEvent{SchemaVersion: 1, WorkspaceID: workspace, ProjectID: "project", ParentConversationID: "main", EventID: "created:1", Type: "thread.created", ThreadID: "thread", OccurredAt: now}
	snapshot := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, SourceCursor: 1, ObservedAt: now}
	first, err := r.CommitWorkbenchForTest(t.Context(), old, snapshot, []api.ProjectSourceEvent{source, source}, 0)
	if err != nil || first.Watermark != 2 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	if _, err = r.CommitWorkbenchForTest(t.Context(), old, snapshot, nil, 0); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("stale version=%v", err)
	}
	old, events, err := r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil || len(events.Events) != 2 || events.Events[0].Type != "thread.created" || events.Events[1].Type != "projection.updated" || events.Events[1].Snapshot == nil {
		t.Fatalf("events=%+v err=%v", events, err)
	}
	snapshot.Capacity = api.ProjectCapacity{Known: true, Busy: 1}
	second, err := r.CommitWorkbenchForTest(t.Context(), old, snapshot, []api.ProjectSourceEvent{source}, 0)
	if err != nil || second.Watermark != first.Watermark {
		t.Fatalf("poll duplicated events=%+v err=%v", second, err)
	}
	_, telemetry, err := r.ReadWorkbenchForTest(t.Context(), target, second.Watermark, 10)
	if err != nil || len(telemetry.Events) != 0 || telemetry.Snapshot == nil || telemetry.Snapshot.Capacity.Busy != 1 || telemetry.NextCursor != second.Watermark {
		t.Fatalf("telemetry without business event=%+v err=%v", telemetry, err)
	}

	target.Scope.RuntimeGeneration = 2
	target.Scope.Key = workspaceagent.DispatchHashForTest([]any{target.ID, uint64(2)})
	if err = r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _, err = r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Scope = target.Scope
	snapshot.SourceCursor = 0
	third, err := r.CommitWorkbenchForTest(t.Context(), old, snapshot, nil, 0)
	if err != nil || third.Watermark != 3 {
		t.Fatalf("scope commit=%+v err=%v", third, err)
	}
	_, events, err = r.ReadWorkbenchForTest(t.Context(), target, first.Watermark, 10)
	if err != nil || !events.ResetRequired {
		t.Fatalf("old scope cursor=%+v err=%v", events, err)
	}
}

func TestProjectWorkbenchPostgresDispatchSourceScopeAndRevision(t *testing.T) {
	r, _, workspace, user := newPostgresFixture(t, "workbench-dispatch")
	target := testWorkbenchTarget(workspace, user)
	record := dispatchTestRecord("workbench-operation")
	record.Operation.WorkspaceID = workspace
	record.Operation.UserID = user
	if _, err := r.CreateDispatch(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	events, cursor, err := r.WorkbenchDispatchEventsForTest(t.Context(), target, 0)
	if err != nil || len(events) != 1 || cursor == 0 || events[0].Type != "dispatch.pending_capacity" {
		t.Fatalf("created events=%+v cursor=%d err=%v", events, cursor, err)
	}
	if _, err = r.ClaimDispatch(t.Context(), time.Now().UTC(), time.Minute); err != nil {
		t.Fatal(err)
	}
	events, next, err := r.WorkbenchDispatchEventsForTest(t.Context(), target, cursor)
	if err != nil || len(events) != 0 || next != cursor {
		t.Fatalf("lease emitted event=%+v cursor=%d err=%v", events, next, err)
	}
	other := target
	other.Scope.ParentConversationID = "other-main"
	events, _, err = r.WorkbenchDispatchEventsForTest(t.Context(), other, 0)
	if err != nil || len(events) != 0 {
		t.Fatalf("cross-scope=%+v err=%v", events, err)
	}
}

func TestProjectWorkbenchPostgresRetentionRequiresReset(t *testing.T) {
	r, _, workspace, user := newPostgresFixture(t, "workbench-retention")
	target := testWorkbenchTarget(workspace, user)
	if err := r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _, err := r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sources := make([]api.ProjectSourceEvent, 1025)
	for i := range sources {
		sources[i] = api.ProjectSourceEvent{SchemaVersion: 1, WorkspaceID: workspace, ProjectID: "project", EventID: fmt.Sprintf("event:%d", i), Type: "thread.updated", OccurredAt: now}
	}
	snapshot := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, SourceCursor: 1025, ObservedAt: now}
	committed, err := r.CommitWorkbenchForTest(t.Context(), old, snapshot, sources, 0)
	if err != nil || committed.Watermark != 1026 {
		t.Fatalf("commit=%+v err=%v", committed, err)
	}
	_, expired, err := r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil || !expired.ResetRequired || len(expired.Events) != 0 {
		t.Fatalf("expired=%+v err=%v", expired, err)
	}
	_, current, err := r.ReadWorkbenchForTest(t.Context(), target, committed.Watermark-1, 10)
	if err != nil || current.ResetRequired || len(current.Events) != 1 || current.Events[0].ProjectSequence != committed.Watermark {
		t.Fatalf("current=%+v err=%v", current, err)
	}
}

func TestProjectWorkbenchConcurrentObserversKeepValidCursor(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "workbench-cas")
	f := newThreadToolFixture(t)
	source := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: "main", ObservedAt: time.Now().UTC(), Threads: []api.Thread{f.repo.thread}}
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(source)
	f.repo.response["project.thread.events"], _ = json.Marshal(api.ProjectSourceEvents{SchemaVersion: 1})
	service, err := workspaceagent.New(&concurrentWorkbenchSource{threadToolRepository: f.repo})
	if err != nil {
		t.Fatal(err)
	}
	(*f.app.TurnsPtrForTest()) = service
	if err = f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: source.WorkspaceID, ProjectID: source.ProjectID, ParentConversationID: source.ParentConversationID}
	initial, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if err != nil || initial.Watermark == 0 {
		t.Fatalf("initial=%+v err=%v", initial, err)
	}
	var wg sync.WaitGroup
	deadline := time.Now().Add(2 * time.Second)
	for range 6 {
		wg.Go(func() {
			cursor := initial.Watermark
			for time.Now().Before(deadline) {
				request := q
				request.AfterCursor = cursor
				page, callErr := f.app.GetProjectWorkbenchEvents(t.Context(), f.principal, request)
				if callErr != nil || page.ResetRequired || page.Watermark < cursor {
					t.Errorf("valid cursor reset: cursor=%d page=%+v err=%v", cursor, page, callErr)
					return
				}
				cursor = page.NextCursor
			}
		})
	}
	wg.Wait()
}

func TestProjectWorkbenchAcceptedAtBoundsPreAcceptanceQueue(t *testing.T) {
	r, _, workspace, user := newPostgresFixture(t, "workbench-accepted-clock")
	target := testWorkbenchTarget(workspace, user)
	record := dispatchTestRecord("accepted-clock")
	record.Operation.WorkspaceID, record.Operation.UserID = workspace, user
	start := time.Now().UTC().Add(-10 * time.Second)
	record.Operation.CreatedAt, record.Operation.UpdatedAt = start, start
	created, err := r.CreateDispatch(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	created.Operation.Phase = "admission_unknown"
	unknown, err := r.SaveDispatch(t.Context(), created, created.Operation.Revision, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	actual := start.Add(5 * time.Second)
	unknown.Operation.Phase, unknown.Operation.TurnID = "accepted", "runner-turn"
	unknown.AcceptedAt = actual
	if _, err = r.SaveDispatch(t.Context(), unknown, unknown.Operation.Revision, 0, true); err != nil {
		t.Fatal(err)
	}
	events, err := r.WorkbenchCycleEventsForTest(t.Context(), target)
	if err != nil || len(events) != 3 || !events[2].Source.OccurredAt.Equal(actual) {
		t.Fatalf("Runner accepted timestamp not journaled: events=%+v err=%v", events, err)
	}
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Dispatches: r})
	analytics := api.ProjectAnalytics{ObservedAt: time.Now().UTC()}
	if err = a.MergeWorkbenchDispatchCyclesForTest(t.Context(), target, &analytics); err != nil {
		t.Fatal(err)
	}
	if analytics.Cycle.Queued.Milliseconds != 5*time.Second.Milliseconds() || len(analytics.Cycle.Queued.OpenSince) != 0 {
		t.Fatalf("preacceptance overlap: %+v", analytics.Cycle.Queued)
	}
	legacy := dispatchTestRecord("legacy-clock")
	legacy.Operation.WorkspaceID, legacy.Operation.UserID, legacy.Operation.WorkItemID = workspace, user, "legacy-work"
	old, err := r.CreateDispatch(t.Context(), legacy)
	if err != nil {
		t.Fatal(err)
	}
	old.Operation.Phase, old.Operation.TurnID = "accepted", "old-runner-turn"
	if _, err = r.SaveDispatch(t.Context(), old, old.Operation.Revision, 0, true); err != nil {
		t.Fatal(err)
	}
	analytics = api.ProjectAnalytics{ObservedAt: time.Now().UTC()}
	if err = a.MergeWorkbenchDispatchCyclesForTest(t.Context(), target, &analytics); err != nil {
		t.Fatal(err)
	}
	if analytics.Cycle.Queued.Milliseconds != 5*time.Second.Milliseconds() || analytics.Cycle.Queued.UnknownIntervals != 1 || analytics.Cycle.Queued.Status != "partial" {
		t.Fatalf("legacy admission invented measured duration: %+v", analytics.Cycle.Queued)
	}
}

func TestProjectWorkbenchPostgresRejectsCorruptJournalAndProjection(t *testing.T) {
	r, pool, workspace, user := newPostgresFixture(t, "workbench-corrupt")
	target := testWorkbenchTarget(workspace, user)
	if err := r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _, err := r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, ObservedAt: time.Now().UTC()}
	bad := api.ProjectSourceEvent{SchemaVersion: 2, EventID: "future", Type: "thread.updated"}
	if _, err = r.CommitWorkbenchForTest(t.Context(), old, snapshot, []api.ProjectSourceEvent{bad}, 0); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("accepted unknown source schema: %v", err)
	}
	first, err := r.CommitWorkbenchForTest(t.Context(), old, snapshot, nil, 0)
	if err != nil || first.Watermark != 1 {
		t.Fatalf("rollback after malformed source: first=%+v err=%v", first, err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_agent_project_workbench_events(scope_id,sequence,cause,document) VALUES($1,2,'bad', '{"type":1}'::jsonb)`, target.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.ReadWorkbenchForTest(t.Context(), target, 1, 10); err == nil {
		t.Fatal("malformed journal event was accepted")
	}
	if _, err = pool.Exec(t.Context(), `DELETE FROM workspace_agent_project_workbench_events WHERE scope_id=$1 AND sequence=2`, target.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_agent_project_workbenches SET snapshot=jsonb_set(snapshot,'{sourceCursor}','5'::jsonb) WHERE id=$1`, target.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.ReadWorkbenchForTest(t.Context(), target, 0, 10); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("source cursor drift accepted: %v", err)
	}
}

func TestProjectWorkbenchDispatchSourceUsesExactScopeTuple(t *testing.T) {
	r, pool, workspace, user := newPostgresFixture(t, "workbench-exact-scope")
	target := testWorkbenchTarget(workspace, user)
	// 旧分隔符串联会把这两个五元组混为同一个值。
	other := target
	target.OrganizationID, target.UserID = "org\x1fuser", "tenant"
	other.OrganizationID, other.UserID = "org", "user\x1ftenant"
	for i, scope := range [][]string{
		{target.OrganizationID, target.UserID, workspace, "project", "main"},
		{other.OrganizationID, other.UserID, workspace, "project", "main"},
	} {
		key, _ := json.Marshal(scope)
		event, _ := json.Marshal(api.ProjectSourceEvent{SchemaVersion: 1, EventID: fmt.Sprintf("scope-%d", i), Type: "dispatch.pending_capacity"})
		if _, err := pool.Exec(t.Context(), `INSERT INTO workspace_agent_project_dispatch_events(scope,operation_id,revision,document) VALUES($1::jsonb,$2,1,$3::jsonb)`, string(key), fmt.Sprintf("scope-%d", i), string(event)); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := r.WorkbenchDispatchEventsForTest(t.Context(), target, 0)
	if err != nil || len(got) != 1 || got[0].EventID != "scope-0" {
		t.Fatalf("tuple collision leaked event=%+v err=%v", got, err)
	}
}
