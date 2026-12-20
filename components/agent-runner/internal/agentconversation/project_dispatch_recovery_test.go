package agentconversation

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRunnerDispatchJournalRebuildPreservesAuthorityAndIntent(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	store := openJournalStore(t, root)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	authority := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: parent.WorkspaceID, ProjectID: project.ID, ParentConversationID: parent.ID, Epoch: 1}
	fixture := dispatchRunnerFixture{store, authority, parent, source}
	if _, err := fixture.call(t.Context(), api.DispatchActivate, api.ProjectDispatchCommand{}); err != nil {
		t.Fatal(err)
	}
	record := fixture.record(t, "recover")
	if _, err := fixture.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	reopened := openJournalStore(t, root)
	fixture.store = reopened
	out, err := fixture.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: "recover", OperationRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	got := out.(api.ProjectDispatchRecord)
	if got.Operation.ID != record.Operation.ID || got.InputSHA256 != record.InputSHA256 || got.Authority != authority {
		t.Fatalf("recovered record: %+v", got)
	}
}

func TestRunnerDispatchRejectsUnrecognizedTargetFields(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "target")
	record.Target = json.RawMessage(`{"OwnerID":"owner","APIKey":"do-not-store"}`)
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown target field: %v", err)
	}
	var count int
	if err := f.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM project_dispatch_records WHERE work='target'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid intent persisted: %d %v", count, err)
	}
}

func TestRunnerDispatchRecoveredInterruptedPredecessorRemainsUnsettled(t *testing.T) {
	t.Parallel()
	store, thread := continuationFixture(t, false)
	input := managedThreadAcceptance(t, store, thread, "recovery")
	accepted, _, err := store.Accept(t.Context(), input, "recovery-start")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	parent, err := store.Binding(t.Context(), thread.WorkspaceID, thread.ParentConversationID)
	if err != nil {
		t.Fatal(err)
	}
	authority := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, ParentConversationID: thread.ParentConversationID, Epoch: 1}
	if _, err = store.ProjectDispatch(t.Context(), api.Request{Operation: api.DispatchActivate, WorkspaceID: authority.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: authority})}); err != nil {
		t.Fatal(err)
	}
	fixture := dispatchRunnerFixture{store, authority, parent, api.Turn{ID: input.ThreadSourceTurnID}}
	previous := fixture.record(t, thread.WorkItemID)
	previous.Operation.ThreadID = thread.ID
	previous.Operation.TurnID = accepted.Turn.ID
	previous.Operation.ExecutionGeneration = thread.ExecutionGeneration
	previous.Operation.Phase = "accepted"
	previous.Operation.Revision = 1
	next := fixture.record(t, thread.WorkItemID)
	next.Operation.ID = "next-operation"
	next.Operation.OperationRevision = 2
	next.Operation.ThreadID = thread.ID
	next.Operation.Phase = "pending_capacity"
	for _, value := range []api.ProjectDispatchRecord{previous, next} {
		if _, err = store.db.ExecContext(t.Context(), `INSERT INTO project_dispatch_records(id,workspace,project,parent,work,operation_revision,document) VALUES(?,?,?,?,?,?,?)`, value.Operation.ID, authority.WorkspaceID, authority.ProjectID, authority.ParentConversationID, value.Operation.WorkItemID, value.Operation.OperationRevision, encode(value)); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, generation: 7}
	if err = server.settleLocalDispatch(t.Context(), &previous); err != nil {
		t.Fatal(err)
	}
	if previous.Operation.Phase != "accepted" || previous.Operation.FailureCode != "execution_stop_unknown" {
		t.Fatalf("interrupted execution incorrectly settled: %+v", previous.Operation)
	}
	ready, err := server.checkDispatchReady(t.Context(), next)
	if err != nil {
		t.Fatal(err)
	}
	if ready {
		t.Fatal("later revision admitted despite unknown predecessor side effects")
	}
}

func TestRunnerDispatchSourceEventsFollowVisiblePhase(t *testing.T) {
	t.Parallel()
	fixture := newDispatchRunnerFixture(t)
	record := fixture.record(t, "events")
	if _, err := fixture.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	req := api.Request{WorkspaceID: fixture.authority.WorkspaceID, ProjectID: fixture.authority.ProjectID, ConversationID: fixture.authority.ParentConversationID, Limit: 100}
	events, err := fixture.store.projectSourceEvents(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, event := range events.Events {
		if event.WorkItemID == "events" && event.Type == "dispatch.pending_capacity" && event.DispatchID == record.Operation.ID && event.DispatchRevision == 1 && strings.Contains(event.EventID, record.Operation.ID) {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing phase event: %+v", events.Events)
	}
	snapshot, _, err := fixture.store.projectThreadSnapshotWithQueued(t.Context(), req)
	if err != nil || snapshot.DispatchAuthority == nil || *snapshot.DispatchAuthority != fixture.authority || len(snapshot.Dispatches) != 1 || len(snapshot.WorkItems) != 1 || snapshot.WorkItems[0].ID != "events" || snapshot.Dispatches[0].Phase != "pending_capacity" || snapshot.Watermark != events.Watermark {
		t.Fatalf("snapshot mismatch: %+v %v", snapshot, err)
	}
	before := events.Watermark
	tx, err := fixture.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err := dispatchRecord(t.Context(), tx, fixture.authority, "events", 1)
	if err != nil {
		t.Fatal(err)
	}
	current.Fence++
	current.LeaseUntil = time.Now().Add(time.Minute)
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	events, err = fixture.store.projectSourceEvents(t.Context(), req)
	if err != nil || events.Watermark != before {
		t.Fatalf("lease emitted event: %+v %v", events, err)
	}
	tx, err = fixture.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err = dispatchRecord(t.Context(), tx, fixture.authority, "events", 1)
	if err != nil {
		t.Fatal(err)
	}
	acceptedAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	current.AcceptedAt = acceptedAt
	current.Operation.Phase = "accepted"
	current.Operation.Revision++
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	events, err = fixture.store.projectSourceEvents(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, _, err = fixture.store.projectThreadSnapshotWithQueued(t.Context(), req)
	if err != nil || len(snapshot.Dispatches) != 1 || snapshot.Dispatches[0].Phase != "accepted" || snapshot.Watermark != events.Watermark {
		t.Fatalf("updated snapshot mismatch: %+v %v", snapshot, err)
	}
	event := events.Events[len(events.Events)-1]
	if event.Type != "dispatch.accepted" || event.DispatchID != record.Operation.ID || event.DispatchRevision != 2 || !event.OccurredAt.Equal(acceptedAt) || !strings.Contains(event.CausationID, record.Operation.ID) {
		t.Fatalf("accepted phase event: %+v", event)
	}
}

func TestRunnerDispatchDependencyUsesExactStoppedExecution(t *testing.T) {
	t.Parallel()

	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	th := createThreadFixture(t, store, threadCreateRequest(project, parent, "upstream"))
	th = bindThreadFixture(t, store, th, 1)
	th = completeThreadFixture(t, store, th, "done")
	authority := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: parent.WorkspaceID, ProjectID: project.ID, ParentConversationID: parent.ID, Epoch: 1}
	f := dispatchRunnerFixture{store, authority, parent, source}
	if _, err := f.call(t.Context(), api.DispatchActivate, api.ProjectDispatchCommand{}); err != nil {
		t.Fatal(err)
	}

	detail, err := f.store.Detail(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || len(detail.Turns) != 1 {
		t.Fatalf("turn detail: %+v %v", detail, err)
	}
	turn := detail.Turns[0]
	up := f.record(t, th.WorkItemID)
	up.Operation.ThreadID = th.ID
	up.Operation.TurnID = turn.ID
	up.Operation.ExecutionGeneration = th.ExecutionGeneration
	up.Operation.Phase = "settled"
	if _, err = f.store.db.ExecContext(t.Context(), `INSERT INTO project_dispatch_records(id,workspace,project,parent,work,operation_revision,document) VALUES(?,?,?,?,?,?,?)`, up.Operation.ID, f.authority.WorkspaceID, f.authority.ProjectID, f.authority.ParentConversationID, up.Operation.WorkItemID, up.Operation.OperationRevision, encode(up)); err != nil {
		t.Fatal(err)
	}
	downstream := f.record(t, "downstream")
	downstream.Operation.Dependencies = []api.WorkItemDependency{{WorkItemID: th.WorkItemID, OperationRevision: th.OperationRevision, RequirementsRevision: th.RequirementsRevision, Condition: "execution_succeeded"}}
	server := &Server{store: f.store, generation: 7}
	ready, err := server.checkDispatchReady(t.Context(), downstream)
	if err != nil || ready {
		t.Fatalf("unstopped upstream: %v %v", ready, err)
	}
	if err = f.store.recordTurnStopped(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	ready, err = server.checkDispatchReady(t.Context(), downstream)
	if err != nil || !ready {
		t.Fatalf("exact successful upstream: %v %v", ready, err)
	}
	th = bindThreadFixture(t, f.store, th, 2)
	ready, err = server.checkDispatchReady(t.Context(), downstream)
	if err != nil || ready {
		t.Fatalf("stale generation admitted: %v %v", ready, err)
	}
}
