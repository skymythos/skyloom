package agentconversation

import (
	"context"
	"reflect"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRunnerDispatchOutageDoesNotAcknowledgeOrChangeJournal(t *testing.T) {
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
	record := fixture.record(t, "outage-existing")
	if _, err := fixture.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, generation: 7, executor: &dispatchTestExecutor{started: make(chan native.RunRequest, 1)}}
	local, err := store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = server.stepLocalDispatch(t.Context(), &local); err != nil {
		t.Fatal(err)
	}
	if err = store.saveLocalDispatch(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	prepared := claimPreparationRPC(t, server, fixture)
	before := mustDispatchRecordByWork(t, fixture, record.Operation.WorkItemID)
	var turnCount int
	if err = store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM turns`).Scan(&turnCount); err != nil {
		t.Fatal(err)
	}

	newRecord := fixture.record(t, "outage-new")
	decision := &api.ProjectDispatchDecision{WorkspaceID: authority.WorkspaceID, ProjectID: authority.ProjectID, ParentConversationID: authority.ParentConversationID, WorkItemID: record.Operation.WorkItemID, OperationRevision: 1, ExpectedRevision: before.Operation.Revision, RequestSHA256: before.Operation.RequestSHA256, Decision: "approve", RequestID: "outage-command"}
	commands := []struct {
		operation string
		command   api.ProjectDispatchCommand
	}{
		{api.DispatchActivate, api.ProjectDispatchCommand{}},
		{api.DispatchCreate, api.ProjectDispatchCommand{Record: &newRecord}},
		{api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: record.Operation.WorkItemID, OperationRevision: 1}},
		{api.DispatchList, api.ProjectDispatchCommand{}},
		{api.DispatchClaim, api.ProjectDispatchCommand{}},
		{api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &api.ProjectDispatchPrepared{Claim: prepared.Claim, Disposition: "allow"}}},
		{api.DispatchDecide, api.ProjectDispatchCommand{Decision: decision}},
		{api.DispatchCancel, api.ProjectDispatchCommand{Decision: decision}},
		{api.DispatchSources, api.ProjectDispatchCommand{}},
		{api.DispatchStopSource, api.ProjectDispatchCommand{SourceTurnID: source.ID}},
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	assertDispatchOutage(t, fixture, cancelled, commands)
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	assertDispatchOutage(t, fixture, t.Context(), commands)

	removeSQLiteProjection(t, root)
	fixture.store = openJournalStore(t, root)
	after := mustDispatchRecordByWork(t, fixture, record.Operation.WorkItemID)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("journal changed after outage: before=%+v after=%+v", before, after)
	}
	result, err := fixture.call(t.Context(), api.DispatchList, api.ProjectDispatchCommand{})
	if err != nil || len(result.([]api.ProjectDispatchRecord)) != 1 {
		t.Fatalf("unexpected dispatches after rebuild: %+v %v", result, err)
	}
	var afterTurns int
	if err = fixture.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM turns`).Scan(&afterTurns); err != nil || afterTurns != turnCount {
		t.Fatalf("turns changed: before=%d after=%d err=%v", turnCount, afterTurns, err)
	}
}

func assertDispatchOutage(t *testing.T, fixture dispatchRunnerFixture, ctx context.Context, commands []struct {
	operation string
	command   api.ProjectDispatchCommand
}) {
	t.Helper()
	for _, item := range commands {
		value, err := fixture.call(ctx, item.operation, item.command)
		if err == nil {
			t.Errorf("%s acknowledged during outage: %+v", item.operation, value)
		}
	}
}
