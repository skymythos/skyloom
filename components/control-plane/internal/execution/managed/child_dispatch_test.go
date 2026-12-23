package managed_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type fakeChildDispatcher struct {
	mu       sync.Mutex
	created  []managed.ChildTaskSpec
	canceled []string
}

func (f *fakeChildDispatcher) CreateChildTask(_ context.Context, _ string, _ string, spec managed.ChildTaskSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, spec)
	return "child-task-101", nil
}

func (f *fakeChildDispatcher) CancelChildTask(_ context.Context, _ string, childTaskID, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, childTaskID)
	return nil
}

func TestChildTaskDispatchInjectsResultDownstreamAndCascadesCancel(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-parent", TemplateID: "tpl-auto"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-auto", DefaultTemplate: "tpl-auto", ClientConfig: e2bclient.Config{APIURL: srv.URL},
	})
	dispatcher := &fakeChildDispatcher{}
	var seenDownstreamPrompt string

	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:            pool,
		Store:           managed.NewMemoryStore(),
		Blobs:           transcriptstore.NewMemoryBlobSink(),
		ChildDispatcher: dispatcher,
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			seenDownstreamPrompt = node.Prompt
			return managed.NodeResult{NodeID: node.ID, State: string(managed.StateCompleted), OutputText: "summary"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "auto-run-1", Domain: managed.DomainAutomation, ClusterID: "e2b-auto",
		Nodes: []managed.NodeSpec{
			{ID: "dispatch", Prompt: "build svc", ChildTask: &managed.ChildTaskSpec{FlowID: "flow-build", Title: "Build"}},
			{ID: "summarize", DependsOn: []string{"dispatch"}, Prompt: "summarize changes"},
		},
	})
	if err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}

	// First pass creates child task and parks parent waiting.
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("first ProcessOne: %v", err)
	}
	waiting, _ := orch.GetRun(t.Context(), "ws", "auto-run-1")
	if waiting.State != managed.StateWaiting {
		t.Fatalf("expected StateWaiting after child dispatch, got %#v", waiting)
	}

	// Completing child task wakes parent; downstream node receives child JSON output.
	if _, woke, err := orch.WakeChildTask(t.Context(), "child-task-101", managed.InvocationCompleted, []byte(`{"pr":"https://git/1"}`)); err != nil || !woke {
		t.Fatalf("WakeChildTask = woke=%v err=%v", woke, err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("resumed ProcessOne: %v", err)
	}
	done, _ := orch.GetRun(t.Context(), "ws", "auto-run-1")
	if done.State != managed.StateCompleted || !strings.Contains(seenDownstreamPrompt, `{"pr":"https://git/1"}`) {
		t.Fatalf("expected downstream prompt injection & completed state, got state=%s prompt=%q", done.State, seenDownstreamPrompt)
	}

	// Cascading cancel cancels pending child tasks.
	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "auto-run-cancel", Domain: managed.DomainAutomation, ClusterID: "e2b-auto",
		Nodes: []managed.NodeSpec{{ID: "dispatch", ChildTask: &managed.ChildTaskSpec{FlowID: "flow-build"}}},
	})
	_, _ = orch.ProcessOne(t.Context())
	if _, err := orch.CancelRun(t.Context(), "ws", "auto-run-cancel", "parent canceled"); err != nil {
		t.Fatalf("CancelRun: %v", err)
	}
	dispatcher.mu.Lock()
	defer dispatcher.mu.Unlock()
	if len(dispatcher.created) != 2 || len(dispatcher.canceled) != 1 || dispatcher.canceled[0] != "child-task-101" {
		t.Fatalf("unexpected created=%v canceled=%v", dispatcher.created, dispatcher.canceled)
	}
}
