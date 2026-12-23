package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectWorkbenchRejectsOutdatedGenerationAndStaleObservers(t *testing.T) {
	r, _, workspace, user := newPostgresFixture(t, "workbench-fence")
	target := testWorkbenchTarget(workspace, user)
	if err := r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _, err := r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, ObservedAt: time.Now().UTC()}
	if _, err = r.CommitWorkbenchForTest(t.Context(), old, snapshot, nil, 0); err != nil {
		t.Fatal(err)
	}
	old, _, err = r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	newer := target
	newer.Scope.RuntimeGeneration++
	newer.Scope.Key = workspaceagent.DispatchHashForTest([]any{newer.ID, newer.Scope.RuntimeGeneration})
	if err = r.RegisterWorkbenchForTest(t.Context(), newer); err != nil {
		t.Fatal(err)
	}
	if _, err = r.CommitWorkbenchForTest(t.Context(), old, snapshot, nil, 0); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("outdated observer committed: %v", err)
	}
	if err = r.RegisterWorkbenchForTest(t.Context(), target); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("outdated registration reverted scope: %v", err)
	}
	current, _, err := r.ReadWorkbenchForTest(t.Context(), newer, 0, 10)
	if err != nil || current.Target.Scope.Key != newer.Scope.Key {
		t.Fatalf("target=%+v err=%v", current.Target, err)
	}
	snapshot.Scope = newer.Scope
	if _, err = r.CommitWorkbenchForTest(t.Context(), current, snapshot, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err = r.MarkWorkbenchStaleForTest(t.Context(), old, "source_unavailable"); err != nil {
		t.Fatal(err)
	}
	recovered, _, err := r.ReadWorkbenchForTest(t.Context(), newer, 0, 10)
	if err != nil || recovered.Snapshot.Stale {
		t.Fatalf("old failure overwrote recovery: %+v %v", recovered.Snapshot, err)
	}
	// 相同代次的较早失败也不能覆盖已提交的成功观察。
	if err = r.MarkWorkbenchStaleForTest(t.Context(), current, "source_unavailable"); err != nil {
		t.Fatal(err)
	}
	recovered, _, err = r.ReadWorkbenchForTest(t.Context(), newer, 0, 10)
	if err != nil || recovered.Snapshot.Stale {
		t.Fatalf("stale version overwrote recovery: %+v %v", recovered.Snapshot, err)
	}
	if err = r.MarkWorkbenchStaleForTest(t.Context(), recovered, "source_unavailable"); err != nil {
		t.Fatal(err)
	}
	failed, _, err := r.ReadWorkbenchForTest(t.Context(), newer, 0, 10)
	if err != nil || !failed.Snapshot.Stale {
		t.Fatalf("current failure lost: %+v %v", failed.Snapshot, err)
	}
}

func TestProjectWorkbenchLegacyUsageUpdatesTelemetryWithoutBusinessEvents(t *testing.T) {
	r, _, workspace, user := newPostgresFixture(t, "workbench-legacy-usage")
	target := testWorkbenchTarget(workspace, user)
	if err := r.RegisterWorkbenchForTest(t.Context(), target); err != nil {
		t.Fatal(err)
	}
	old, _, err := r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, ObservedAt: time.Now().UTC()}
	first, err := r.CommitWorkbenchForTest(t.Context(), old, snapshot, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	old, _, err = r.ReadWorkbenchForTest(t.Context(), target, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.SourceCursor = 100
	snapshot.Analytics.Tokens.InputTokens = 42
	sources := []api.ProjectSourceEvent{{SchemaVersion: 1, EventID: "legacy-usage", Type: "runtime.usage", OccurredAt: time.Now().UTC()}}
	latest, err := r.CommitWorkbenchForTest(t.Context(), old, snapshot, sources, 0)
	if err != nil || latest.Watermark != first.Watermark {
		t.Fatalf("usage advanced business sequence: %+v %v", latest, err)
	}
	record, events, err := r.ReadWorkbenchForTest(t.Context(), target, first.Watermark, 10)
	if err != nil || len(events.Events) != 0 || events.Snapshot == nil || record.Snapshot.SourceCursor != 100 || events.Snapshot.Analytics.Tokens.InputTokens != 42 {
		t.Fatalf("telemetry/cursor not refreshed: %+v %+v %v", record, events, err)
	}
}

func TestProjectWorkbenchUnavailableNewGenerationDoesNotReturnOldScope(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "workbench-fallback-scope")
	f := newThreadToolFixture(t)
	if err := f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: "main"}
	source := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, ObservedAt: time.Now().UTC()}
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(source)
	first, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if err != nil || first.Scope.RuntimeGeneration != 7 {
		t.Fatalf("initial=%+v err=%v", first, err)
	}
	f.repo.Mu.Lock()
	parent := f.repo.Conversations["main"]
	parent.EnvironmentGeneration++
	f.repo.Conversations["main"] = parent
	f.repo.Mu.Unlock()
	f.repo.response["project.thread.snapshot"] = json.RawMessage(`{"schemaVersion":99}`)
	old, err := f.app.GetProjectWorkbench(t.Context(), f.principal, q)
	if !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("returned old-scope fallback=%+v err=%v", old, err)
	}
}
