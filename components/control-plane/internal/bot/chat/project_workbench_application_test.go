package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectWorkbenchApplicationObservationAndSourceRegression(t *testing.T) {
	r, pool, _, _ := newPostgresFixture(t, "workbench-app")
	f := newThreadToolFixture(t)
	if err := f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	project, _ := json.Marshal(f.repo.project)
	f.repo.response["project.main.bind"] = project
	_, err := f.app.ProjectOperation(t.Context(), f.principal, api.Request{Operation: "project.main.bind", WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ConversationID: "main"})
	if err != nil {
		t.Fatalf("register after bind: %v", err)
	}
	var registered int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_project_workbenches`).Scan(&registered); err != nil || registered != 1 {
		t.Fatalf("registered=%d err=%v", registered, err)
	}
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: "main"}
	now := time.Now().UTC()
	source := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, ObservedAt: now, Threads: []api.Thread{f.repo.thread}}
	setWorkbenchSource := func(value any) {
		t.Helper()
		f.repo.response["project.thread.snapshot"], _ = json.Marshal(value)
	}
	setWorkbenchSource(source)
	first, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if err != nil || first.Watermark != 1 || first.Stale {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	event := api.ProjectSourceEvent{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, Sequence: 1, EventID: "thread:1", Type: "thread.updated", ThreadID: f.repo.thread.ID, OccurredAt: now}
	f.repo.response["project.thread.events"], _ = json.Marshal(api.ProjectSourceEvents{SchemaVersion: 1, Events: []api.ProjectSourceEvent{event}, NextCursor: 1, Watermark: 1})
	source.Watermark = 1
	setWorkbenchSource(source)
	second, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if err != nil || second.SourceCursor != 1 || second.Watermark != 2 {
		t.Fatalf("source event=%+v err=%v", second, err)
	}
	q.AfterCursor = first.Watermark
	page, err := f.app.GetProjectWorkbenchEvents(t.Context(), f.principal, q)
	if err != nil || page.ResetRequired || len(page.Events) != 1 || page.Events[0].Type != "thread.updated" || page.Snapshot == nil {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	source.Capacity.Busy = 1
	setWorkbenchSource(source)
	q.AfterCursor = second.Watermark
	page, err = f.app.GetProjectWorkbenchEvents(t.Context(), f.principal, q)
	if err != nil || len(page.Events) != 0 || page.Snapshot == nil || page.Snapshot.Capacity.Busy != 1 || page.Watermark != second.Watermark {
		t.Fatalf("empty telemetry page=%+v err=%v", page, err)
	}
	source.Watermark = 0
	setWorkbenchSource(source)
	stale, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if err != nil || !stale.Stale || stale.StaleReason != "source_unavailable" {
		t.Fatalf("regressed source=%+v err=%v", stale, err)
	}
	page, err = f.app.GetProjectWorkbenchEvents(t.Context(), f.principal, q)
	if err != nil || !page.ResetRequired {
		t.Fatalf("stale events=%+v err=%v", page, err)
	}
	_, err = f.app.GetProjectWorkbench(t.Context(), iam.Principal{SubjectID: "intruder", WorkspaceIDs: []string{q.WorkspaceID}}, q)
	if !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("cross-user workbench=%v", err)
	}
}

func TestProjectWorkbenchRunnerEventResetAndScopeValidation(t *testing.T) {
	f := newThreadToolFixture(t)
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: "main"}
	target := workspaceagent.MakeWorkbenchTarget(f.principal.SubjectID, "", q, "", 7, environment.RuntimeConstraint{})
	source := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, Watermark: 3, RetainedAfter: 2, ObservedAt: time.Now().UTC()}
	events, err := f.app.WorkbenchRunnerEventsForTest(t.Context(), f.principal, target, 1, source)
	if err != nil || len(events) != 1 || events[0].Type != "source.reset" {
		t.Fatalf("retention reset=%+v err=%v", events, err)
	}
	setPage := func(page api.ProjectSourceEvents) {
		t.Helper()
		f.repo.response["project.thread.events"], _ = json.Marshal(page)
	}
	setPage(api.ProjectSourceEvents{SchemaVersion: 2, NextCursor: 3})
	events, err = f.app.WorkbenchRunnerEventsForTest(t.Context(), f.principal, target, 2, source)
	if err != nil || len(events) != 1 || events[0].Type != "source.reset" {
		t.Fatalf("schema reset=%+v err=%v", events, err)
	}
	setPage(api.ProjectSourceEvents{SchemaVersion: 1, NextCursor: 2})
	if _, err = f.app.WorkbenchRunnerEventsForTest(t.Context(), f.principal, target, 2, source); !errors.Is(err, workspaceagent.ErrWorkbenchSourceRegression) {
		t.Fatalf("nonadvancing source cursor=%v", err)
	}
	setPage(api.ProjectSourceEvents{SchemaVersion: 1, NextCursor: 3, Events: []api.ProjectSourceEvent{{SchemaVersion: 1, WorkspaceID: "other", ProjectID: q.ProjectID, Sequence: 3, EventID: "foreign", Type: "thread.updated"}}})
	if _, err = f.app.WorkbenchRunnerEventsForTest(t.Context(), f.principal, target, 2, source); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("cross-workspace event=%v", err)
	}
	setPage(api.ProjectSourceEvents{SchemaVersion: 1, ResetRequired: true, NextCursor: 3})
	events, err = f.app.WorkbenchRunnerEventsForTest(t.Context(), f.principal, target, 2, source)
	if err != nil || len(events) != 1 || events[0].Type != "source.reset" {
		t.Fatalf("Runner reset=%+v err=%v", events, err)
	}
	setPage(api.ProjectSourceEvents{SchemaVersion: 1, NextCursor: 3, Events: []api.ProjectSourceEvent{{SchemaVersion: 2, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, EventID: "future"}}})
	events, err = f.app.WorkbenchRunnerEventsForTest(t.Context(), f.principal, target, 2, source)
	if err != nil || len(events) != 1 || events[0].Type != "source.reset" {
		t.Fatalf("future event schema=%+v err=%v", events, err)
	}
	setPage(api.ProjectSourceEvents{SchemaVersion: 1, NextCursor: 3, Events: []api.ProjectSourceEvent{
		{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: "other-main", Sequence: 3, EventID: "other-main"},
		{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, Sequence: 4, EventID: "after-watermark"},
		{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, Sequence: 3, EventID: "current"},
	}})
	events, err = f.app.WorkbenchRunnerEventsForTest(t.Context(), f.principal, target, 2, source)
	if err != nil || len(events) != 1 || events[0].EventID != "current" {
		t.Fatalf("watermark and parent filter=%+v err=%v", events, err)
	}
	f.repo.response["project.thread.events"] = json.RawMessage(`{invalid`)
	if _, err = f.app.WorkbenchRunnerEventsForTest(t.Context(), f.principal, target, 2, source); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("malformed Runner event page=%v", err)
	}
}
