package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

type dispatchCancelExitExecutor struct {
	started   chan native.RunRequest
	canceled  chan time.Time
	release   chan struct{}
	exited    chan time.Time
	releaseFn func()
}

func newDispatchCancelExitExecutor() *dispatchCancelExitExecutor {
	e := &dispatchCancelExitExecutor{
		started:  make(chan native.RunRequest, 1),
		canceled: make(chan time.Time, 1),
		release:  make(chan struct{}),
		exited:   make(chan time.Time, 1),
	}
	var once sync.Once
	e.releaseFn = func() { once.Do(func() { close(e.release) }) }
	return e
}

func (e *dispatchCancelExitExecutor) Run(context.Context, native.RunRequest, func(native.Event) error) error {
	return errors.New("capacity admission required")
}

func (*dispatchCancelExitExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func (*dispatchCancelExitExecutor) ProjectCapacity(context.Context, string, []string, []string) api.ProjectCapacity {
	return api.ProjectCapacity{Known: true, Available: 1}
}

func (e *dispatchCancelExitExecutor) RunWithAdmission(ctx context.Context, _ native.RunRequest, admit func() (native.RunRequest, error), _ func(native.Event) error) error {
	request, err := admit()
	if err != nil {
		return err
	}
	e.started <- request
	<-ctx.Done()
	e.canceled <- time.Now().UTC()
	<-e.release
	e.exited <- time.Now().UTC()
	return ctx.Err()
}

func TestRunnerDispatchCancellationWaitsForNativeExit(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "cancel-running")
	executor := newDispatchCancelExitExecutor()
	server, thread, run := launchDispatchRun(t, f, record, executor)
	cancelDispatchRun(t, f, server, record)
	cancelAt := waitDispatchTime(t, executor.canceled, "dispatch cancellation")
	assertDispatchWaitsForExit(t, f, thread.ID, run.TurnID, record.Operation.WorkItemID)

	executor.releaseFn()
	exitAt := waitDispatchTime(t, executor.exited, "native exit")
	settledAt, settled := waitDispatchPhase(t, f, record.Operation.WorkItemID, "cancelled")
	if !settled {
		t.Fatal("dispatch did not settle as cancelled after native exit")
	}
	assertDispatchStopProof(t, f, thread.ID, run.TurnID, cancelAt, exitAt, settledAt)
}

func launchDispatchRun(t *testing.T, f dispatchRunnerFixture, record api.ProjectDispatchRecord, executor *dispatchCancelExitExecutor) (*Server, api.Thread, native.RunRequest) {
	t.Helper()
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.AppendNative(t.Context(), f.parent.WorkspaceID, f.parent.ID, f.source.ID, native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(t.Context(), f.store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		executor.releaseFn()
		server.Close()
	})
	threadPrep := waitDispatchPreparation(t, f, "thread")
	callDispatchRPC(t, server, api.DispatchPrepared, api.ProjectDispatchCommand{Authority: f.authority, Prepared: &api.ProjectDispatchPrepared{Claim: threadPrep.Claim, Disposition: "allow"}})
	admission := waitDispatchPreparation(t, f, "admission")
	thread, err := f.store.Thread(t.Context(), f.parent.WorkspaceID, admission.Record.Operation.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	input := threadAcceptance(t, f.store, thread, "cancel-running")
	input.ThreadSourceTurnID, input.ThreadWorkItemID = f.source.ID, admission.Record.Operation.WorkItemID
	input.ThreadOperationRevision, input.ProjectDispatch = admission.Record.Operation.OperationRevision, &admission.Claim
	run := native.RunRequest{WorkspaceID: f.parent.WorkspaceID, ConversationID: thread.ID, TurnID: input.Turn.ID, RuntimeID: thread.RuntimeID, RuntimeGeneration: 7, ActionMode: "automatic"}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	reply, err := server.Call(ctx, &api.Request{Operation: "accept", WorkspaceID: f.parent.WorkspaceID, IdempotencyKey: record.SubmitKey, Accept: &input, Native: &run})
	if err != nil || reply.Error != "" {
		t.Fatalf("server accept: %+v %v", reply, err)
	}
	select {
	case started := <-executor.started:
		if started.TurnID != run.TurnID {
			t.Fatalf("wrong turn started: %+v", started)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("native executor did not start")
	}
	return server, thread, run
}

func cancelDispatchRun(t *testing.T, f dispatchRunnerFixture, server *Server, record api.ProjectDispatchRecord) {
	t.Helper()
	current := mustDispatchRecordByWork(t, f, record.Operation.WorkItemID)
	decision := &api.ProjectDispatchDecision{
		WorkspaceID: f.authority.WorkspaceID, ProjectID: f.authority.ProjectID,
		ParentConversationID: f.authority.ParentConversationID, WorkItemID: record.Operation.WorkItemID,
		OperationRevision: record.Operation.OperationRevision, ExpectedRevision: current.Operation.Revision,
		RequestSHA256: record.Operation.RequestSHA256, RequestID: "cancel-running-once",
	}
	callDispatchRPC(t, server, api.DispatchCancel, api.ProjectDispatchCommand{Authority: f.authority, Decision: decision})
}

func waitDispatchTime(t *testing.T, events <-chan time.Time, description string) time.Time {
	t.Helper()
	select {
	case at := <-events:
		return at
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", description)
		return time.Time{}
	}
}

func assertDispatchWaitsForExit(t *testing.T, f dispatchRunnerFixture, threadID, turnID, work string) {
	t.Helper()
	detail, err := f.store.Detail(t.Context(), f.parent.WorkspaceID, threadID)
	if err != nil {
		t.Fatal(err)
	}
	turn := findTurn(t, detail.Turns, turnID)
	if turn.Status != "canceled" || turn.ExecutionStopped || turn.StoppedAt != nil {
		t.Fatalf("native stop was recorded before executor exit: %+v", turn)
	}
	record := mustDispatchRecordByWork(t, f, work)
	if record.Operation.Phase == "cancelled" {
		t.Fatal("dispatch settled while native execution was still blocked")
	}
}

func assertDispatchStopProof(t *testing.T, f dispatchRunnerFixture, threadID, turnID string, cancelAt, exitAt, settledAt time.Time) {
	t.Helper()
	detail, err := f.store.Detail(t.Context(), f.parent.WorkspaceID, threadID)
	if err != nil {
		t.Fatal(err)
	}
	turn := findTurn(t, detail.Turns, turnID)
	if !turn.ExecutionStopped || turn.StoppedAt == nil {
		t.Fatalf("missing native exit proof: %+v", turn)
	}
	if !cancelAt.Before(exitAt) || !exitAt.Before(*turn.StoppedAt) || !exitAt.Before(settledAt) {
		t.Fatalf("cancel/exit/settlement order: canceled=%s exited=%s stopped=%s settled=%s", cancelAt, exitAt, turn.StoppedAt, settledAt)
	}
}

func TestRunnerDispatchSourcesAndStopSourceAreScopedAndIdempotent(t *testing.T) {
	t.Parallel()
	fixture := newSourceStopFixture(t)
	assertDispatchSources(t, fixture)
	primaryAfterStop, siblingAfterStop := stopSourceInTest(t, fixture)
	assertDispatchStopReplay(t, fixture, primaryAfterStop, siblingAfterStop)
	assertStaleSourceClaimRejected(t, fixture)
}

type dispatchSourceStopFixture struct {
	dispatchRunnerFixture
	server           *Server
	primary          api.ProjectDispatchRecord
	sibling          api.ProjectDispatchRecord
	other            api.ProjectDispatchRecord
	claimPreparation api.ProjectDispatchPreparation
}

func newSourceStopFixture(t *testing.T) dispatchSourceStopFixture {
	t.Helper()
	f := newDispatchRunnerFixture(t)
	server := &Server{store: f.store, generation: 7}
	primary := f.record(t, "source-stop-primary")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &primary}); err != nil {
		t.Fatal(err)
	}
	if err := authorizeDispatchAdmissionFixture(t, f, primary); err != nil {
		t.Fatal(err)
	}
	claimPreparation := waitDispatchPreparation(t, f, "admission")
	secondSource := acceptSecondParentSource(t, f)
	sibling := f.record(t, "source-stop-sibling")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &sibling}); err != nil {
		t.Fatal(err)
	}
	other := f.record(t, "source-stop-other")
	other.SourceTurn = secondSource.ID
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &other}); err != nil {
		t.Fatal(err)
	}
	return dispatchSourceStopFixture{f, server, primary, sibling, other, claimPreparation}
}

func acceptSecondParentSource(t *testing.T, f dispatchRunnerFixture) api.Turn {
	t.Helper()
	input := fixture("parent-source-other")
	input.Conversation = f.parent
	input.CreateConversation = false
	input.Message.ConversationID = f.parent.ID
	input.Turn.ConversationID = f.parent.ID
	input.Turn.WorkspaceID = f.parent.WorkspaceID
	accepted, _, err := f.store.Accept(t.Context(), input, "parent-source-other-key")
	if err != nil {
		t.Fatal(err)
	}
	return accepted.Turn
}

func assertDispatchSources(t *testing.T, fixture dispatchSourceStopFixture) {
	t.Helper()
	var sources []string
	data := callDispatchRPC(t, fixture.server, api.DispatchSources, api.ProjectDispatchCommand{Authority: fixture.authority})
	if err := json.Unmarshal(data, &sources); err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 || !slices.Contains(sources, fixture.source.ID) || !slices.Contains(sources, fixture.other.SourceTurn) {
		t.Fatalf("dispatch sources were not distinct and scoped: %v", sources)
	}
}

func stopSourceInTest(t *testing.T, fixture dispatchSourceStopFixture) (api.ProjectDispatchRecord, api.ProjectDispatchRecord) {
	t.Helper()
	callDispatchRPC(t, fixture.server, api.DispatchStopSource, api.ProjectDispatchCommand{Authority: fixture.authority, SourceTurnID: fixture.source.ID})
	primary := mustDispatchRecordByWork(t, fixture.dispatchRunnerFixture, fixture.primary.Operation.WorkItemID)
	sibling := mustDispatchRecordByWork(t, fixture.dispatchRunnerFixture, fixture.sibling.Operation.WorkItemID)
	other := mustDispatchRecordByWork(t, fixture.dispatchRunnerFixture, fixture.other.Operation.WorkItemID)
	for _, stopped := range []api.ProjectDispatchRecord{primary, sibling} {
		if !stopped.Operation.CancelRequested || stopped.Operation.Phase != "cancel_requested" {
			t.Fatalf("source stop missed matching dispatch: %+v", stopped.Operation)
		}
	}
	if primary.SubmitKey != fixture.primary.SubmitKey || sibling.SubmitKey != fixture.sibling.SubmitKey {
		t.Fatalf("source stop changed stable submit keys: primary=%q sibling=%q", primary.SubmitKey, sibling.SubmitKey)
	}
	if other.Operation.CancelRequested || other.Operation.Phase != "pending_capacity" || other.SubmitKey != fixture.other.SubmitKey {
		t.Fatalf("source stop escaped its source scope: %+v", other)
	}
	return primary, sibling
}

func assertDispatchStopReplay(t *testing.T, fixture dispatchSourceStopFixture, primary, sibling api.ProjectDispatchRecord) {
	t.Helper()
	callDispatchRPC(t, fixture.server, api.DispatchStopSource, api.ProjectDispatchCommand{Authority: fixture.authority, SourceTurnID: fixture.source.ID})
	primaryReplay := mustDispatchRecordByWork(t, fixture.dispatchRunnerFixture, fixture.primary.Operation.WorkItemID)
	siblingReplay := mustDispatchRecordByWork(t, fixture.dispatchRunnerFixture, fixture.sibling.Operation.WorkItemID)
	if primaryReplay.Operation.Revision != primary.Operation.Revision || primaryReplay.Fence != primary.Fence || primaryReplay.SubmitKey != primary.SubmitKey || siblingReplay.Operation.Revision != sibling.Operation.Revision || siblingReplay.Fence != sibling.Fence || siblingReplay.SubmitKey != sibling.SubmitKey {
		t.Fatalf("source stop replay changed records: primary=%+v sibling=%+v", primaryReplay, siblingReplay)
	}
}

func assertStaleSourceClaimRejected(t *testing.T, fixture dispatchSourceStopFixture) {
	t.Helper()
	prep := fixture.claimPreparation
	thread, err := fixture.store.Thread(t.Context(), fixture.parent.WorkspaceID, prep.Record.Operation.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	input := threadAcceptance(t, fixture.store, thread, "stale-source-stop")
	input.ThreadSourceTurnID = fixture.source.ID
	input.ThreadWorkItemID = prep.Record.Operation.WorkItemID
	input.ThreadOperationRevision = prep.Record.Operation.OperationRevision
	input.ProjectDispatch = &prep.Claim
	if _, fresh, err := fixture.store.Accept(t.Context(), input, fixture.primary.SubmitKey); !errors.Is(err, ErrConflict) || fresh {
		t.Fatalf("stale admission claim accepted after source stop: fresh=%v err=%v", fresh, err)
	}
	var requests int
	if err = fixture.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM requests WHERE workspace=? AND key=?`, fixture.authority.WorkspaceID, fixture.primary.SubmitKey).Scan(&requests); err != nil || requests != 0 {
		t.Fatalf("stale submit key persisted %d requests: %v", requests, err)
	}
}

func authorizeDispatchAdmissionFixture(t *testing.T, f dispatchRunnerFixture, record api.ProjectDispatchRecord) error {
	t.Helper()
	tx, err := f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := dispatchRecord(t.Context(), tx, f.authority, record.Operation.WorkItemID, record.Operation.OperationRevision)
	if err != nil {
		return err
	}
	current.AuthorizedUntil = time.Now().UTC().Add(time.Minute)
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	current, err = f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		return err
	}
	server := &Server{store: f.store, generation: 7}
	thread, err := server.prepareLocalDispatchThread(t.Context(), current)
	if err != nil {
		return err
	}
	tx, err = f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	current, err = dispatchRecord(t.Context(), tx, f.authority, record.Operation.WorkItemID, record.Operation.OperationRevision)
	if err != nil {
		return err
	}
	current.PreparationKind = "admission"
	current.LeaseUntil = time.Time{}
	current.Operation.Phase = "submitting"
	current.Operation.ExecutionGeneration = thread.ExecutionGeneration
	current.AuthorizedUntil = time.Time{}
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		return err
	}
	return tx.Commit()
}

func callDispatchRPC(t *testing.T, server *Server, operation string, command api.ProjectDispatchCommand) json.RawMessage {
	t.Helper()
	value, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	reply, err := server.Call(ctx, &api.Request{Operation: operation, WorkspaceID: command.Authority.WorkspaceID, Value: value})
	if err != nil || reply.Error != "" {
		t.Fatalf("runner RPC %s: %+v %v", operation, reply, err)
	}
	return reply.Data
}

func dispatchRecordByWork(t *testing.T, f dispatchRunnerFixture, work string) (api.ProjectDispatchRecord, error) {
	t.Helper()
	value, err := f.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: work, OperationRevision: 1})
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	return value.(api.ProjectDispatchRecord), nil
}

func mustDispatchRecordByWork(t *testing.T, f dispatchRunnerFixture, work string) api.ProjectDispatchRecord {
	t.Helper()
	record, err := dispatchRecordByWork(t, f, work)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func waitDispatchPhase(t *testing.T, f dispatchRunnerFixture, work, phase string) (time.Time, bool) {
	t.Helper()
	var reachedAt time.Time
	var ok bool
	testConvPollUntil(t, 8*time.Second, 20*time.Millisecond, func() bool {
		record, err := dispatchRecordByWork(t, f, work)
		if err != nil {
			t.Fatal(err)
		}
		if record.Operation.Phase == phase {
			reachedAt = time.Now().UTC()
			ok = true
			return true
		}
		return false
	}, func() {})
	return reachedAt, ok
}

func findTurn(t *testing.T, turns []api.Turn, id string) api.Turn {
	t.Helper()
	for _, turn := range turns {
		if turn.ID == id {
			return turn
		}
	}
	t.Fatalf("turn %s missing", id)
	return api.Turn{}
}
