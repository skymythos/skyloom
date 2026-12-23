package managed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestOrchestratorEvictsTransientSpecsOnTerminalStates(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-evict", TemplateID: "tpl"})
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.URL.Path == "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			rawStart, _ := json.Marshal(map[string]any{"event": map[string]any{"start": map[string]any{"pid": 5}}})
			rawEnd, _ := json.Marshal(map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}})
			f1, _ := e2bclient.EncodeConnectFrame(0x00, rawStart)
			f2, _ := e2bclient.EncodeConnectFrame(0x00, rawEnd)
			_, _ = w.Write(f1)
			_, _ = w.Write(f2)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "c-evict",
		DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{
			APIURL:        srv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: strings.TrimPrefix(srv.URL, "http://"),
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	orch, err := NewOrchestrator(Config{
		Pool:  pool,
		Store: NewMemoryStore(),
		Blobs: transcriptstore.NewMemoryBlobSink(),
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			switch node.ID {
			case "wait":
				return NodeResult{NodeID: node.ID, State: string(StateWaiting)}, nil
			case "fail":
				return NodeResult{NodeID: node.ID, State: string(StateFailed)}, errors.New("boom")
			default:
				return NodeResult{NodeID: node.ID, State: string(StateCompleted)}, nil
			}
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	submit := func(runID, nodeID string) {
		if _, err := orch.SubmitRun(t.Context(), RunSpec{
			WorkspaceID: "ws",
			RunID:       runID,
			Domain:      DomainTask,
			ClusterID:   "c-evict",
			Git:         &GitSpec{RepositoryURL: "https://git.invalid/org/r.git", AuthHeader: "Bearer ghp-secret"},
			Nodes:       []NodeSpec{{ID: nodeID, Model: ModelSpec{APIKey: "sk-secret"}}},
		}); err != nil {
			t.Fatalf("SubmitRun %s: %v", runID, err)
		}
	}

	submit("run-wait", "wait")
	submit("run-ok", "ok")
	submit("run-fail", "fail")

	_, _ = orch.ProcessOne(t.Context())
	_, _ = orch.ProcessOne(t.Context())
	_, _ = orch.ProcessOne(t.Context())

	waitRec, _ := orch.GetRun(t.Context(), "ws", "run-wait")
	okRec, _ := orch.GetRun(t.Context(), "ws", "run-ok")
	failRec, _ := orch.GetRun(t.Context(), "ws", "run-fail")
	if waitRec.State != StateWaiting || okRec.State != StateCompleted || failRec.State != StateFailed {
		t.Fatalf("unexpected run states wait=%s(%q) ok=%s(%q) fail=%s(%q)",
			waitRec.State, waitRec.ErrorMessage, okRec.State, okRec.ErrorMessage, failRec.State, failRec.ErrorMessage)
	}

	orch.mu.Lock()
	_, waitPresent := orch.specs[runMapKey("ws", "run-wait")]
	_, okPresent := orch.specs[runMapKey("ws", "run-ok")]
	_, failPresent := orch.specs[runMapKey("ws", "run-fail")]
	orch.mu.Unlock()

	if !waitPresent {
		t.Fatal("expected waiting run to retain transient spec for resume")
	}
	if okPresent || failPresent {
		t.Fatalf("expected terminal runs evicted from o.specs, okPresent=%v failPresent=%v", okPresent, failPresent)
	}
}
