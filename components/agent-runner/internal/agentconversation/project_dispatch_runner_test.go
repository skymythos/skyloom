package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
	"google.golang.org/grpc/metadata"
)

type dispatchRunnerFixture struct {
	store     *Store
	authority api.ProjectDispatchAuthority
	parent    api.Conversation
	source    api.Turn
}

func newDispatchRunnerFixture(t *testing.T) dispatchRunnerFixture {
	t.Helper()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	authority := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: parent.WorkspaceID, ProjectID: project.ID, ParentConversationID: parent.ID, Epoch: 1}
	if _, err := store.ProjectDispatch(t.Context(), api.Request{Operation: api.DispatchActivate, WorkspaceID: parent.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: authority})}); err != nil {
		t.Fatal(err)
	}
	return dispatchRunnerFixture{store, authority, parent, source}
}
func (f dispatchRunnerFixture) record(t *testing.T, work string) api.ProjectDispatchRecord {
	t.Helper()
	a := f.authority
	input, err := projectdispatch.Normalize(api.ProjectDispatchRequest{WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID, ParentConversationID: a.ParentConversationID, WorkItemID: work, OperationRevision: 1, Objective: "实现任务", AcceptanceCriteria: []string{"通过验证"}, Repositories: []string{}, RuntimeID: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	id := projectdispatch.ID(a, input)
	return api.ProjectDispatchRecord{Authority: a, Input: input, InputSHA256: projectdispatch.InputDigest(input), SourceTurn: f.source.ID, EnvironmentGeneration: 7, SubmitKey: "dispatch-submit-" + id, Operation: api.ProjectDispatchOperation{ProjectDispatchRequest: input, ID: id, ThreadID: projectdispatch.ThreadID(a, work), UserID: a.UserID, OrganizationID: a.OrganizationID, RequestSHA256: projectdispatch.Hash(input), Phase: "pending_capacity"}}
}
func (f dispatchRunnerFixture) call(ctx context.Context, operation string, command api.ProjectDispatchCommand) (any, error) {
	command.Authority = f.authority
	return f.store.ProjectDispatch(ctx, api.Request{Operation: operation, WorkspaceID: f.authority.WorkspaceID, Value: encode(command)})
}
func TestRunnerDispatchCreateConcurrentAndSourceFence(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "work")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			_, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	result, err := f.call(t.Context(), api.DispatchList, api.ProjectDispatchCommand{})
	if err != nil || len(result.([]api.ProjectDispatchRecord)) != 1 {
		t.Fatalf("records: %+v %v", result, err)
	}
	bad := record
	bad.InputSHA256 = projectdispatch.Hash("other")
	if _, err = f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &bad}); err == nil {
		t.Fatal("conflicting input accepted")
	}
	foreign := f.authority
	foreign.Epoch++
	if _, err = f.store.ProjectDispatch(t.Context(), api.Request{Operation: api.DispatchActivate, WorkspaceID: foreign.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: foreign})}); !errors.Is(err, ErrConflict) {
		t.Fatalf("authority replacement: %v", err)
	}
	if err = f.store.AppendNative(t.Context(), f.parent.WorkspaceID, f.parent.ID, f.source.ID, native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	other := f.record(t, "late")
	if _, err = f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &other}); err != nil {
		t.Fatalf("trusted HTTP dispatch from completed source: %v", err)
	}
	delayed := f.record(t, "delayed")
	mcpCtx := context.WithValue(t.Context(), dispatchRunningSourceKey{}, true)
	if _, err = f.call(mcpCtx, api.DispatchCreate, api.ProjectDispatchCommand{Record: &delayed}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("late MCP commit allowed: %v", err)
	}
}

func TestRunnerDispatchPreparationFenceAndAdmission(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "work")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	tx, err := f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err := dispatchRecord(t.Context(), tx, f.authority, "work", 1)
	if err != nil {
		t.Fatal(err)
	}
	current.PreparationKind = "thread"
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	out, err := f.call(t.Context(), api.DispatchClaim, api.ProjectDispatchCommand{})
	if err != nil {
		t.Fatal(err)
	}
	claim := out.(api.ProjectDispatchPreparation).Claim
	stale := claim
	stale.Fence++
	if _, err = f.call(t.Context(), api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &api.ProjectDispatchPrepared{Claim: stale, Disposition: "allow"}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale fence: %v", err)
	}
	if _, err = f.call(t.Context(), api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &api.ProjectDispatchPrepared{Claim: claim, Disposition: "allow"}}); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: f.store, generation: 7}
	current, err = f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	th, err := server.prepareLocalDispatchThread(t.Context(), current)
	if err != nil {
		t.Fatal(err)
	}
	tx, err = f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err = dispatchRecord(t.Context(), tx, f.authority, "work", 1)
	if err != nil {
		t.Fatal(err)
	}
	current.PreparationKind = "admission"
	current.LeaseUntil = time.Time{}
	current.Operation.Phase = "submitting"
	current.Operation.ExecutionGeneration = th.ExecutionGeneration
	current.AuthorizedUntil = time.Time{}
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	out, err = f.call(t.Context(), api.DispatchClaim, api.ProjectDispatchCommand{})
	if err != nil {
		t.Fatal(err)
	}
	claim = out.(api.ProjectDispatchPreparation).Claim
	input := managedThreadAcceptance(t, f.store, th, "child")
	input.ThreadSourceTurnID = f.source.ID
	input.ProjectDispatch = &claim
	accepted, fresh, err := f.store.Accept(t.Context(), input, record.SubmitKey)
	if err != nil || !fresh {
		t.Fatalf("accept: %+v %v", accepted, err)
	}
	var saved api.ProjectDispatchRecord
	data, err := f.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: "work", OperationRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(data)
	if json.Unmarshal(raw, &saved) != nil || saved.Operation.TurnID != accepted.Turn.ID || saved.Operation.Phase != "accepted" {
		t.Fatalf("dispatch acceptance: %s", raw)
	}
	input.ProjectDispatch = nil
	if _, fresh, err = f.store.Accept(t.Context(), input, record.SubmitKey); err != nil || fresh {
		t.Fatalf("replay: %v %v", fresh, err)
	}
	if err = f.store.Start(t.Context(), f.authority.WorkspaceID, th.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	turn, err := server.dispatchTurn(t.Context(), saved)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.store.Cancel(t.Context(), f.authority.WorkspaceID, th.ID, turn.ID, turn.Revision); err != nil {
		t.Fatal(err)
	}
	decision := &api.ProjectDispatchDecision{WorkspaceID: f.authority.WorkspaceID, ProjectID: f.authority.ProjectID, ParentConversationID: f.authority.ParentConversationID, WorkItemID: "work", OperationRevision: 1, ExpectedRevision: saved.Operation.Revision, RequestSHA256: saved.Operation.RequestSHA256}
	if _, err = f.call(t.Context(), api.DispatchCancel, api.ProjectDispatchCommand{Decision: decision}); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, err := f.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: "work", OperationRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	waiting := after.(api.ProjectDispatchRecord)
	if err = server.stopLocalDispatch(t.Context(), &waiting); err != nil {
		t.Fatal(err)
	}
	if waiting.Operation.Phase != "cancel_requested" {
		t.Fatalf("unconfirmed cancellation settled: %s", waiting.Operation.Phase)
	}
	if _, fresh, err = f.store.Accept(t.Context(), input, record.SubmitKey); err != nil || fresh {
		t.Fatalf("recovered replay: %v %v", fresh, err)
	}
}

func TestRunnerDispatchAuthorityPreservesVerifiedHumanContinuation(t *testing.T) {
	t.Parallel()
	store, th := continuationFixture(t, true)
	a := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ParentConversationID: th.ParentConversationID, Epoch: 1}
	if _, err := store.ProjectDispatch(t.Context(), api.Request{Operation: api.DispatchActivate, WorkspaceID: a.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: a})}); err != nil {
		t.Fatal(err)
	}
	input := threadAcceptance(t, store, th, "human")
	if _, _, err := store.Accept(t.Context(), input, "human"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unclaimed send: %v", err)
	}
	input.UserThreadContinuation = userContinuationSnapshot(th)
	input.UserThreadContinuation.ExecutionGeneration++
	if _, _, err := store.Accept(t.Context(), input, "human"); !errors.Is(err, ErrConflict) {
		t.Fatalf("forged continuation: %v", err)
	}
	input.UserThreadContinuation = userContinuationSnapshot(th)
	if _, fresh, err := store.Accept(t.Context(), input, "human"); err != nil || !fresh {
		t.Fatalf("human continuation: %v %v", fresh, err)
	}
}

type dispatchTestExecutor struct{ started chan native.RunRequest }

func (e *dispatchTestExecutor) Run(context.Context, native.RunRequest, func(native.Event) error) error {
	return errors.New("capacity admission required")
}
func (e *dispatchTestExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}
func (e *dispatchTestExecutor) ProjectCapacity(context.Context, string, []string, []string) api.ProjectCapacity {
	return api.ProjectCapacity{Known: true, Available: 1}
}
func (e *dispatchTestExecutor) RunWithAdmission(ctx context.Context, _ native.RunRequest, admit func() (native.RunRequest, error), emit func(native.Event) error) error {
	run, err := admit()
	if err != nil {
		return err
	}
	e.started <- run
	return emit(native.Event{Sequence: 1, Kind: "completed", Text: "完成"})
}
func waitDispatchPreparation(t *testing.T, f dispatchRunnerFixture, kind string) api.ProjectDispatchPreparation {
	t.Helper()
	var out api.ProjectDispatchPreparation
	testConvPollUntil(t, 8*time.Second, 20*time.Millisecond, func() bool {
		outCall, err := f.call(t.Context(), api.DispatchClaim, api.ProjectDispatchCommand{})
		if err == nil {
			value := outCall.(api.ProjectDispatchPreparation)
			if value.Kind != kind {
				t.Fatalf("kind %s != %s", value.Kind, kind)
			}
			out = value
			return true
		}
		if !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		return false
	}, func() {
		t.Fatalf("missing %s preparation", kind)
	})
	return out
}
func TestRunnerDispatchSupervisorAndServerLaunch(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	executor := &dispatchTestExecutor{started: make(chan native.RunRequest, 1)}
	server, err := NewServer(t.Context(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	source := parentThreadSource(t, store, parent)
	authority := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: parent.WorkspaceID, ProjectID: project.ID, ParentConversationID: parent.ID, Epoch: 1}
	f := dispatchRunnerFixture{store, authority, parent, source}
	if _, err = f.call(t.Context(), api.DispatchActivate, api.ProjectDispatchCommand{}); err != nil {
		t.Fatal(err)
	}
	record := f.record(t, "background")
	if _, err = f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	prepare := waitDispatchPreparation(t, f, "thread")
	if _, err = f.call(t.Context(), api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &api.ProjectDispatchPrepared{Claim: prepare.Claim, Disposition: "allow"}}); err != nil {
		t.Fatal(err)
	}
	prepare = waitDispatchPreparation(t, f, "admission")
	thread, err := store.Thread(t.Context(), parent.WorkspaceID, prepare.Record.Operation.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	input := threadAcceptance(t, store, thread, "dispatch")
	input.ThreadSourceTurnID = source.ID
	input.ThreadWorkItemID = prepare.Record.Operation.WorkItemID
	input.ThreadOperationRevision = prepare.Record.Operation.OperationRevision
	input.ProjectDispatch = &prepare.Claim
	run := native.RunRequest{WorkspaceID: parent.WorkspaceID, ConversationID: thread.ID, TurnID: input.Turn.ID, RuntimeID: thread.RuntimeID, RuntimeGeneration: 7, ActionMode: "automatic"}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	reply, err := server.Call(ctx, &api.Request{Operation: "accept", WorkspaceID: parent.WorkspaceID, IdempotencyKey: record.SubmitKey, Accept: &input, Native: &run})
	if err != nil || reply.Error != "" {
		t.Fatalf("server accept: %+v %v", reply, err)
	}
	select {
	case started := <-executor.started:
		if started.TurnID != run.TurnID {
			t.Fatalf("wrong turn: %+v", started)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("executor not launched")
	}
	waitProjectTurn(t, store, thread.ID, input.Turn.ID, "succeeded")
	testConvPollUntil(t, 5*time.Second, 20*time.Millisecond, func() bool {
		value, e := f.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: "background", OperationRevision: 1})
		if e != nil {
			t.Fatal(e)
		}
		return value.(api.ProjectDispatchRecord).Operation.Phase == "settled"
	}, func() {
		t.Fatal("dispatch not settled")
	})
}

func TestRunnerDispatchCancelFencesLateAdmission(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "late")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	tx, err := f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err := dispatchRecord(t.Context(), tx, f.authority, "late", 1)
	if err != nil {
		t.Fatal(err)
	}
	current.AuthorizedUntil = time.Now().Add(time.Minute)
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	record, err = f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{store: f.store, generation: 7}
	thread, err := server.prepareLocalDispatchThread(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	tx, err = f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err = dispatchRecord(t.Context(), tx, f.authority, "late", 1)
	if err != nil {
		t.Fatal(err)
	}
	current.PreparationKind = "admission"
	current.LeaseUntil = time.Time{}
	current.Operation.Phase = "submitting"
	current.Operation.ExecutionGeneration = thread.ExecutionGeneration
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	out, err := f.call(t.Context(), api.DispatchClaim, api.ProjectDispatchCommand{})
	if err != nil {
		t.Fatal(err)
	}
	prepared := out.(api.ProjectDispatchPreparation)
	d := &api.ProjectDispatchDecision{WorkspaceID: f.authority.WorkspaceID, ProjectID: f.authority.ProjectID, ParentConversationID: f.authority.ParentConversationID, WorkItemID: "late", OperationRevision: 1, ExpectedRevision: prepared.Record.Operation.Revision, RequestSHA256: record.Operation.RequestSHA256, RequestID: "cancel-once"}
	if _, err = f.call(t.Context(), api.DispatchCancel, api.ProjectDispatchCommand{Decision: d}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.call(t.Context(), api.DispatchCancel, api.ProjectDispatchCommand{Decision: d}); err != nil {
		t.Fatalf("cancel replay: %v", err)
	}
	input := managedThreadAcceptance(t, f.store, thread, "late")
	input.ThreadSourceTurnID = f.source.ID
	input.ProjectDispatch = &prepared.Claim
	if _, _, err = f.store.Accept(t.Context(), input, record.SubmitKey); !errors.Is(err, ErrConflict) {
		t.Fatalf("late admission accepted: %v", err)
	}
	var count int
	if err = f.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM requests WHERE workspace=? AND key=?`, f.authority.WorkspaceID, record.SubmitKey).Scan(&count); err != nil || count != 0 {
		t.Fatalf("late request persisted %d %v", count, err)
	}
}

func TestRunnerDispatchDependencyCycleRejected(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	up := f.record(t, "up")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &up}); err != nil {
		t.Fatal(err)
	}
	down := f.record(t, "down")
	dep := api.WorkItemDependency{WorkItemID: "up", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}
	down.Input.Dependencies = []api.WorkItemDependency{dep}
	down.Operation.Dependencies = []api.WorkItemDependency{dep}
	down.InputSHA256 = projectdispatch.InputDigest(down.Input)
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &down}); err != nil {
		t.Fatal(err)
	}
	next := f.record(t, "up")
	next.Input.OperationRevision = 2
	next.Input.ExpectedRevision = 1
	next.Input.ExistingThreadID = up.Operation.ThreadID
	next.Input.Dependencies = []api.WorkItemDependency{{WorkItemID: "down", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}}
	next.Operation.ProjectDispatchRequest = next.Input
	next.Operation.ID = projectdispatch.ID(f.authority, next.Input)
	next.Operation.ThreadID = up.Operation.ThreadID
	next.InputSHA256 = projectdispatch.InputDigest(next.Input)
	next.SubmitKey = "dispatch-submit-" + next.Operation.ID
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &next}); !errors.Is(err, ErrConflict) {
		t.Fatalf("dependency cycle accepted: %v", err)
	}
}
