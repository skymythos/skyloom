package application

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
)

type dispatchStopFault struct {
	*workspaceagent.Application
	failure error
}

func (f *dispatchStopFault) CancelStoppedRootProjectThreadDispatches(ctx context.Context, scope workspaceagent.ProjectThreadDispatchStopScope, authority workspaceagent.ProjectThreadDispatchStopAuthority) error {
	if f.failure != nil {
		return f.failure
	}
	return f.Application.CancelStoppedRootProjectThreadDispatches(ctx, scope, authority)
}

// 真实PG root/outbox与SQLite/gRPC执行：关闭意图失败不能阻止物理停止，也不能提前丢掉恢复义务。
func TestProjectDispatchStopStoreFailureStopsRunnerAndRetainsCoordinatorUntilRecovery(t *testing.T) {
	w := newThreadWorkRunnerFixtureWithSetup(t, func(f *projectThreadRunnerFixture) { seedReclamationIdentity(t, f) })
	modes, err := workspaceagent.NewActionModeService(w.runner.local)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.runner.app.SetActionModeService(modes); err != nil {
		t.Fatal(err)
	}
	if err = w.runner.app.SetProjectDispatch(w.runner.local.PostgresRepository, w.runner.identities); err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: w.root.WorkspaceID, ProjectID: w.seed.Project.ID, ParentConversationID: w.seed.Main.ID, SourceTurnID: w.source.Turn.ID, WorkItemID: "stop-before-admission", OperationRevision: 1, Objective: "独立校验", AcceptanceCriteria: []string{"确认边界"}, ExistingThreadID: w.seed.First.ID}
	operation, err := w.runner.app.DispatchProjectThread(t.Context(), w.runner.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("dispatch store temporarily unavailable")
	fault := &dispatchStopFault{Application: w.runner.app, failure: failure}
	w.auto.conversations = fault
	root, _, err := w.auto.repo.RequestStop(t.Context(), w.root.ID, collaborationrun.StopCancel, "停止主目标")
	if err != nil {
		t.Fatal(err)
	}
	if err = w.auto.advanceNativeMain(t.Context(), root); !errors.Is(err, failure) {
		t.Fatalf("lost store failure: %v", err)
	}
	w.marker(w.source.Turn.ID, "cancel")
	w.release(w.source.Turn.ID)
	if err = w.auto.advanceNativeMain(t.Context(), root); !errors.Is(err, failure) {
		t.Fatalf("lost pending outbox failure: %v", err)
	}
	coordinator, err := w.auto.repo.Coordinator(t.Context(), root.ID)
	if err != nil || coordinator.State == "terminal" {
		t.Fatalf("coordinator lost recovery obligation: %+v %v", coordinator, err)
	}
	current, err := w.auto.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.State != collaborationrun.RootCancelling {
		t.Fatalf("root finalized before outbox close: %+v %v", current, err)
	}
	fault.failure = nil
	if err = w.auto.advanceNativeMain(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	current, err = w.auto.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.State != collaborationrun.RootCancelled {
		t.Fatalf("recovered stop not drained: %+v %v", current, err)
	}
	operation, err = w.runner.app.GetProjectThreadDispatch(t.Context(), w.runner.owner, q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID, q.OperationRevision)
	if err != nil || operation.Phase != "cancelled" || !operation.CancelRequested {
		t.Fatalf("outbox survived root stop: %+v %v", operation, err)
	}
}
