package managed_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestGitGovernorIsolationDiffBundleAndProtectedBranch(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var cmds [][]string
	var envsList []map[string]string
	bundleBytes := []byte("BUNDLE-V2-BYTES")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/files" && r.Method == http.MethodGet:
			_, _ = w.Write(bundleBytes)
		case r.URL.Path == "/process.Process/Start":
			var req e2bclient.StartProcessRequest
			raw := make([]byte, 8192)
			n, _ := r.Body.Read(raw)
			if n > 5 {
				_ = json.Unmarshal(raw[5:n], &req)
			}
			mu.Lock()
			cmds = append(cmds, append([]string{req.Process.Cmd}, req.Process.Args...))
			envsList = append(envsList, req.Process.Envs)
			mu.Unlock()

			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			out := ""
			if len(req.Process.Args) > 0 {
				switch req.Process.Args[0] {
				case "rev-parse":
					out = "abc123def\n"
				case "status":
					out = "M README.md\n"
				case "diff":
					out = "diff --git a/README.md b/README.md\n"
				}
			}
			if out != "" {
				writeGovFrame(w, map[string]any{"data": map[string]any{"stdout": []byte(out)}})
			}
			writeGovFrame(w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	blobs := transcriptstore.NewMemoryBlobSink()
	gov := managed.NewGitGovernor(client, e2bclient.EnvdTarget{DirectURL: srv.URL}, blobs)

	err = gov.CloneAndCheckout(t.Context(), managed.GitSpec{
		RepositoryURL: "https://git.example/org/app.git",
		BaseBranch:    "main",
		BaseRevision:  "deadbeef",
		AuthHeader:    "Bearer gh-token-123",
	})
	if err != nil {
		t.Fatalf("CloneAndCheckout: %v", err)
	}

	diff, err := gov.ReadDiff(t.Context(), "/workspace/repo", "deadbeef")
	if err != nil || diff.HeadSHA != "abc123def" || !strings.Contains(string(diff.Patch), "diff --git") {
		t.Fatalf("ReadDiff = %#v err=%v", diff, err)
	}

	n, err := gov.UploadBundle(t.Context(), "/workspace/repo", "deadbeef..HEAD", "bundles/task-42.bundle")
	if err != nil || n != len(bundleBytes) {
		t.Fatalf("UploadBundle n=%d err=%v", n, err)
	}

	if _, err := gov.ControlledPush(t.Context(), managed.GitSpec{BaseBranch: "main", TargetBranch: "main"}, "42"); !errors.Is(err, managed.ErrBranchProtected) {
		t.Fatalf("expected ErrBranchProtected pushing to main, got %v", err)
	}
	pushed, err := gov.ControlledPush(t.Context(), managed.GitSpec{BaseBranch: "main", AuthHeader: "Bearer gh-token-123"}, "42")
	if err != nil || pushed != "fusion/task-42@abc123def" {
		t.Fatalf("ControlledPush = %q err=%v", pushed, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(envsList) == 0 || envsList[0]["GIT_CONFIG_KEY_0"] != "http.https://git.example/org/app.git.extraHeader" || envsList[0]["GIT_CONFIG_VALUE_0"] != "Authorization: Bearer gh-token-123" {
		t.Fatalf("expected ephemeral GIT_CONFIG http.extraHeader on clone, got %#v", envsList)
	}
}

func writeGovFrame(w http.ResponseWriter, event map[string]any) {
	raw, _ := json.Marshal(map[string]any{"event": event})
	frame, _ := e2bclient.EncodeConnectFrame(0x00, raw)
	_, _ = w.Write(frame)
}
