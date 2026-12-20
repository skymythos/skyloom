package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type dispatchRecoveryRepository struct {
	rejectSubmission error
	missingThread    bool
	loseCreation     bool
	createCalls      int
	*threadToolRepository
	lookupFailure  error
	submitCalls    int
	loseAcceptance bool
	stopped        bool
}

func (r *dispatchRecoveryRepository) CallProject(ctx context.Context, user string, q api.Request) (json.RawMessage, error) {
	switch q.Operation {
	case "project.thread.get":
		if r.missingThread {
			return nil, workspaceagent.ErrNotFound
		}
		return r.threadToolRepository.CallProject(ctx, user, q)
	case "project.thread.create":
		r.createCalls++
		var input api.ThreadCreate
		if json.Unmarshal(q.Value, &input) != nil {
			return nil, workspaceagent.ErrInvalid
		}
		r.thread.ID = q.ConversationID
		r.thread.RuntimeID = input.RuntimeID
		r.missingThread = false
		parent, err := r.MemoryRepository.GetConversationBinding(ctx, user, input.ParentConversationID)
		if err != nil {
			return nil, err
		}
		parent.ID = q.ConversationID
		parent.ThreadID = q.ConversationID
		parent.ParentConversationID = input.ParentConversationID
		parent.RuntimeID = input.RuntimeID
		if _, err = r.PrepareConversation(ctx, parent); err != nil {
			return nil, err
		}
		if r.loseCreation {
			r.loseCreation = false
			return nil, workspaceagent.ErrAgentServerUnavailable
		}
		return json.Marshal(r.thread)

	case "project.thread.operation":
		var binding api.ThreadOperationBinding
		if json.Unmarshal(q.Value, &binding) != nil {
			return nil, workspaceagent.ErrInvalid
		}
		r.thread.WorkItemID = binding.WorkItemID
		r.thread.OperationRevision = binding.OperationRevision
		r.thread.ExecutionGeneration = 1
		return json.Marshal(r.thread)
	case "project.thread.admission.close":
		accepted, err := r.MemoryRepository.FindAcceptance(ctx, q.WorkspaceID, user, q.IdempotencyKey, workspaceagent.ConversationTypeAgentSession)
		if errors.Is(err, workspaceagent.ErrNotFound) {
			return json.Marshal(map[string]any{"closed": true, "acceptance": nil})
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"closed": true, "acceptance": accepted})
	default:
		return r.threadToolRepository.CallProject(ctx, user, q)
	}
}
func (r *dispatchRecoveryRepository) FindAcceptance(ctx context.Context, ws, user, key string, kind workspaceagent.ConversationType) (workspaceagent.Acceptance, error) {
	if r.lookupFailure != nil && key != "parent-start" {
		return workspaceagent.Acceptance{}, r.lookupFailure
	}
	return r.MemoryRepository.FindAcceptance(ctx, ws, user, key, kind)
}
func (r *dispatchRecoveryRepository) Accept(ctx context.Context, q workspaceagent.AcceptRequest) (workspaceagent.Acceptance, error) {
	r.submitCalls++
	if r.rejectSubmission != nil {
		return workspaceagent.Acceptance{}, r.rejectSubmission
	}
	accepted, err := r.MemoryRepository.Accept(ctx, q)
	if err == nil && r.loseAcceptance {
		r.loseAcceptance = false
		return workspaceagent.Acceptance{}, workspaceagent.ErrAgentServerUnavailable
	}
	return accepted, err
}
func (r *dispatchRecoveryRepository) WaitThreadTurnStopped(_ context.Context, _, _, _, _ string) (api.TurnStopped, error) {
	return api.TurnStopped{Stopped: r.stopped}, nil
}
func dispatchRecoveryFixture(t *testing.T) (*threadToolFixture, *chattest.MemoryProjectDispatchRepository, *dispatchRecoveryRepository, workspaceagent.ProjectThreadDispatchRequest) {
	t.Helper()
	f, store, q := newDispatchFixture(t)
	repo := &dispatchRecoveryRepository{threadToolRepository: f.repo}
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = repo
	return f, store, repo, q
}
func dueDispatch(t *testing.T, r *chattest.MemoryProjectDispatchRepository, id string) {
	t.Helper()
	r.Mu.Lock()
	v := r.Records[id]
	v.AvailableAt = time.Time{}
	r.Records[id] = v
	r.Mu.Unlock()
}
func advanceDispatch(t *testing.T, f *threadToolFixture, store *chattest.MemoryProjectDispatchRepository, id string) {
	t.Helper()
	dueDispatch(t, store, id)
	if err := f.app.ReconcileProjectDispatches(t.Context()); err != nil {
		t.Fatal(err)
	}
}
func TestProjectDispatchUnknownQueriesBeforeRetryAndSettles(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	advanceDispatch(t, f, store, op.ID)
	advanceDispatch(t, f, store, op.ID)
	repo.lookupFailure = workspaceagent.ErrAgentServerUnavailable
	dueDispatch(t, store, op.ID)
	if err = f.app.ReconcileProjectDispatches(t.Context()); err == nil {
		t.Fatal("expected offline lookup")
	}
	if repo.submitCalls != 0 {
		t.Fatal("unknown lookup incorrectly submitted")
	}
	repo.lookupFailure = nil
	repo.loseAcceptance = true
	dueDispatch(t, store, op.ID)
	if err = f.app.ReconcileProjectDispatches(t.Context()); err == nil {
		t.Fatal("expected lost response")
	}
	advanceDispatch(t, f, store, op.ID)
	current, err := f.app.GetProjectThreadDispatch(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID, 1)
	if err != nil || current.Phase != "accepted" || repo.submitCalls != 1 {
		t.Fatalf("current=%+v submits=%d err=%v", current, repo.submitCalls, err)
	}
	repo.Mu.Lock()
	turn := repo.Turns[current.TurnID]
	turn.Status = workspaceagent.TurnSucceeded
	repo.Turns[turn.ID] = turn
	repo.Mu.Unlock()
	advanceDispatch(t, f, store, op.ID)
	current, _ = f.app.GetProjectThreadDispatch(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID, 1)
	if current.Phase != "settled" {
		t.Fatalf("not settled: %+v", current)
	}
}
func TestProjectDispatchCancelNeedsAdmissionClosureAndStoppedProof(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		advanceDispatch(t, f, store, op.ID)
	}
	current, _ := store.GetDispatch(t.Context(), op.ID)
	decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: current.Operation.Revision, RequestSHA256: current.Operation.RequestSHA256, RequestID: "cancel-one"}
	cancelled, err := f.app.CancelProjectThreadDispatch(t.Context(), f.principal, decision)
	if err != nil || cancelled.Phase != "cancel_requested" {
		t.Fatalf("cancel=%+v err=%v", cancelled, err)
	}
	advanceDispatch(t, f, store, op.ID)
	dueDispatch(t, store, op.ID)
	if err = f.app.ReconcileProjectDispatches(t.Context()); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("no stopped proof=%v", err)
	}
	current, _ = store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase == "cancelled" {
		t.Fatal("canceled state mistaken for stopped execution")
	}
	repo.stopped = true
	advanceDispatch(t, f, store, op.ID)
	current, _ = store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "cancelled" {
		t.Fatalf("phase=%s", current.Operation.Phase)
	}
}
func TestProjectDispatchCancelBeforeAcceptanceClosesKey(t *testing.T) {
	f, store, _, q := dispatchRecoveryFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	advanceDispatch(t, f, store, op.ID)
	advanceDispatch(t, f, store, op.ID)
	current, _ := store.GetDispatch(t.Context(), op.ID)
	_, err = f.app.CancelProjectThreadDispatch(t.Context(), f.principal, workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: current.Operation.Revision, RequestSHA256: current.Operation.RequestSHA256})
	if err != nil {
		t.Fatal(err)
	}
	advanceDispatch(t, f, store, op.ID)
	current, _ = store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "cancelled" {
		t.Fatalf("phase=%s", current.Operation.Phase)
	}
}

func TestProjectDispatchRevokedPrincipalCannotAdmitAndRecoversSameOperation(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	(*f.app.DispatchPrincipalsPtrForTest()) = dispatchPrincipals{}
	dueDispatch(t, store, op.ID)
	if err = f.app.ReconcileProjectDispatches(t.Context()); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("revoked=%v", err)
	}
	blocked, _ := store.GetDispatch(t.Context(), op.ID)
	if blocked.Operation.Phase != "blocked" || repo.submitCalls != 0 {
		t.Fatalf("blocked=%+v", blocked)
	}
	(*f.app.DispatchPrincipalsPtrForTest()) = dispatchPrincipals{f.principal}
	advanceDispatch(t, f, store, op.ID)
	resumed, _ := store.GetDispatch(t.Context(), op.ID)
	if resumed.Operation.Phase != "thread_ready" || resumed.Operation.ThreadID != op.ThreadID {
		t.Fatalf("resumed=%+v", resumed)
	}
}

func TestProjectDispatchCreationResponseLostRestoresSameThread(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	q.ExistingThreadID = ""
	repo.missingThread = true
	repo.loseCreation = true
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	dueDispatch(t, store, op.ID)
	if err = f.app.ReconcileProjectDispatches(t.Context()); err == nil {
		t.Fatal("expected creation response loss")
	}
	advanceDispatch(t, f, store, op.ID)
	current, _ := store.GetDispatch(t.Context(), op.ID)
	if current.Operation.ThreadID != op.ThreadID || current.Operation.Phase != "thread_ready" || repo.createCalls != 1 {
		t.Fatalf("current=%+v creates=%d", current, repo.createCalls)
	}
	advanceDispatch(t, f, store, op.ID)
	advanceDispatch(t, f, store, op.ID)
	current, _ = store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "accepted" || repo.createCalls != 1 {
		t.Fatalf("not accepted in original Thread: %+v", current)
	}
}

func TestProjectDispatchLostAcceptancePrecedesNewApprovalPolicy(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	advanceDispatch(t, f, store, op.ID)
	advanceDispatch(t, f, store, op.ID)
	repo.loseAcceptance = true
	dueDispatch(t, store, op.ID)
	if err = f.app.ReconcileProjectDispatches(t.Context()); err == nil {
		t.Fatal("expected lost acceptance response")
	}
	_, err = f.repo.UpdateConversationActionMode(t.Context(), f.principal.SubjectID, q.WorkspaceID, q.ParentConversationID, workspaceagent.ActionModeConfirmEach, 1)
	if err != nil {
		t.Fatal(err)
	}
	advanceDispatch(t, f, store, op.ID)
	record, _ := store.GetDispatch(t.Context(), op.ID)
	if record.Operation.Phase != "accepted" || repo.submitCalls != 1 {
		t.Fatalf("received execution mistaken for proposal=%+v submits=%d", record, repo.submitCalls)
	}
}
func TestProjectDispatchArchivedProjectStillCancelsAndConfirmsExternalCancellation(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		advanceDispatch(t, f, store, op.ID)
	}
	current, _ := store.GetDispatch(t.Context(), op.ID)
	repo.project.Archived = true
	if _, err = f.app.ListProjectThreadDispatches(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.app.GetProjectThreadDispatch(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID, 1); err != nil {
		t.Fatal(err)
	}
	repo.Mu.Lock()
	turn := repo.Turns[current.Operation.TurnID]
	turn.Status = workspaceagent.TurnCanceled
	repo.Turns[turn.ID] = turn
	repo.Mu.Unlock()
	dueDispatch(t, store, op.ID)
	if err = f.app.ReconcileProjectDispatches(t.Context()); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("external cancel proof=%v", err)
	}
	current, _ = store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "accepted" {
		t.Fatalf("premature settled=%+v", current)
	}
	decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: current.Operation.Revision, RequestSHA256: current.Operation.RequestSHA256}
	if _, err = f.app.CancelProjectThreadDispatch(t.Context(), f.principal, decision); err != nil {
		t.Fatal(err)
	}
	repo.stopped = true
	advanceDispatch(t, f, store, op.ID)
	current, _ = store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "cancelled" {
		t.Fatalf("archived cancel=%+v", current)
	}
}
func TestProjectDispatchInvalidSubmissionIsBlocked(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	advanceDispatch(t, f, store, op.ID)
	advanceDispatch(t, f, store, op.ID)
	repo.rejectSubmission = workspaceagent.ErrInvalid
	dueDispatch(t, store, op.ID)
	if err = f.app.ReconcileProjectDispatches(t.Context()); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("expected invalid submission=%v", err)
	}
	current, _ := store.GetDispatch(t.Context(), op.ID)
	if current.Operation.Phase != "blocked" {
		t.Fatalf("invalid treated as unknown=%+v", current)
	}
}
