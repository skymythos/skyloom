package managed_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type wallClockDispatcher struct {
	mu       sync.Mutex
	created  []string
	canceled []string
	seq      atomic.Int32
}

func (d *wallClockDispatcher) CreateChildTask(_ context.Context, _ string, _ string, _ managed.ChildTaskSpec) (string, error) {
	id := "child-task-" + string(rune('0'+d.seq.Add(1)))
	d.mu.Lock()
	d.created = append(d.created, id)
	d.mu.Unlock()
	return id, nil
}

func (d *wallClockDispatcher) CancelChildTask(_ context.Context, _ string, childTaskID, _ string) error {
	d.mu.Lock()
	d.canceled = append(d.canceled, childTaskID)
	d.mu.Unlock()
	return nil
}

func TestWallClockPauseDrainsSiblingsRecyclesAutomationSandboxAndExpiresAfter7Days(t *testing.T) {
	t.Parallel()
	var (
		mu            sync.Mutex
		createdBoxes  int
		deletedBoxes  []string
		executedNodes []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			mu.Lock()
			createdBoxes++
			id := "sbx-parent"
			if createdBoxes > 1 {
				id = "sbx-resumed"
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: id, TemplateID: "tpl-auto"})
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-parent":
			mu.Lock()
			deletedBoxes = append(deletedBoxes, "sbx-parent")
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-auto", DefaultTemplate: "tpl-auto", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	dispatcher := &wallClockDispatcher{}
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:            pool,
		Store:           managed.NewMemoryStore(),
		Blobs:           transcriptstore.NewMemoryBlobSink(),
		ChildDispatcher: dispatcher,
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			if node.ID == "sibling" {
				time.Sleep(30 * time.Millisecond)
			}
			mu.Lock()
			executedNodes = append(executedNodes, node.ID)
			mu.Unlock()
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted), OutputText: node.ID + "-ok"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "auto-wallclock-1", Domain: managed.DomainAutomation, ClusterID: "e2b-auto",
		TimeoutSeconds: 30, WaitTimeoutSeconds: 600,
		Nodes: []managed.NodeSpec{
			{ID: "child", ChildTask: &managed.ChildTaskSpec{FlowID: "flow-child", Title: "SubTask"}},
			{ID: "sibling", Prompt: "ordinary parallel work"},
			{ID: "merge", DependsOn: []string{"child", "sibling"}, Prompt: "final merge"},
		},
	})
	if err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("first ProcessOne: %v", err)
	}

	waiting, err := orch.GetRun(t.Context(), "ws", "auto-wallclock-1")
	if err != nil {
		t.Fatal(err)
	}
	if waiting.State != managed.StateWaiting || waiting.SandboxID != "" || waiting.SuspendedAt == nil ||
		waiting.WaitExpiresAt == nil || waiting.WaitRevision != 1 {
		t.Fatalf("unexpected waiting state after sibling drain + sandbox recycle: %+v", waiting)
	}
	if waiting.Result.Nodes["sibling"].State != string(managed.StateCompleted) {
		t.Fatalf("parallel ordinary sibling should have completed before park: %+v", waiting.Result.Nodes["sibling"])
	}
	if nr := waiting.Result.Nodes["child"]; nr.ExternalWait == nil || nr.ExternalWait.TaskID != "child-task-1" {
		t.Fatalf("expected typed workflow_task ExternalWait on child node, got %+v", nr.ExternalWait)
	}
	mu.Lock()
	deletedCopy := slices.Clone(deletedBoxes)
	mu.Unlock()
	if !slices.Equal(deletedCopy, []string{"sbx-parent"}) {
		t.Fatalf("expected parent E2B sandbox deleted while waiting, got deleted=%v", deletedCopy)
	}

	// Simulate child completion after long wait -> resumes in fresh sbx-resumed without re-running sibling.
	if _, woke, err := orch.WakeChildTask(t.Context(), "child-task-1", managed.InvocationCompleted, []byte(`{"done":true}`)); err != nil || !woke {
		t.Fatalf("WakeChildTask woke=%v err=%v", woke, err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("resumed ProcessOne: %v", err)
	}
	done, err := orch.GetRun(t.Context(), "ws", "auto-wallclock-1")
	if err != nil || done.State != managed.StateCompleted || done.SuspendedAt != nil || done.WaitExpiresAt != nil {
		t.Fatalf("unexpected completed state: %+v err=%v", done, err)
	}
	mu.Lock()
	ranCopy := slices.Clone(executedNodes)
	mu.Unlock()
	if !slices.Equal(ranCopy, []string{"sibling", "merge"}) {
		t.Fatalf("expected sibling ran once and merge ran on wake, got %v", ranCopy)
	}

	// Test wait expiry -> transitions waiting run to failed ("wait_expired") and cancels child task.
	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "auto-expire-1", Domain: managed.DomainAutomation, ClusterID: "e2b-auto",
		WaitTimeoutSeconds: 1,
		Nodes:              []managed.NodeSpec{{ID: "child", ChildTask: &managed.ChildTaskSpec{FlowID: "flow-child"}}},
	})
	_, _ = orch.ProcessOne(t.Context())
	expCount, err := orch.ExpireWaitingRuns(t.Context(), time.Now().UTC().Add(5*time.Second))
	if err != nil || expCount != 1 {
		t.Fatalf("ExpireWaitingRuns = %d err=%v", expCount, err)
	}
	expiredRec, _ := orch.GetRun(t.Context(), "ws", "auto-expire-1")
	if expiredRec.State != managed.StateFailed || expiredRec.ErrorMessage != "wait_expired" {
		t.Fatalf("expected failed/wait_expired, got %+v", expiredRec)
	}
	dispatcher.mu.Lock()
	defer dispatcher.mu.Unlock()
	if len(dispatcher.canceled) != 1 || dispatcher.canceled[0] != "child-task-2" {
		t.Fatalf("expected expired wait to cascade cancel child-task-2, got %v", dispatcher.canceled)
	}
}
