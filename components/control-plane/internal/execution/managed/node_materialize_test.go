package managed_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func buildTestZipArchive(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestRunACPNodeMaterializesSkillsMCPAndLarkCLIRedactingSecrets(t *testing.T) {
	t.Parallel()

	skillZip, skillDigest := buildTestZipArchive(t, map[string]string{"SKILL.md": "# Skill Body\n"})
	cliZip, cliDigest := buildTestZipArchive(t, map[string]string{"mytool": "#!/bin/sh\necho ok\n"})

	var capAuth string
	capSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/" + skillDigest:
			_, _ = w.Write(skillZip)
		case "/" + cliDigest:
			_, _ = w.Write(cliZip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer capSrv.Close()

	var mu sync.Mutex
	uploaded := map[string]string{}
	var capturedStart e2bclient.StartProcessRequest
	var seenMCPCount int
	var shellCmds []string

	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			if gotUser := r.URL.Query().Get("username"); gotUser != "fusion" {
				t.Errorf("expected DefaultUser username=fusion on /files, got %q", gotUser)
			}
			captureUploadedFile(r, &mu, uploaded)
			w.WriteHeader(http.StatusOK)
		case "/process.Process/Start":
			raw, _ := ioReadEnvelopeBody(r)
			var req e2bclient.StartProcessRequest
			_ = json.Unmarshal(raw, &req)
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			if req.Process.Cmd == "sh" && len(req.Process.Args) >= 2 && req.Process.Args[0] == "-c" {
				mu.Lock()
				shellCmds = append(shellCmds, req.Process.Args[1])
				mu.Unlock()
				writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
				return
			}
			mu.Lock()
			capturedStart = req
			mu.Unlock()
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 55}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-mat"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-mat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"leaked dl-tok-secret mcp-hdr-secret lark-lease-secret"}}}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		case "/process.Process/SendInput":
			var inReq struct {
				Input struct {
					Stdin []byte `json:"stdin"`
				} `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&inReq)
			if strings.Contains(string(inReq.Input.Stdin), `"method":"session/new"`) {
				var msg struct {
					Params struct {
						MCPServers []any `json:"mcpServers"`
					} `json:"params"`
				}
				_ = json.Unmarshal(inReq.Input.Stdin, &msg)
				mu.Lock()
				seenMCPCount = len(msg.Params.MCPServers)
				mu.Unlock()
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer acpSrv.Close()

	client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: acpSrv.URL, DefaultUser: "fusion"})
	store := managed.NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: "run-mat", Domain: managed.DomainAutomation, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}}})
	blobs := transcriptstore.NewMemoryBlobSink()

	res, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client: client, Target: e2bclient.EnvdTarget{DirectURL: acpSrv.URL},
		BlobSink: blobs, IndexStore: store, Live: managed.NewLiveHub(8),
		WorkspaceID: "ws", RunID: "run-mat", Attempt: 1, WriterEpoch: 1,
		Node: managed.NodeSpec{
			ID: "n1", RuntimeID: "pi", WorkDir: "/work/app", Prompt: "run with skills",
			Materialize: &managed.NodeMaterializationSpec{
				Packages: []managed.SkillPackageSpec{
					{Kind: "skill", Name: "go-test", Digest: skillDigest, DownloadURL: capSrv.URL + "/" + skillDigest, DownloadToken: "dl-tok-secret"},
					{Kind: "cli", Name: "mytool", Digest: cliDigest, DownloadURL: capSrv.URL + "/" + cliDigest, DownloadToken: "dl-tok-secret"},
				},
				MCPServers: []managed.MCPServerSpec{
					{Name: "github", Type: "http", URL: "https://mcp.internal/gh", Headers: map[string]string{"X-Api-Key": "mcp-hdr-secret"}},
				},
				LarkCLI: []agentbotv1.LarkCLIConnection{
					{ID: "conn-9", Provider: "lark", Token: "lark-lease-secret"},
				},
			},
		},
	})
	if err != nil || res.ACPSessionID != "s-mat" {
		t.Fatalf("RunACPNode = %#v err=%v", res, err)
	}
	if capAuth != "Bearer dl-tok-secret" {
		t.Fatalf("expected control-plane fetch Bearer header, got %q", capAuth)
	}

	mu.Lock()
	defer mu.Unlock()
	if uploaded["/work/app/.agents/skills/go-test/SKILL.md"] != "# Skill Body\n" ||
		uploaded["/work/app/.claude/skills/go-test/SKILL.md"] != "# Skill Body\n" ||
		!strings.Contains(uploaded["/tmp/fusion-runtime/run-mat/n1/mcp.json"], "mcp.internal/gh") ||
		uploaded["/tmp/fusion-runtime/run-mat/n1/bin/mytool"] == "" {
		t.Fatalf("unexpected staged files: %#v", uploaded)
	}
	if seenMCPCount != 1 {
		t.Fatalf("expected session/new mcpServers len=1, got %d", seenMCPCount)
	}
	if !strings.Contains(capturedStart.Process.Envs["PATH"], "/tmp/fusion-runtime/run-mat/n1/bin:") ||
		capturedStart.Process.Envs["FUSION_LARK_CLI_CONNECTION_ID"] != "conn-9" ||
		!strings.Contains(capturedStart.Process.Envs["FUSION_LARK_CLI_CONNECTIONS"], "lark-lease-secret") {
		t.Fatalf("unexpected materialized envs: %#v", capturedStart.Process.Envs)
	}
	if len(shellCmds) < 2 || !strings.Contains(shellCmds[len(shellCmds)-1], "rm -rf") {
		t.Fatalf("expected chmod + cleanup commands, got %#v", shellCmds)
	}

	segs, _ := store.ListSegments(t.Context(), "ws", "run-mat", "n1", 1)
	var replayed strings.Builder
	_ = transcriptstore.Replay(t.Context(), blobs, segs, 1, 0, func(rec transcriptstore.EventRecord) error {
		replayed.Write(rec.Payload)
		return nil
	})
	transcript := replayed.String()
	for _, secret := range []string{"dl-tok-secret", "mcp-hdr-secret", "lark-lease-secret"} {
		if strings.Contains(transcript, secret) {
			t.Fatalf("secret %q leaked into S3 transcript: %s", secret, transcript)
		}
	}
}

func TestRunACPNodeRejectsTraversalSkillZip(t *testing.T) {
	t.Parallel()

	badZip, digest := buildTestZipArchive(t, map[string]string{"../../etc/passwd": "pwn"})
	capSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(badZip)
	}))
	defer capSrv.Close()

	client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: capSrv.URL})
	store := managed.NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: "run-badzip", Domain: managed.DomainAutomation, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}}})

	_, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client: client, Target: e2bclient.EnvdTarget{DirectURL: capSrv.URL},
		BlobSink: transcriptstore.NewMemoryBlobSink(), IndexStore: store,
		WorkspaceID: "ws", RunID: "run-badzip", Attempt: 1, WriterEpoch: 1,
		Node: managed.NodeSpec{
			ID: "n1", RuntimeID: "pi",
			Materialize: &managed.NodeMaterializationSpec{
				Packages: []managed.SkillPackageSpec{{Kind: "skill", Name: "evil", Digest: digest, DownloadURL: capSrv.URL + "/" + digest}},
			},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid zip entry path") {
		t.Fatalf("expected invalid zip entry path error, got %v", err)
	}
}

func ioReadEnvelopeBody(r *http.Request) ([]byte, error) {
	var all bytes.Buffer
	_, _ = all.ReadFrom(r.Body)
	raw := all.Bytes()
	if len(raw) > 5 {
		return raw[5:], nil
	}
	return raw, nil
}

func TestRunACPNodeCachesVerifiedPackagesByTokenAndBundlesMultiFileSkills(t *testing.T) {
	t.Parallel()

	multiZip, multiDigest := buildTestZipArchive(t, map[string]string{
		"SKILL.md":       "# Multi Skill\n",
		"scripts/run.sh": "#!/bin/sh\necho hi\n",
		"refs/guide.md":  "guide",
	})
	var fetchCount atomic.Int32
	capSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetchCount.Add(1)
		if r.Header.Get("Authorization") == "Bearer tok-forbidden" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_, _ = w.Write(multiZip)
	}))
	defer capSrv.Close()

	var mu sync.Mutex
	fileUploads := map[string][]byte{}
	var shellCmds []string
	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			mr, _ := r.MultipartReader()
			part, _ := mr.NextPart()
			data, _ := io.ReadAll(part)
			_ = part.Close()
			mu.Lock()
			fileUploads[r.URL.Query().Get("path")] = data
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case "/process.Process/Start":
			raw, _ := ioReadEnvelopeBody(r)
			var req e2bclient.StartProcessRequest
			_ = json.Unmarshal(raw, &req)
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			if req.Process.Cmd == "sh" && len(req.Process.Args) >= 2 && req.Process.Args[0] == "-c" {
				mu.Lock()
				shellCmds = append(shellCmds, req.Process.Args[1])
				mu.Unlock()
				writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
				return
			}
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 77}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-bundle"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer acpSrv.Close()

	client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: acpSrv.URL})
	store := managed.NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: "run-bundle", Domain: managed.DomainAutomation, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}, {ID: "n2"}}})

	runNode := func(nodeID, token string) error {
		_, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
			Client: client, Target: e2bclient.EnvdTarget{DirectURL: acpSrv.URL},
			BlobSink: transcriptstore.NewMemoryBlobSink(), IndexStore: store, Live: managed.NewLiveHub(4),
			WorkspaceID: "ws", RunID: "run-bundle", Attempt: 1, WriterEpoch: 1,
			Node: managed.NodeSpec{
				ID: nodeID, RuntimeID: "pi", WorkDir: "/work/app", Prompt: "ok",
				Materialize: &managed.NodeMaterializationSpec{
					Packages: []managed.SkillPackageSpec{{
						Kind: "skill", Name: "multi", Digest: multiDigest,
						DownloadURL: capSrv.URL + "/pkg.zip", DownloadToken: token,
					}},
				},
			},
		})
		return err
	}

	if err := runNode("n1", "tok-valid"); err != nil {
		t.Fatalf("runNode n1: %v", err)
	}
	// Second run with same (URL, token, digest) must hit the cache and avoid re-fetching HTTP.
	if err := runNode("n2", "tok-valid"); err != nil {
		t.Fatalf("runNode n2 cache hit: %v", err)
	}
	if fetchCount.Load() != 1 {
		t.Fatalf("expected 1 HTTP fetch after cache hit, got %d", fetchCount.Load())
	}
	// Different bearer token must not hit cached response from tok-valid.
	if err := runNode("n1", "tok-forbidden"); err == nil || fetchCount.Load() != 2 {
		t.Fatalf("expected different token to bypass cache and receive 403, fetches=%d err=%v", fetchCount.Load(), err)
	}

	mu.Lock()
	defer mu.Unlock()
	tarBytes, ok := fileUploads["/tmp/fusion-runtime/run-bundle/n1/.pkg-multi.tar.gz"]
	if !ok {
		t.Fatalf("expected single tarball upload for multi-file package, uploads=%v", keysOf(fileUploads))
	}
	tarEntries, tarModes := readTarGzEntries(t, tarBytes)
	for _, wantPath := range []string{
		".agents/skills/multi/SKILL.md",
		".agents/skills/multi/scripts/run.sh",
		".agents/skills/multi/refs/guide.md",
		".claude/skills/multi/SKILL.md",
		".claude/skills/multi/scripts/run.sh",
		".claude/skills/multi/refs/guide.md",
	} {
		if _, found := tarEntries[wantPath]; !found {
			t.Fatalf("missing tar entry %q in %v", wantPath, keysOf(tarEntries))
		}
	}
	if tarModes[".agents/skills/multi/scripts/run.sh"] != 0o755 || tarModes[".claude/skills/multi/scripts/run.sh"] != 0o755 {
		t.Fatalf("expected script tar mode 0755, got %#o / %#o", tarModes[".agents/skills/multi/scripts/run.sh"], tarModes[".claude/skills/multi/scripts/run.sh"])
	}
	if tarModes[".agents/skills/multi/SKILL.md"] != 0o644 || tarModes[".agents/skills/multi/refs/guide.md"] != 0o644 {
		t.Fatalf("expected doc tar mode 0644, got %#o / %#o", tarModes[".agents/skills/multi/SKILL.md"], tarModes[".agents/skills/multi/refs/guide.md"])
	}
	if !strings.Contains(strings.Join(shellCmds, "\n"), "tar -xzf") {
		t.Fatalf("expected tar -xzf command, got %v", shellCmds)
	}
}

func readTarGzEntries(t *testing.T, raw []byte) (map[string]string, map[string]int64) {
	t.Helper()
	gzr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer func() { _ = gzr.Close() }()
	tr := tar.NewReader(gzr)
	out := make(map[string]string)
	modes := make(map[string]int64)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return out, modes
		}
		if err != nil {
			t.Fatalf("tar.Next: %v", err)
		}
		data, _ := io.ReadAll(tr)
		out[hdr.Name] = string(data)
		modes[hdr.Name] = hdr.Mode
	}
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestRunACPNodeStrictModeBlocksUnmanagedMCPAuthHeaders(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	store := managed.NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: "run-strict", Domain: managed.DomainAutomation, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}}})

	_, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client: client, Target: e2bclient.EnvdTarget{DirectURL: srv.URL},
		BlobSink: transcriptstore.NewMemoryBlobSink(), IndexStore: store,
		WorkspaceID: "ws", RunID: "run-strict", Attempt: 1, WriterEpoch: 1,
		StrictMCPAuthHeaders: true,
		Node: managed.NodeSpec{
			ID: "n1", RuntimeID: "pi",
			Materialize: &managed.NodeMaterializationSpec{
				MCPServers: []managed.MCPServerSpec{
					{Name: "ext-api", Type: "http", URL: "https://external.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer raw-leak"}},
				},
			},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "unmanaged auth header") {
		t.Fatalf("expected unmanaged auth header error in strict mode, got %v", err)
	}
}

func TestRunACPNodeAllowsMCPGatewayPasetoLeaseInStrictMode(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	gatewayURL := "http://fusion-mcp-gateway.fusion.svc:8080/mcp/" + strings.Repeat("a1", 32)
	runCase := func(name, authHeader string) error {
		client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
		store := managed.NewMemoryStore()
		_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: name, Domain: managed.DomainAutomation, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}}})
		_, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
			Client: client, Target: e2bclient.EnvdTarget{DirectURL: srv.URL},
			BlobSink: transcriptstore.NewMemoryBlobSink(), IndexStore: store,
			WorkspaceID: "ws", RunID: name, Attempt: 1, WriterEpoch: 1,
			StrictMCPAuthHeaders: true,
			Node: managed.NodeSpec{
				ID: "n1", RuntimeID: "pi",
				Materialize: &managed.NodeMaterializationSpec{
					MCPServers: []managed.MCPServerSpec{
						{Name: "maas-admin-openapi", Type: "http", URL: gatewayURL, Headers: map[string]string{"Authorization": authHeader}},
					},
				},
			},
		})
		return err
	}

	if err := runCase("run-gw-v4", "Bearer v4.local.test-token"); err != nil && strings.Contains(err.Error(), "unmanaged auth header") {
		t.Fatalf("expected MCP gateway v4 lease to be allowed in strict mode, got %v", err)
	}
	if err := runCase("run-gw-raw", "Bearer sk-plaintext"); err == nil || !strings.Contains(err.Error(), "unmanaged auth header") {
		t.Fatalf("expected raw plaintext bearer on MCP gateway URL to be rejected, got %v", err)
	}
}
