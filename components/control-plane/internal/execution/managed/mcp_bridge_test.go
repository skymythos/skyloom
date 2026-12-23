package managed_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type stubMCPDispatcher struct {
	mu      sync.Mutex
	created []managed.ChildTaskSpec
}

func (d *stubMCPDispatcher) CreateChildTask(_ context.Context, _, _ string, spec managed.ChildTaskSpec) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.created = append(d.created, spec)
	return "child-task-mcp-1", nil
}

func (d *stubMCPDispatcher) CancelChildTask(_ context.Context, _, _, _ string) error {
	return nil
}

func postMCPRPC(ctx context.Context, t *testing.T, url, bearer string, body any) *http.Response {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST MCP %s: %v", url, err)
	}
	return resp
}

func TestMCPBridgeAuthLifecycleToolsAndParentParkResume(t *testing.T) {
	t.Parallel()

	store := managed.NewMemoryStore()
	dispatcher := &stubMCPDispatcher{}
	var bridge *managed.MCPBridge
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridge.ServeHTTP(w, r)
	}))
	defer mcpSrv.Close()
	bridge = managed.NewMCPBridge(managed.MCPBridgeConfig{InternalBaseURL: mcpSrv.URL, Store: store, Dispatcher: dispatcher})

	// Reject unknown lease tokens and GET requests.
	badResp := postMCPRPC(t.Context(), t, mcpSrv.URL+"/internal/managed-mcp/unknown", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unknown lease, got %d", badResp.StatusCode)
	}

	var mu sync.Mutex
	uploadedFiles := map[string]string{}
	var seenLeaseToken string
	var seenPrompt string
	var dispatched bool

	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/sandboxes" || r.URL.Path == "/v2/sandboxes"):
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodPost && (r.URL.Path == "/sandboxes" || r.URL.Path == "/sandboxes/sbx-mcp/connect"):
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-mcp", TemplateID: "tmpl"})
		case r.URL.Path == "/files":
			captureUploadedFile(r, &mu, uploadedFiles)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/process.Process/SendInput":
			var inReq struct {
				Input struct {
					Stdin []byte `json:"stdin"`
				} `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&inReq)
			if strings.Contains(string(inReq.Input.Stdin), `"method":"session/prompt"`) {
				mu.Lock()
				seenPrompt = string(inReq.Input.Stdin)
				mu.Unlock()
			}
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/process.Process/Start":
			raw, _ := ioReadEnvelopeBody(r)
			var req e2bclient.StartProcessRequest
			_ = json.Unmarshal(raw, &req)
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			if req.Process.Cmd == "sh" {
				writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
				return
			}
			mu.Lock()
			firstDispatch := !dispatched
			dispatched = true
			uploadedMCP := uploadedFiles["/tmp/fusion-runtime/run-mcp/n1/mcp.json"]
			var mcpCfg struct {
				MCPServers map[string]struct {
					URL     string            `json:"url"`
					Headers map[string]string `json:"headers"`
				} `json:"mcpServers"`
			}
			_ = json.Unmarshal([]byte(uploadedMCP), &mcpCfg)
			mu.Unlock()
			if firstDispatch {
				entry := mcpCfg.MCPServers["fusion-managed"]
				tok := strings.TrimPrefix(entry.Headers["Authorization"], "Bearer ")
				mu.Lock()
				seenLeaseToken = tok
				mu.Unlock()

				initResp := postMCPRPC(r.Context(), t, entry.URL, tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
				_ = initResp.Body.Close()
				listResp := postMCPRPC(r.Context(), t, entry.URL, tok, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
				var listRPC struct {
					Result struct {
						Tools []map[string]any `json:"tools"`
					} `json:"result"`
				}
				_ = json.NewDecoder(listResp.Body).Decode(&listRPC)
				_ = listResp.Body.Close()
				if len(listRPC.Result.Tools) != 2 {
					t.Errorf("expected 2 MCP tools, got %d", len(listRPC.Result.Tools))
				}

				createResp := postMCPRPC(r.Context(), t, entry.URL, tok, map[string]any{
					"jsonrpc": "2.0", "id": 3, "method": "tools/call",
					"params": map[string]any{"name": "fusion_create_task", "arguments": map[string]any{"title": "fix api", "prompt": "repair endpoint", "wait": true}},
				})
				_ = createResp.Body.Close()

				getResp := postMCPRPC(r.Context(), t, entry.URL, tok, map[string]any{
					"jsonrpc": "2.0", "id": 4, "method": "tools/call",
					"params": map[string]any{"name": "fusion_get_task", "arguments": map[string]any{"child_task_id": "child-task-mcp-1"}},
				})
				_ = getResp.Body.Close()
			}

			mu.Lock()
			tok := seenLeaseToken
			mu.Unlock()
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 31}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-mcp"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-mcp","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"leaked tok=` + tok + `"}}}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer acpSrv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c1", DefaultTemplate: "tmpl",
		ClientConfig: e2bclient.Config{APIURL: acpSrv.URL, SandboxDomain: "e2b.local", DataProxyAddr: strings.TrimPrefix(acpSrv.URL, "http://"), DataScheme: "http"},
	})
	blobs := transcriptstore.NewMemoryBlobSink()
	orch, _ := managed.NewOrchestrator(managed.Config{
		Pool: pool, Store: store, Blobs: blobs, MCPBridge: bridge,
	})

	if _, err := orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws-mcp", RunID: "run-mcp", Domain: managed.DomainAutomation, ClusterID: "c1",
		Nodes: []managed.NodeSpec{{ID: "n1", RuntimeID: "pi", Prompt: "orchestrate child"}},
	}); err != nil {
		t.Fatalf("SubmitRun: %v", err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("ProcessOne park: %v", err)
	}
	parked, err := orch.GetRun(t.Context(), "ws-mcp", "run-mcp")
	if err != nil || parked.State != managed.StateWaiting {
		t.Fatalf("expected parent run parked in StateWaiting after fusion_create_task(wait=true), got %#v err=%v", parked, err)
	}
	// Verify lease was revoked and token redacted from transcript.
	revokedResp := postMCPRPC(t.Context(), t, mcpSrv.URL+"/internal/managed-mcp/"+seenLeaseToken, seenLeaseToken, map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/list"})
	_ = revokedResp.Body.Close()
	if revokedResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after lease revocation, got %d", revokedResp.StatusCode)
	}
	segs, _ := store.ListSegments(t.Context(), "ws-mcp", "run-mcp", "n1", 1)
	var replayed strings.Builder
	_ = transcriptstore.Replay(t.Context(), blobs, segs, 1, 0, func(rec transcriptstore.EventRecord) error {
		replayed.Write(rec.Payload)
		return nil
	})
	if strings.Contains(replayed.String(), seenLeaseToken) {
		t.Fatalf("expected MCP lease token redacted from transcript, got %s", replayed.String())
	}

	// Complete child task -> WakeChildTask re-queues parent run and injects child output into resumed prompt.
	if _, woke, err := orch.WakeChildTask(t.Context(), "child-task-mcp-1", managed.InvocationCompleted, []byte(`{"pr":42}`)); err != nil || !woke {
		t.Fatalf("WakeChildTask: woke=%v err=%v", woke, err)
	}
	requeued, _ := orch.GetRun(t.Context(), "ws-mcp", "run-mcp")
	if requeued.State != managed.StateQueued {
		t.Fatalf("expected StateQueued after WakeChildTask, got %s", requeued.State)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("ProcessOne resumed: %v", err)
	}
	doneRec, _ := orch.GetRun(t.Context(), "ws-mcp", "run-mcp")
	mu.Lock()
	promptSnapshot := seenPrompt
	mu.Unlock()
	if doneRec.State != managed.StateCompleted || !strings.Contains(promptSnapshot, "child-task-mcp-1") {
		t.Fatalf("expected resumed run completed with child output in prompt, got state=%s prompt=%q", doneRec.State, promptSnapshot)
	}
}

func TestMCPBridgeExpiresLeasesAndSweepsOnMint(t *testing.T) {
	t.Parallel()

	now := time.Unix(1700000000, 0).UTC()
	var bridge *managed.MCPBridge
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridge.ServeHTTP(w, r)
	}))
	defer srv.Close()

	bridge = managed.NewMCPBridge(managed.MCPBridgeConfig{
		InternalBaseURL: srv.URL,
		DefaultTTL:      5 * time.Minute,
		Now:             func() time.Time { return now },
	})
	url1, tok1, err := bridge.MintLease("ws", "run-1", "n1", 1)
	if err != nil {
		t.Fatalf("MintLease 1: %v", err)
	}
	okResp := postMCPRPC(t.Context(), t, url1, tok1, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	_ = okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for active MCP lease, got %d", okResp.StatusCode)
	}

	now = now.Add(6 * time.Minute)
	expResp := postMCPRPC(t.Context(), t, url1, tok1, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	_ = expResp.Body.Close()
	if expResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after MCP lease TTL expiry, got %d", expResp.StatusCode)
	}

	url2, tok2, err := bridge.MintLease("ws", "run-2", "n1", 1)
	if err != nil {
		t.Fatalf("MintLease 2: %v", err)
	}
	okResp2 := postMCPRPC(t.Context(), t, url2, tok2, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"})
	_ = okResp2.Body.Close()
	if okResp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for fresh MCP lease 2, got %d", okResp2.StatusCode)
	}
}

func TestBridgeWithUnsupportedTaskCreationRejectsDirectAndListedTool(t *testing.T) {
	t.Parallel()
	d := &stubMCPDispatcher{}
	bridge := managed.NewMCPBridge(managed.MCPBridgeConfig{InternalBaseURL: "http://local", Store: managed.NewMemoryStore(), Dispatcher: d, DisableTaskCreation: true})
	srv := httptest.NewServer(bridge)
	defer srv.Close()
	url, token, err := bridge.MintLease("ws", "run", "node", 1)
	if err != nil {
		t.Fatal(err)
	}
	url = strings.Replace(url, "http://local", srv.URL, 1)
	for _, method := range []string{"tools/list", "tools/call"} {
		response := postMCPRPC(t.Context(), t, url, token, map[string]any{"id": 1, "jsonrpc": "2.0", "method": method, "params": map[string]any{"name": "fusion_create_task", "arguments": map[string]any{"prompt": "blocked"}}})
		var result struct {
			Result json.RawMessage
			Error  json.RawMessage
		}
		err = json.NewDecoder(response.Body).Decode(&result)
		_ = response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if method == "tools/list" && (!bytes.Contains(result.Result, []byte("fusion_get_task")) || bytes.Contains(result.Result, []byte("fusion_create_task"))) {
			t.Fatal(string(result.Result))
		}
		if method == "tools/call" && len(result.Error) == 0 {
			t.Fatal("unexpected creation")
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.created) > 0 {
		t.Fatal("creation reached dispatcher")
	}
}
