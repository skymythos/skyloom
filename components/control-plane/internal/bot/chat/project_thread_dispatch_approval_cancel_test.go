package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type dispatchApprovalCancellationRepository struct {
	*dispatchRecoveryRepository
	admissionCloseCalls int
}

func (r *dispatchApprovalCancellationRepository) CallProject(ctx context.Context, user string, q api.Request) (json.RawMessage, error) {
	if q.Operation == "project.thread.admission.close" {
		r.admissionCloseCalls++
	}
	return r.dispatchRecoveryRepository.CallProject(ctx, user, q)
}

func TestProjectDispatchApprovalCancellationClosesUncertainAdmission(t *testing.T) {
	for _, decision := range []string{"cancel", "reject"} {
		t.Run(decision, func(t *testing.T) {
			f, store, repo, q := dispatchRecoveryFixture(t)
			tracked := &dispatchApprovalCancellationRepository{dispatchRecoveryRepository: repo}
			(*f.app.TurnsForTest().RepositoryPtrForTest()) = tracked
			op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			if err != nil {
				t.Fatal(err)
			}
			advanceDispatch(t, f, store, op.ID)
			advanceDispatch(t, f, store, op.ID)
			repo.rejectSubmission = workspaceagent.ErrAgentServerUnavailable
			dueDispatch(t, store, op.ID)
			if err = f.app.ReconcileProjectDispatches(t.Context()); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
				t.Fatalf("expected uncertain submission, got %v", err)
			}
			if _, err = repo.UpdateConversationActionMode(t.Context(), f.principal.SubjectID, q.WorkspaceID, q.ParentConversationID, workspaceagent.ActionModeConfirmEach, 1); err != nil {
				t.Fatal(err)
			}
			advanceDispatch(t, f, store, op.ID)
			pending, err := store.GetDispatch(t.Context(), op.ID)
			if err != nil || pending.Operation.Phase != "awaiting_approval" || pending.Submission == nil || repo.submitCalls != 1 {
				t.Fatalf("expected pending proposal with uncertain admission: %+v submits=%d err=%v", pending, repo.submitCalls, err)
			}
			command := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: pending.Operation.Revision, RequestSHA256: pending.Operation.RequestSHA256}
			var stopped workspaceagent.ProjectThreadDispatchOperation
			if decision == "cancel" {
				stopped, err = f.app.CancelProjectThreadDispatch(t.Context(), f.principal, command)
			} else {
				command.Decision = "reject"
				stopped, err = f.app.DecideProjectThreadDispatch(t.Context(), f.principal, command)
			}
			if err != nil {
				t.Fatal(err)
			}
			if workspaceagent.DispatchTerminal(stopped.Phase) || !stopped.CancelRequested {
				t.Fatalf("uncertain admission became terminal before closure: phase=%s cancelRequested=%v closes=%d", stopped.Phase, stopped.CancelRequested, tracked.admissionCloseCalls)
			}
			advanceDispatch(t, f, store, op.ID)
			settled, err := store.GetDispatch(t.Context(), op.ID)
			if err != nil || !workspaceagent.DispatchTerminal(settled.Operation.Phase) || tracked.admissionCloseCalls != 1 || repo.submitCalls != 1 {
				t.Fatalf("cancellation did not close original admission: %+v closes=%d submits=%d err=%v", settled.Operation, tracked.admissionCloseCalls, repo.submitCalls, err)
			}
		})
	}
}

func TestProjectDispatchUnsubmittedCancellationSurvivesParentChanges(t *testing.T) {
	for _, change := range []string{"environment_generation", "missing_source_turn"} {
		t.Run(change, func(t *testing.T) {
			f, store, repo, q := dispatchRecoveryFixture(t)
			repo.missingThread, q.ExistingThreadID = true, ""
			op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			if err != nil {
				t.Fatal(err)
			}
			command := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: op.Revision, RequestSHA256: op.RequestSHA256}
			if _, err = f.app.CancelProjectThreadDispatch(t.Context(), f.principal, command); err != nil {
				t.Fatal(err)
			}
			repo.Mu.Lock()
			if change == "environment_generation" {
				parent := repo.Conversations[q.ParentConversationID]
				parent.EnvironmentGeneration++
				repo.Conversations[parent.ID] = parent
			} else {
				delete(repo.Turns, f.turn.ID)
			}
			repo.Mu.Unlock()
			dueDispatch(t, store, op.ID)
			if err = f.app.ReconcileProjectDispatches(t.Context()); err != nil {
				t.Fatalf("unsubmitted cancellation depended on obsolete parent state: %v", err)
			}
			current, err := store.GetDispatch(t.Context(), op.ID)
			if err != nil || current.Operation.Phase != "cancelled" || current.Submission != nil || repo.submitCalls != 0 || repo.createCalls != 0 {
				t.Fatalf("unsubmitted cancellation failed: %+v creates=%d submits=%d err=%v", current.Operation, repo.createCalls, repo.submitCalls, err)
			}
		})
	}
}
