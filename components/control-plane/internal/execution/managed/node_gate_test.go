package managed_test

import (
	"encoding/base64"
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

func TestUnitGateRepairLoopAndHumanApprovalPauseResume(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var cmdCalls []string
	gateAttempts := 0
	var pausedIDs, deletedIDs []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-gate-1", TemplateID: "tpl"})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-gate-1/pause":
			mu.Lock()
			pausedIDs = append(pausedIDs, "sbx-gate-1")
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sbx-gate-1":
			mu.Lock()
			deletedIDs = append(deletedIDs, "sbx-gate-1")
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-gate-1/connect":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-gate-1", TemplateID: "tpl"})
		case r.URL.Path == "/process.Process/Start":
			buf := make([]byte, 8192)
			n, _ := r.Body.Read(buf)
			var req e2bclient.StartProcessRequest
			if n > 5 {
				_ = json.Unmarshal(buf[5:n], &req)
			}
			mu.Lock()
			cmdCalls = append(cmdCalls, req.Process.Cmd)
			exitCode := 0
			out := "ok\n"
			if req.Process.Cmd == "sh" {
				gateAttempts++
				if gateAttempts == 1 {
					exitCode = 1
					out = "FAIL TestBroken\n"
				}
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 88}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(out)}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": exitCode, "exited": true}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-pausable", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{APIURL: srv.URL, SandboxDomain: "e2b.local", DataScheme: "http", DataProxyAddr: srv.Listener.Addr().String(), Capabilities: e2bclient.Capabilities{SupportsPauseResume: true}},
	})
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: managed.NewMemoryStore(),
		Blobs: transcriptstore.NewMemoryBlobSink(),
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-gate-approval", Domain: managed.DomainTask, ClusterID: "e2b-pausable",
		Nodes: []managed.NodeSpec{{
			ID:              "impl",
			CommandOverride: []string{"echo", "turn"},
			GateCommand:     []string{"sh", "-c", "go test ./..."},
			MaxGateRepairs:  1,
			AwaitApproval:   true,
		}},
	})
	if err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}

	// First run: turn 1 fails gate -> repair turn 2 passes gate -> parks waiting for human approval.
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("first ProcessOne: %v", err)
	}
	waiting, _ := orch.GetRun(t.Context(), "ws", "run-gate-approval")
	if waiting.State != managed.StateWaiting || waiting.SandboxID != "sbx-gate-1" {
		t.Fatalf("expected waiting with paused sandbox, got %#v", waiting)
	}

	// Resume with human approval completes the run cleanly.
	if _, _, err := orch.ResumeWithInput(t.Context(), "ws", "run-gate-approval", "approved"); err != nil {
		t.Fatalf("ResumeWithInput: %v", err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("resumed ProcessOne: %v", err)
	}
	done, _ := orch.GetRun(t.Context(), "ws", "run-gate-approval")
	if done.State != managed.StateCompleted {
		t.Fatalf("expected completed run after approval, got %#v", done)
	}
	mu.Lock()
	defer mu.Unlock()
	if gateAttempts < 2 || len(pausedIDs) != 1 || len(deletedIDs) == 0 || len(cmdCalls) < 4 {
		t.Fatalf("gateAttempts=%d paused=%v deleted=%v cmds=%v", gateAttempts, pausedIDs, deletedIDs, cmdCalls)
	}
}

func TestParkWithoutPauseResetsStaleShimPIDAcrossSandboxIncarnations(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	createSeq := 0
	connectProcessCalls := 0
	var createdIDs []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			mu.Lock()
			createSeq++
			id := "sbx-inc-" + string(rune('0'+createSeq))
			createdIDs = append(createdIDs, id)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: id, TemplateID: "tpl"})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-inc-1/connect":
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/process.Process/Connect" || r.URL.Path == "/process.Process/SendInput":
			mu.Lock()
			connectProcessCalls++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "not_found", "message": "process with pid 48 not found"})
		case r.URL.Path == "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 48}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte("ok\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-nopause", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{APIURL: srv.URL, SandboxDomain: "e2b.local", DataScheme: "http", DataProxyAddr: srv.Listener.Addr().String()},
	})
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: managed.NewMemoryStore(),
		Blobs: transcriptstore.NewMemoryBlobSink(),
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-nopause-park", Domain: managed.DomainAutomation, ClusterID: "e2b-nopause",
		Nodes: []managed.NodeSpec{
			{ID: "plan", CommandOverride: []string{"echo", "plan"}, AwaitApproval: true},
			{ID: "execute", DependsOn: []string{"plan"}, CommandOverride: []string{"echo", "exec"}},
		},
	})
	if err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}

	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("first ProcessOne: %v", err)
	}
	waiting, _ := orch.GetRun(t.Context(), "ws", "run-nopause-park")
	if waiting.State != managed.StateWaiting || waiting.SandboxID != "" || waiting.ShimPID != 0 || waiting.SandboxIncarnation != 1 {
		t.Fatalf("expected cleared idle sandbox + shimPID=0 on park, got %#v", waiting)
	}

	if _, _, err := orch.ResumeWithInput(t.Context(), "ws", "run-nopause-park", "go"); err != nil {
		t.Fatalf("ResumeWithInput: %v", err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("resumed ProcessOne: %v", err)
	}
	done, _ := orch.GetRun(t.Context(), "ws", "run-nopause-park")
	if done.State != managed.StateCompleted || done.SandboxIncarnation != 2 || done.SandboxID != "sbx-inc-2" {
		t.Fatalf("expected completed run on incarnation 2 / sbx-inc-2, got %#v", done)
	}
	mu.Lock()
	defer mu.Unlock()
	if connectProcessCalls != 0 || len(createdIDs) != 2 {
		t.Fatalf("unexpected connectProcessCalls=%d created=%v", connectProcessCalls, createdIDs)
	}
}

func TestUnitGateInjectsGitCLIEnvAndRedactsFailureOutput(t *testing.T) {
	t.Parallel()

	const gheToken = "ghp_unit_gate_secret_token_99"
	var mu sync.Mutex
	var capturedGateEnvs map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-git-gate", TemplateID: "tpl"})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sbx-git-gate/connect":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-git-gate", TemplateID: "tpl"})
		case r.URL.Path == "/process.Process/Start":
			buf := make([]byte, 8192)
			n, _ := r.Body.Read(buf)
			var req e2bclient.StartProcessRequest
			if n > 5 {
				_ = json.Unmarshal(buf[5:n], &req)
			}
			exitCode := 0
			out := "ok\n"
			if req.Process.Cmd == "sh" {
				mu.Lock()
				capturedGateEnvs = req.Process.Envs
				mu.Unlock()
				exitCode = 1
				out = "gh failed with token " + gheToken + "\n"
			}
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 99}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(out)}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": exitCode, "exited": true}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-git-gate", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{APIURL: srv.URL, SandboxDomain: "e2b.local", DataScheme: "http", DataProxyAddr: srv.Listener.Addr().String()},
	})
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: managed.NewMemoryStore(),
		Blobs: transcriptstore.NewMemoryBlobSink(),
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, err = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-git-gate", Domain: managed.DomainTask, ClusterID: "e2b-git-gate",
		Git: &managed.GitSpec{
			Provider:   "github",
			BaseURL:    "https://ghe.corp.internal",
			APIBaseURL: "https://ghe.corp.internal/api/v3",
			AuthHeader: "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+gheToken)),
		},
		Nodes: []managed.NodeSpec{{
			ID:              "deliver",
			CommandOverride: []string{"echo", "ok"},
			GateCommand:     []string{"sh", "-c", "gh pr checks --watch"},
			MaxGateRepairs:  0,
		}},
	})
	if err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	_, _ = orch.ProcessOne(t.Context())

	done, err := orch.GetRun(t.Context(), "ws", "run-git-gate")
	if err != nil || done.State != managed.StateFailed {
		t.Fatalf("expected failed run, got %#v err=%v", done, err)
	}
	if strings.Contains(done.ErrorMessage, gheToken) || !strings.Contains(done.ErrorMessage, "[REDACTED]") {
		t.Fatalf("gate failure error leaked or missed redaction: %q", done.ErrorMessage)
	}
	mu.Lock()
	defer mu.Unlock()
	if capturedGateEnvs["GH_HOST"] != "ghe.corp.internal" || capturedGateEnvs["GH_ENTERPRISE_TOKEN"] != gheToken {
		t.Fatalf("unit gate missing GitHub Enterprise env: %#v", capturedGateEnvs)
	}
	if capturedGateEnvs["GH_TOKEN"] != "" {
		t.Fatalf("self-hosted GHE must not inject public GH_TOKEN: %#v", capturedGateEnvs)
	}
}
