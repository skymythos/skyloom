package workspaceagent_test

import (
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

func TestProjectDispatchOfflineStillReadsAndPersistsCancellation(t *testing.T) {
	f, _, request := newDispatchFixture(t)
	operation, err := f.app.DispatchProjectThread(t.Context(), f.principal, request)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.failure = workspaceagent.ErrAgentServerUnavailable
	f.repo.bindingFailure = workspaceagent.ErrAgentServerUnavailable
	got, err := f.app.GetProjectThreadDispatch(t.Context(), f.principal, request.WorkspaceID, request.ProjectID, request.ParentConversationID, request.WorkItemID, request.OperationRevision)
	if err != nil || got.ID != operation.ID {
		t.Fatalf("offline read=%+v %v", got, err)
	}
	items, err := f.app.ListProjectThreadDispatches(t.Context(), f.principal, request.WorkspaceID, request.ProjectID, request.ParentConversationID)
	if err != nil || len(items) != 1 {
		t.Fatalf("offline list=%+v %v", items, err)
	}
	cancelled, err := f.app.CancelProjectThreadDispatch(t.Context(), f.principal, workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, ParentConversationID: request.ParentConversationID, WorkItemID: request.WorkItemID, OperationRevision: request.OperationRevision, ExpectedRevision: operation.Revision, RequestSHA256: operation.RequestSHA256, RequestID: "offline-cancel"})
	if err != nil || !cancelled.CancelRequested || cancelled.Phase != "cancel_requested" {
		t.Fatalf("offline cancellation=%+v %v", cancelled, err)
	}
	denied := f.principal
	denied.WorkspaceIDs = nil
	if _, err = f.app.GetProjectThreadDispatch(t.Context(), denied, request.WorkspaceID, request.ProjectID, request.ParentConversationID, request.WorkItemID, request.OperationRevision); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("revoked owner read=%v", err)
	}
}
