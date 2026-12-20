package workspaceagent_test

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	"testing"
	"time"
)

type dispatchStopAuthority func(context.Context, workspaceagent.ProjectThreadDispatchStopScope, string) error

func (f dispatchStopAuthority) AuthorizeProjectThreadDispatchStop(ctx context.Context, s workspaceagent.ProjectThreadDispatchStopScope, source string) error {
	return f(ctx, s, source)
}

func TestProjectDispatchStoppedRootClosesOutboxWithoutUserExecutionAuthority(t *testing.T) {
	for _, postgres := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "postgres"}[postgres], func(t *testing.T) {
			var store workspaceagent.ProjectDispatchRepository = chattest.NewMemoryProjectDispatchRepository()
			if postgres {
				store, _, _, _ = newPostgresFixture(t, "root-stop")
			}
			app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Dispatches: store})
			record := dispatchTestRecord("before-admission")
			record.SourceTurn = "trusted-source"
			if _, err := store.CreateDispatch(t.Context(), record); err != nil {
				t.Fatal(err)
			}
			claimed, err := store.ClaimDispatch(t.Context(), time.Now(), time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			scope := workspaceagent.ProjectThreadDispatchStopScope{RootID: "stopped-root", UserID: "user", OrganizationID: "org", WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main"}
			authority := dispatchStopAuthority(func(_ context.Context, s workspaceagent.ProjectThreadDispatchStopScope, source string) error {
				if s != scope || source != "trusted-source" {
					return workspaceagent.ErrForbidden
				}
				return nil
			})
			// 不提供dispatchPrincipals：仅取消端口不能要求或伪造当前用户执行权限。
			if err = app.CancelStoppedRootProjectThreadDispatches(t.Context(), scope, authority); err != nil {
				t.Fatal(err)
			}
			stopped, err := store.GetDispatch(t.Context(), record.Operation.ID)
			if err != nil || stopped.Operation.Phase != "cancelled" || !stopped.Operation.CancelRequested {
				t.Fatalf("outbox not closed: %+v %v", stopped, err)
			}
			if _, err = store.SaveDispatch(t.Context(), claimed, claimed.Operation.Revision, claimed.Fence, true); !errors.Is(err, workspaceagent.ErrLeaseLost) && !errors.Is(err, workspaceagent.ErrConflict) {
				t.Fatalf("old worker retained execution fence: %v", err)
			}
			if _, err = store.ClaimDispatch(t.Context(), time.Now().Add(time.Hour), time.Minute); !errors.Is(err, workspaceagent.ErrNotFound) {
				t.Fatalf("stopped outbox runnable: %v", err)
			}
		})
	}
}

func TestProjectDispatchStoppedRootRequiresSourceProofAndPreservesUncertainty(t *testing.T) {
	store := chattest.NewMemoryProjectDispatchRepository()
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Dispatches: store})
	scope := workspaceagent.ProjectThreadDispatchStopScope{RootID: "root", UserID: "user", OrganizationID: "org", WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main"}
	record := dispatchTestRecord("unknown")
	record.SourceTurn = "source"
	record.Operation.Phase = "blocked"
	record.ResumePhase = "admission_unknown"
	if _, err := store.CreateDispatch(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	denied := dispatchStopAuthority(func(context.Context, workspaceagent.ProjectThreadDispatchStopScope, string) error {
		return workspaceagent.ErrForbidden
	})
	if err := app.CancelStoppedRootProjectThreadDispatches(t.Context(), scope, denied); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("missing proof=%v", err)
	}
	unchanged, _ := store.GetDispatch(t.Context(), record.Operation.ID)
	if unchanged.Operation.CancelRequested {
		t.Fatal("unproven root cancelled intent")
	}
	allowed := dispatchStopAuthority(func(context.Context, workspaceagent.ProjectThreadDispatchStopScope, string) error { return nil })
	if err := app.CancelStoppedRootProjectThreadDispatches(t.Context(), scope, allowed); err != nil {
		t.Fatal(err)
	}
	stopped, _ := store.GetDispatch(t.Context(), record.Operation.ID)
	if stopped.Operation.Phase != "cancel_requested" {
		t.Fatalf("unknown acceptance falsely confirmed stopped: %+v", stopped.Operation)
	}
}

func TestProjectDispatchCapacityWaitWithPreparedSubmissionNeedsAdmissionClosure(t *testing.T) {
	store := chattest.NewMemoryProjectDispatchRepository()
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Dispatches: store})
	record := dispatchTestRecord("capacity-with-submit-key")
	record.SourceTurn = "source"
	record.Operation.Phase = "pending_capacity"
	record.ResumePhase = "submitting"
	record.Submission = &workspaceagent.SubmitTurnRequest{IdempotencyKey: "stable-submit-key"}
	if _, err := store.CreateDispatch(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	scope := workspaceagent.ProjectThreadDispatchStopScope{RootID: "root", UserID: "user", OrganizationID: "org", WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main"}
	allowed := dispatchStopAuthority(func(context.Context, workspaceagent.ProjectThreadDispatchStopScope, string) error { return nil })
	if err := app.CancelStoppedRootProjectThreadDispatches(t.Context(), scope, allowed); err != nil {
		t.Fatal(err)
	}
	stopped, err := store.GetDispatch(t.Context(), record.Operation.ID)
	if err != nil || stopped.Operation.Phase != "cancel_requested" || !stopped.Operation.CancelRequested {
		t.Fatalf("late admission was declared cancelled: %+v err=%v", stopped.Operation, err)
	}
}
