package managed_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestResolveContainedSandboxPath(t *testing.T) {
	t.Parallel()

	invalid := []string{
		"",
		".",
		"..",
		"../secret",
		"../../tmp/fusion-runtime/mcp.json",
		"/etc/passwd",
		"/tmp/fusion-runtime/run-1/n1/mcp.json",
		`..\..\etc\passwd`,
		"/workspace/repo",
	}
	for _, raw := range invalid {
		if _, _, err := managed.ResolveContainedSandboxPath("/workspace/repo", raw); err == nil {
			t.Fatalf("expected error for escaping path %q", raw)
		}
	}
	rel, abs, err := managed.ResolveContainedSandboxPath("/workspace/repo/", "src/main.go")
	if err != nil || rel != "src/main.go" || abs != "/workspace/repo/src/main.go" {
		t.Fatalf("relative resolved = (%q, %q, %v)", rel, abs, err)
	}
	rel, abs, err = managed.ResolveContainedSandboxPath("/workspace/repo", "/workspace/repo/dist/app.bin")
	if err != nil || rel != "dist/app.bin" || abs != "/workspace/repo/dist/app.bin" {
		t.Fatalf("contained absolute resolved = (%q, %q, %v)", rel, abs, err)
	}
}

func TestNodeGateAndGitGovernorRejectEscapingPaths(t *testing.T) {
	t.Parallel()

	filesRead := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sandboxes":
			if r.Method == http.MethodPost {
				_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-sec", TemplateID: "tpl"})
				return
			}
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case "/files":
			filesRead++
			_, _ = w.Write([]byte("secret-should-not-be-read"))
		case "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 9}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte("ok\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	blobs := transcriptstore.NewMemoryBlobSink()
	gov := managed.NewGitGovernor(client, e2bclient.EnvdTarget{DirectURL: srv.URL}, blobs)
	refs, err := gov.UploadLargeOutputsPresigned(t.Context(), "/workspace/repo", "ws", "run", "n1", []string{"/etc/passwd", "../escape"})
	if err != nil || len(refs) != 0 || filesRead != 0 {
		t.Fatalf("expected escaping artifact paths skipped without reading files, refs=%#v filesRead=%d err=%v", refs, filesRead, err)
	}

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c-sec", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{APIURL: srv.URL, SandboxDomain: "e2b.local", DataScheme: "http", DataProxyAddr: srv.Listener.Addr().String()},
	})
	orch, _ := managed.NewOrchestrator(managed.Config{Pool: pool, Store: managed.NewMemoryStore(), Blobs: blobs})
	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-gate-escape", Domain: managed.DomainTask, ClusterID: "c-sec",
		Nodes: []managed.NodeSpec{{
			ID:              "n1",
			CommandOverride: []string{"echo", "ok"},
			GateOutputs:     []managed.GateOutputSpec{{Name: "leak", Path: "../../tmp/fusion-runtime/mcp.json", Required: false}},
		}},
	})
	if _, err := orch.ProcessOne(t.Context()); err == nil || filesRead != 0 {
		t.Fatalf("expected orchestrator to reject escaping GateOutput even when Required=false, filesRead=%d err=%v", filesRead, err)
	}
}

func TestMaterializeRejectsSSRFRedirectSecretsAndZipEntryStorm(t *testing.T) {
	t.Parallel()

	skillZip, skillDigest := buildTestZipArchive(t, map[string]string{"SKILL.md": "# ok\n"})
	var targetReached atomic.Bool
	var targetAuth atomic.Value
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetReached.Store(true)
		targetAuth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write(skillZip)
	}))
	defer targetSrv.Close()

	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/to-metadata" {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
			return
		}
		http.Redirect(w, r, targetSrv.URL+"/pkg.zip", http.StatusFound)
	}))
	defer redirSrv.Close()

	envdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer envdSrv.Close()

	client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: envdSrv.URL})
	store := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()

	for _, blocked := range []string{
		"file:///etc/passwd",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.100.100.200/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		redirSrv.URL + "/to-metadata",
	} {
		_, err := runMaterializePkg(t, client, envdSrv.URL, store, blobs, "ssrf", skillDigest, blocked, "tok-secret")
		if err == nil {
			t.Fatalf("expected SSRF URL %q to be rejected", blocked)
		}
	}

	// Cross-host redirect succeeds while stripping caller Authorization header.
	_, _ = runMaterializePkg(t, client, envdSrv.URL, store, blobs, "redir-ok", skillDigest, redirSrv.URL+"/to-target", "tok-secret")
	gotAuth, _ := targetAuth.Load().(string)
	if !targetReached.Load() || gotAuth != "" {
		t.Fatalf("expected cross-host redirect to reach targetSrv with stripped Authorization, reached=%v auth=%q", targetReached.Load(), gotAuth)
	}

	// Zip with >512 entries is rejected.
	stormFiles := make(map[string]string, 513)
	for i := range 513 {
		stormFiles[fmt.Sprintf("f-%03d.txt", i)] = "x"
	}
	stormZip, stormDigest := buildTestZipArchive(t, stormFiles)
	stormSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(stormZip)
	}))
	defer stormSrv.Close()
	if _, err := runMaterializePkg(t, client, envdSrv.URL, store, blobs, "storm", stormDigest, stormSrv.URL+"/storm.zip", ""); err == nil || !strings.Contains(err.Error(), "entry count") {
		t.Fatalf("expected zip entry storm error, got %v", err)
	}
}

func runMaterializePkg(
	t *testing.T,
	client *e2bclient.Client,
	envdURL string,
	store managed.Store,
	blobs transcriptstore.BlobSink,
	runID, digest, dlURL, tok string,
) (managed.NodeResult, error) {
	t.Helper()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: runID, Domain: managed.DomainAutomation, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}}})
	return managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client: client, Target: e2bclient.EnvdTarget{DirectURL: envdURL},
		BlobSink: blobs, IndexStore: store, WorkspaceID: "ws", RunID: runID, Attempt: 1, WriterEpoch: 1,
		Node: managed.NodeSpec{
			ID: "n1", RuntimeID: "pi",
			Materialize: &managed.NodeMaterializationSpec{
				Packages: []managed.SkillPackageSpec{{Kind: "skill", Name: "pkg", Digest: digest, DownloadURL: dlURL, DownloadToken: tok}},
			},
		},
	})
}

func TestRunACPNodeRedactsSecretsInLiveSSEAndOutputText(t *testing.T) {
	t.Parallel()

	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files", "/process.Process/SendInput", "/process.Process/SendSignal":
			w.WriteHeader(http.StatusOK)
		case "/process.Process/Start":
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 19}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-sec"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-sec","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"key=sk-live-secret-key git=Bearer ghp-live-git-token "}}}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer acpSrv.Close()

	client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: acpSrv.URL})
	store := managed.NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: "run-live-redact", Domain: managed.DomainAutomation, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}}})
	blobs := transcriptstore.NewMemoryBlobSink()
	hub := managed.NewLiveHub(16)
	liveCh, cancelSub := hub.Subscribe(t.Context(), "ws", "run-live-redact", 0)
	defer cancelSub()

	res, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client: client, Target: e2bclient.EnvdTarget{DirectURL: acpSrv.URL},
		BlobSink: blobs, IndexStore: store, Live: hub,
		WorkspaceID: "ws", RunID: "run-live-redact", Attempt: 1, WriterEpoch: 1,
		GitAuthHeader: "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:ghp-live-git-token")),
		Node: managed.NodeSpec{
			ID: "n1", RuntimeID: "pi",
			Model: managed.ModelSpec{APIKey: "sk-live-secret-key"},
		},
	})
	if err != nil {
		t.Fatalf("RunACPNode: %v", err)
	}
	hub.DropRun("ws", "run-live-redact")

	var liveText strings.Builder
	for ev := range liveCh {
		liveText.Write(ev.Payload)
	}
	for _, secret := range []string{"sk-live-secret-key", "ghp-live-git-token"} {
		if strings.Contains(liveText.String(), secret) {
			t.Fatalf("secret %q leaked into LiveHub SSE stream: %s", secret, liveText.String())
		}
		if strings.Contains(res.OutputText, secret) {
			t.Fatalf("secret %q leaked into NodeResult.OutputText: %q", secret, res.OutputText)
		}
	}
	if !strings.Contains(liveText.String(), "[REDACTED]") || !strings.Contains(res.OutputText, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in live and OutputText, live=%q out=%q", liveText.String(), res.OutputText)
	}
}
