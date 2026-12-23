package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type conflictingWorkbenchRepository struct {
	*workspaceagent.PostgresRepository
}

func (r *conflictingWorkbenchRepository) CommitWorkbench(context.Context, workspaceagent.WorkbenchRecord, api.ProjectWorkbenchSnapshot, []api.ProjectSourceEvent, uint64) (api.ProjectWorkbenchSnapshot, error) {
	return api.ProjectWorkbenchSnapshot{}, workspaceagent.ErrConflict
}

type rejectingEmptyPinSource struct{ *threadToolRepository }

func (s *rejectingEmptyPinSource) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	if constraint, ok := environment.RuntimeConstraintFromContext(ctx); ok && constraint.OwnerID == "" {
		return nil, workspaceagent.ErrCapabilityUnavailable
	}
	return s.threadToolRepository.CallProject(ctx, user, request)
}

func TestProjectWorkbenchBackgroundRecoversFromCASAndSourceFailure(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "workbench-background")
	f := newThreadToolFixture(t)
	if err := f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: "main"}
	source := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, ObservedAt: time.Now().UTC(), Threads: []api.Thread{f.repo.thread}}
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(source)
	initial, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if err != nil || initial.Stale || initial.SchemaVersion != 1 {
		t.Fatalf("initial=%+v err=%v", initial, err)
	}
	_, _, target, err := f.app.WorkbenchAccessForTest(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	(*

	// 并发观察者的 CAS 冲突已由胜出者写入合法投影，不应标记源不可用。
	f.app.DispatchesPtrForTest()) = &conflictingWorkbenchRepository{r}
	if err = f.app.ReconcileProjectWorkbenches(t.Context()); err != nil {
		t.Fatalf("CAS winner: %v", err)
	}
	current, _, err := r.ReadWorkbenchForTest(t.Context(), target, 0, 1)
	if err != nil || current.Snapshot.Stale {
		t.Fatalf("CAS marked stale=%+v err=%v", current.Snapshot, err)
	}
	value, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if err != nil || value.Stale || value.Watermark != initial.Watermark {
		t.Fatalf("foreground CAS winner=%+v err=%v", value, err)
	}
	(*f.app.DispatchesPtrForTest()) = r
	f.repo.response["project.thread.snapshot"] = json.RawMessage(`{"schemaVersion":99}`)
	if err = f.app.ReconcileProjectWorkbenches(t.Context()); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("invalid Runner source: %v", err)
	}
	current, _, err = r.ReadWorkbenchForTest(t.Context(), target, 0, 1)
	if err != nil || !current.Snapshot.Stale || current.Snapshot.StaleReason != "source_unavailable" {
		t.Fatalf("source failure stale=%+v err=%v", current.Snapshot, err)
	}
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(source)
	if err = f.app.ReconcileProjectWorkbenches(t.Context()); err != nil {
		t.Fatalf("recovery: %v", err)
	}
	current, _, err = r.ReadWorkbenchForTest(t.Context(), target, 0, 1)
	if err != nil || current.Snapshot.Stale {
		t.Fatalf("recovery projection=%+v err=%v", current.Snapshot, err)
	}
}

func TestProjectWorkbenchBackgroundDoesNotPinEmptyRuntimeConstraint(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "workbench-unpinned")
	f := newThreadToolFixture(t)
	source := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: "main", ObservedAt: time.Now().UTC(), Threads: []api.Thread{f.repo.thread}}
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(source)
	service, err := workspaceagent.New(&rejectingEmptyPinSource{f.repo})
	if err != nil {
		t.Fatal(err)
	}
	(*f.app.TurnsPtrForTest()) = service
	if err = f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: source.WorkspaceID, ProjectID: source.ProjectID, ParentConversationID: source.ParentConversationID}
	initial, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if err != nil || initial.Stale {
		t.Fatalf("unconstrained foreground=%+v err=%v", initial, err)
	}
	if err = f.app.ReconcileProjectWorkbenches(t.Context()); err != nil {
		t.Fatalf("background incorrectly pinned an empty constraint: %v", err)
	}
}
