package managedrunner_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestManagedRunnerSecurityPathTraversalAndDurableGitSpec(t *testing.T) {
	t.Parallel()

	var seenDiffCwd string
	var seenReadFilePaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			seenReadFilePaths = append(seenReadFilePaths, r.URL.Query().Get("path"))
			_, _ = w.Write([]byte("custom-repo-file"))
		case "/process.Process/Start":
			buf := make([]byte, 8192)
			n, _ := r.Body.Read(buf)
			var req e2bclient.StartProcessRequest
			if n > 5 {
				_ = json.Unmarshal(buf[5:n], &req)
			}
			if len(req.Process.Args) > 0 && req.Process.Args[0] == "diff" {
				seenDiffCwd = req.Process.Cwd
			}
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			out := "abc123\n"
			if len(req.Process.Args) > 0 && req.Process.Args[0] == "diff" {
				out = "diff --git a/x b/x\n"
			}
			writeRunnerFrame(w, map[string]any{"data": map[string]any{"stdout": []byte(out)}})
			writeRunnerFrame(w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:    "e2b-task-pool",
		ClientConfig: e2bclient.Config{APIURL: srv.URL, SandboxDomain: "e2b.local", DataScheme: "http", DataProxyAddr: strings.TrimPrefix(srv.URL, "http://")},
	})
	orch, _ := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: managed.NewMemoryStore(), Blobs: transcriptstore.NewMemoryBlobSink(),
	})
	if _, err := orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-durable",
		RunID:       "task-durable",
		Domain:      managed.DomainTask,
		ClusterID:   "e2b-task-pool",
		Git: &managed.GitSpec{
			RepositoryURL: "https://git.invalid/org/repo.git",
			BaseRevision:  "deadbeef",
			WorkspacePath: "/workspace/custom-sub",
		},
		Nodes: []managed.NodeSpec{{ID: "main"}},
	}); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}

	// Simulate fresh Client constructed per request via dialRunnerAccess (no in-memory c.gitSpecs).
	freshClient, err := managedrunner.NewClient(managedrunner.ClientConfig{
		Pool: pool, Orchestrator: orch, ClusterID: "e2b-task-pool", SandboxID: "sbx-1",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	for _, badPath := range []string{"../../tmp/fusion-runtime/mcp.json", "/etc/passwd", "/tmp/fusion-runtime/secret"} {
		if _, err := freshClient.ReadStageFile(t.Context(), runnerport.ReadStageFileRequest{
			ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-durable", TaskID: "task-durable"},
			Path:           badPath,
		}); !errors.Is(err, runnerport.ErrInvalidStageFile) {
			t.Fatalf("expected ErrInvalidStageFile for %q, got %v", badPath, err)
		}
	}
	if len(seenReadFilePaths) != 0 {
		t.Fatalf("expected traversal ReadStageFile rejected before calling envd /files, got %v", seenReadFilePaths)
	}

	diff, err := freshClient.ReadTaskDiff(t.Context(), runnerport.ReadTaskDiffRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-durable", TaskID: "task-durable"},
	})
	if err != nil || diff.BaseRevision != "deadbeef" || seenDiffCwd != "/workspace/custom-sub" {
		t.Fatalf("ReadTaskDiff = %#v cwd=%q err=%v", diff, seenDiffCwd, err)
	}
	chunk, err := freshClient.ReadStageFile(t.Context(), runnerport.ReadStageFileRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "ws-durable", TaskID: "task-durable"},
		Path:           "pkg/file.go",
	})
	if err != nil || string(chunk.Content) != "custom-repo-file" || len(seenReadFilePaths) != 1 || seenReadFilePaths[0] != "/workspace/custom-sub/pkg/file.go" {
		t.Fatalf("ReadStageFile = %#v paths=%v err=%v", chunk, seenReadFilePaths, err)
	}
}
