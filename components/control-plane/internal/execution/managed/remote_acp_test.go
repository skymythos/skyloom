package managed_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	acp "github.com/coder/acp-go-sdk"
)

func TestRunACPNodeStreamsS3ZstdLiveHubAndHandlesReconnect(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	uploadedConfigs := map[string]string{}
	eventsCh := make(chan []byte, 8)
	stopHandlers := make(chan struct{})
	sigCh := make(chan struct{}, 4)

	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			captureUploadedFile(r, &mu, uploadedConfigs)
			w.WriteHeader(http.StatusOK)
		case "/process.Process/Start", "/process.Process/Connect":
			streamShimFrames(t, w, r, eventsCh, sigCh, stopHandlers)
		case "/process.Process/SendSignal":
			if !rejectConflictingManagedSelector(r, w) {
				return
			}
			select {
			case sigCh <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusOK)
		case "/process.Process/SendInput":
			if !handleShimInput(r, w, eventsCh) {
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer acpSrv.Close()
	defer close(stopHandlers)

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: acpSrv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	store := managed.NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: "run-acp", Domain: managed.DomainAutomation, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "node-a"}}})
	blobs := transcriptstore.NewMemoryBlobSink()
	hub := managed.NewLiveHub(16)
	liveCh, cancelSub := hub.Subscribe(t.Context(), "ws", "run-acp", 0)
	defer cancelSub()

	var capturedPID uint32
	res, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client:      client,
		Target:      e2bclient.EnvdTarget{DirectURL: acpSrv.URL},
		BlobSink:    blobs,
		IndexStore:  store,
		Live:        hub,
		WorkspaceID: "ws",
		RunID:       "run-acp",
		Attempt:     1,
		WriterEpoch: 1,
		Node: managed.NodeSpec{
			ID:        "node-a",
			RuntimeID: "codex",
			Prompt:    "build",
			Model: managed.ModelSpec{
				RuntimeID: "codex",
				ModelID:   "gpt-5-codex",
				BaseURL:   "https://gateway.invalid/v1",
				Protocol:  agentruntime.ProtocolOpenAIResponses,
				APIKeyEnv: "OPENAI_API_KEY",
				APIKey:    "sk-secret-value",
			},
		},
		OnPID: func(pid uint32) { capturedPID = pid },
	})
	if err != nil {
		t.Fatalf("RunACPNode: %v", err)
	}
	if capturedPID != 777 || res.ACPSessionID != "acp-s-1" || res.OutputText != "chunk-1 done" {
		t.Fatalf("unexpected RunACPNode result: pid=%d res=%#v", capturedPID, res)
	}
	mu.Lock()
	configWritten := uploadedConfigs["/tmp/fusion-runtime/run-acp/node-a/config.toml"]
	mu.Unlock()
	if configWritten == "" || strings.Contains(configWritten, "sk-secret-value") {
		t.Fatalf("expected non-secret config.toml written, got %q", configWritten)
	}
	if len(blobs.Keys()) == 0 {
		t.Fatal("expected at least 1 compressed zstd segment in BlobSink")
	}
	segs, err := store.ListSegments(t.Context(), "ws", "run-acp", "node-a", 1)
	if err != nil || len(segs) != 1 || segs[0].SeqStart != 1 || segs[0].SeqEnd != 6 {
		t.Fatalf("ListSegments = %#v err=%v", segs, err)
	}
	var replayed []transcriptstore.EventRecord
	if err := transcriptstore.Replay(t.Context(), blobs, segs, 1, 0, func(rec transcriptstore.EventRecord) error {
		replayed = append(replayed, rec)
		return nil
	}); err != nil || len(replayed) != 6 {
		t.Fatalf("Replay len=%d err=%v", len(replayed), err)
	}
	if replayed[0].Kind != managed.PromptEventKind || !strings.Contains(string(replayed[0].Payload), `"build"`) || replayed[1].Kind != "acp.frame" {
		t.Fatalf("unexpected replayed prompt/frame sequence: %#v", replayed[:2])
	}
	if ev := <-liveCh; ev.Seq != 1 || ev.WorkspaceID != "ws" || ev.Kind != managed.PromptEventKind {
		t.Fatalf("unexpected live event: %#v", ev)
	}

	archiveInterruptedText(t, store, blobs)
	reRes, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client:            client,
		Target:            e2bclient.EnvdTarget{DirectURL: acpSrv.URL},
		BlobSink:          blobs,
		IndexStore:        store,
		Live:              hub,
		WorkspaceID:       "ws",
		RunID:             "run-acp",
		Attempt:           2,
		WriterEpoch:       1,
		ExistingPID:       777,
		ExistingCursorSeq: 8,
		StartSegIndex:     1,
		ACPSessionID:      "acp-s-1",
		Node:              managed.NodeSpec{ID: "node-a", RuntimeID: "codex"},
	})
	if err != nil || reRes.OutputText != "prefix replayed" {
		t.Fatalf("reconnect RunACPNode = %#v err=%v", reRes, err)
	}
	hub.DropRun("ws", "run-acp")
}

func archiveInterruptedText(t *testing.T, store *managed.MemoryStore, blobs *transcriptstore.MemoryBlobSink) {
	t.Helper()
	writer, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key:      transcriptstore.CorrelationKey{WorkspaceID: "ws", RunID: "run-acp", NodeID: "node-a", Attempt: 2, WriterEpoch: 1},
		BlobSink: blobs, IndexStore: store, StartSeq: 7,
	})
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Line string `json:"line"`
	}
	if err := json.Unmarshal(shimTestText(3, "prefix "), &frame); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{"line": frame.Line, "shimFrameId": 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{Seq: 8, Stream: "stdout", Kind: "acp.frame", Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func captureUploadedFile(r *http.Request, mu *sync.Mutex, out map[string]string) {
	mr, err := r.MultipartReader()
	if err != nil {
		return
	}
	part, err := mr.NextPart()
	if err != nil {
		return
	}
	raw, _ := io.ReadAll(part)
	mu.Lock()
	out[r.URL.Query().Get("path")] = string(raw)
	mu.Unlock()
}

func streamShimFrames(t *testing.T, w http.ResponseWriter, r *http.Request, eventsCh <-chan []byte, sigCh <-chan struct{}, stopHandlers <-chan struct{}) {
	t.Helper()
	w.Header().Set("Content-Type", "application/connect+json")
	w.WriteHeader(http.StatusOK)
	writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 777}})
	flushWriter(w)
	for {
		select {
		case frame := <-eventsCh:
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": frame}})
			flushWriter(w)
		case <-sigCh:
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
			return
		case <-stopHandlers:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func flushWriter(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func rejectConflictingManagedSelector(r *http.Request, w http.ResponseWriter) bool {
	var body struct {
		Process e2bclient.ProcessSelector `json:"process"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Process.PID != 0 && body.Process.Tag != "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"invalid_argument","message":"oneof process.ProcessSelector.selector is already set"}`))
		return false
	}
	return true
}

func handleShimInput(r *http.Request, w http.ResponseWriter, eventsCh chan<- []byte) bool {
	var body struct {
		Process e2bclient.ProcessSelector `json:"process"`
		Input   struct {
			Stdin []byte `json:"stdin"`
		} `json:"input"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Process.PID != 0 && body.Process.Tag != "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"invalid_argument","message":"oneof process.ProcessSelector.selector is already set"}`))
		return false
	}
	var message struct {
		Method      string          `json:"method"`
		Params      json.RawMessage `json:"params"`
		ShimOp      string          `json:"_shim_op"`
		LastFrameID uint64          `json:"last_frame_id"`
	}
	if err := json.Unmarshal(body.Input.Stdin, &message); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	switch message.Method {
	case "initialize":
		eventsCh <- shimTestFrame(1, map[string]any{"id": 1, "result": acp.InitializeResponse{ProtocolVersion: 1}})
	case "session/new":
		var request acp.NewSessionRequest
		if err := json.Unmarshal(message.Params, &request); err != nil || request.Validate() != nil {
			http.Error(w, "invalid new session params", http.StatusBadRequest)
			return false
		}
		eventsCh <- shimTestFrame(2, map[string]any{"id": 2, "result": acp.NewSessionResponse{SessionId: "acp-s-1"}})
	case "session/prompt":
		var request acp.PromptRequest
		if err := json.Unmarshal(message.Params, &request); err != nil || request.SessionId != "acp-s-1" || len(request.Prompt) != 1 || request.Prompt[0].Text == nil {
			http.Error(w, "invalid prompt params", http.StatusBadRequest)
			return false
		}
		eventsCh <- shimTestText(3, "chunk-1 ")
		eventsCh <- shimTestText(4, "done")
		eventsCh <- shimTestFrame(5, map[string]any{"id": 3, "result": acp.PromptResponse{StopReason: acp.StopReasonEndTurn}})
	}
	if message.ShimOp == "replay" {
		if message.LastFrameID != 3 {
			http.Error(w, "expected replay after archived shim frame 3", http.StatusBadRequest)
			return false
		}
		eventsCh <- shimTestText(5, "played")
		eventsCh <- shimTestText(3, "prefix ")
		eventsCh <- shimTestText(4, "re")
		eventsCh <- shimTestText(5, "played")
		eventsCh <- shimTestFrame(6, map[string]any{"id": 3, "result": acp.PromptResponse{StopReason: acp.StopReasonEndTurn}})
		eventsCh <- []byte(`{"frame_id":6,"control":"replay_complete"}` + "\n")
	}
	return true
}

func shimTestText(frameID uint64, text string) []byte {
	return shimTestFrame(frameID, map[string]any{
		"method": "session/update",
		"params": acp.SessionNotification{SessionId: "acp-s-1", Update: acp.UpdateAgentMessageText(text)},
	})
}

func shimTestFrame(frameID uint64, event map[string]any) []byte {
	event["jsonrpc"] = "2.0"
	line, _ := json.Marshal(event)
	frame, _ := json.Marshal(map[string]any{"frame_id": frameID, "stream": "stdout", "line": string(line)})
	return append(frame, '\n')
}

func writeShimFrame(t *testing.T, w http.ResponseWriter, event map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"event": event})
	frame, _ := e2bclient.EncodeConnectFrame(0x00, raw)
	_, _ = w.Write(frame)
}

func TestRunACPNodeZeroTrustModelProxy(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	uploaded := map[string]string{}
	var seenEnvAPIKey, upstreamAuth string
	var leasedBaseURL string

	llmUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		upstreamAuth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"usage":{"prompt_tokens":80,"completion_tokens":20}}`))
	}))
	defer llmUpstream.Close()

	var modelProxy *managed.ModelProxy
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelProxy.ServeHTTP(w, r)
	}))
	defer proxySrv.Close()
	modelProxy = managed.NewModelProxy(managed.ModelProxyConfig{InternalBaseURL: proxySrv.URL})

	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			captureUploadedFile(r, &mu, uploaded)
			w.WriteHeader(http.StatusOK)
		case "/process.Process/Start":
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			if n > 5 {
				var req e2bclient.StartProcessRequest
				_ = json.Unmarshal(buf[5:n], &req)
				mu.Lock()
				seenEnvAPIKey = req.Process.Envs["OPENAI_API_KEY"]
				mu.Unlock()
				// Exercise the leased ModelProxy URL from inside the mock sandbox turn.
				proxyReq, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, proxySrv.URL+"/internal/managed-llm/"+req.Process.Envs["OPENAI_API_KEY"]+"/responses", strings.NewReader(`{}`))
				proxyReq.Header.Set("Authorization", "Bearer "+req.Process.Envs["OPENAI_API_KEY"])
				resp, err := http.DefaultClient.Do(proxyReq)
				if err == nil {
					_, _ = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
				}
			}
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 55}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte("ok\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer acpSrv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: acpSrv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	store := managed.NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: "run-proxy", Domain: managed.DomainTask, ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "n1"}}})

	res, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client:      client,
		Target:      e2bclient.EnvdTarget{DirectURL: acpSrv.URL},
		BlobSink:    transcriptstore.NewMemoryBlobSink(),
		IndexStore:  store,
		ModelProxy:  modelProxy,
		WorkspaceID: "ws",
		RunID:       "run-proxy",
		Attempt:     1,
		WriterEpoch: 1,
		Node: managed.NodeSpec{
			ID:              "n1",
			RuntimeID:       "codex",
			CommandOverride: []string{"echo", "ok"},
			Model: managed.ModelSpec{
				RuntimeID: "codex",
				ModelID:   "gpt-5-codex",
				BaseURL:   llmUpstream.URL + "/v1",
				Protocol:  agentruntime.ProtocolOpenAIResponses,
				APIKeyEnv: "OPENAI_API_KEY",
				APIKey:    "sk-top-secret-upstream-key",
			},
		},
	})
	if err != nil {
		t.Fatalf("RunACPNode: %v", err)
	}
	mu.Lock()
	cfgTOML := uploaded["/tmp/fusion-runtime/run-proxy/n1/config.toml"]
	leasedBaseURL = proxySrv.URL + "/internal/managed-llm/" + seenEnvAPIKey
	mu.Unlock()
	if !strings.HasPrefix(seenEnvAPIKey, "fmg_") || strings.Contains(cfgTOML, "sk-top-secret") || !strings.Contains(cfgTOML, leasedBaseURL) {
		t.Fatalf("zero-trust lease check failed envKey=%q upstreamAuth=%q cfgTOML=%q", seenEnvAPIKey, upstreamAuth, cfgTOML)
	}
	if upstreamAuth != "Bearer sk-top-secret-upstream-key" || res.Usage.InputTokens != 80 || res.Usage.OutputTokens != 20 {
		t.Fatalf("expected upstream bearer + usage (80,20), got auth=%q usage=%#v", upstreamAuth, res.Usage)
	}
	// Lease is revoked immediately on RunACPNode return.
	afterReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, leasedBaseURL+"/responses", nil)
	afterResp, _ := http.DefaultClient.Do(afterReq)
	_ = afterResp.Body.Close()
	if afterResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after RunACPNode revoked lease, got %d", afterResp.StatusCode)
	}
}

func TestRunACPNodeClaudeManagedEnv(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var gotEnvs map[string]string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"usage":{"input_tokens":10,"output_tokens":5}}`))
	}))
	defer upstream.Close()

	var modelProxy *managed.ModelProxy
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelProxy.ServeHTTP(w, r)
	}))
	defer proxySrv.Close()
	modelProxy = managed.NewModelProxy(managed.ModelProxyConfig{InternalBaseURL: proxySrv.URL})

	acpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			w.WriteHeader(http.StatusOK)
		case "/process.Process/Start":
			buf := make([]byte, 8192)
			n, _ := r.Body.Read(buf)
			if n > 5 {
				var req e2bclient.StartProcessRequest
				_ = json.Unmarshal(buf[5:n], &req)
				mu.Lock()
				gotEnvs = req.Process.Envs
				mu.Unlock()
			}
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 66}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte("ok\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer acpSrv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: acpSrv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	store := managed.NewMemoryStore()
	_, _, _ = store.CreateOrGetRun(t.Context(), managed.RunSpec{WorkspaceID: "ws", RunID: "run-claude-env", ClusterID: "c1", Nodes: []managed.NodeSpec{{ID: "s1"}}})
	_, err = managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client: client, Target: e2bclient.EnvdTarget{DirectURL: acpSrv.URL}, BlobSink: transcriptstore.NewMemoryBlobSink(), IndexStore: store, ModelProxy: modelProxy,
		WorkspaceID: "ws", RunID: "run-claude-env", Attempt: 1, WriterEpoch: 1,
		Node: managed.NodeSpec{
			ID: "s1", RuntimeID: "claude", CommandOverride: []string{"echo", "ok"},
			Model: managed.ModelSpec{
				RuntimeID: "claude", ModelID: "claude-haiku-5-5", BaseURL: upstream.URL,
				Protocol: agentruntime.ProtocolAnthropicMessages, APIKeyEnv: "FUSION_MODEL_API_KEY", APIKey: "sk-real-secret",
				RuntimeCapabilities: modelv1.RuntimeCapabilities{MaxOutputTokens: 16384},
			},
		},
	})
	if err != nil {
		t.Fatalf("RunACPNode: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.HasPrefix(gotEnvs["ANTHROPIC_AUTH_TOKEN"], "fmg_") || gotEnvs["ANTHROPIC_API_KEY"] != "" {
		t.Fatalf("expected leased ANTHROPIC_AUTH_TOKEN and cleared ANTHROPIC_API_KEY, got %#v", gotEnvs)
	}
	if gotEnvs["ANTHROPIC_MODEL"] != "claude-haiku-5-5" || gotEnvs["ANTHROPIC_CUSTOM_MODEL_OPTION"] != "claude-haiku-5-5" {
		t.Fatalf("expected ANTHROPIC_MODEL envs, got %#v", gotEnvs)
	}
	if !strings.Contains(gotEnvs["ANTHROPIC_BASE_URL"], "/internal/managed-llm/fmg_") || gotEnvs["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] != "1" {
		t.Fatalf("expected ANTHROPIC_BASE_URL + disable nonessential traffic, got %#v", gotEnvs)
	}
	if gotEnvs["CLAUDE_CODE_MAX_OUTPUT_TOKENS"] != "16384" || gotEnvs["DISABLE_PROMPT_CACHING"] != "1" {
		t.Fatalf("expected CLAUDE_CODE_MAX_OUTPUT_TOKENS=16384 and DISABLE_PROMPT_CACHING=1, got %#v", gotEnvs)
	}
}

func TestRunACPNodeRejectsZeroExitBeforeTurnTerminal(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/process.Process/Start" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/connect+json")
		writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 77}})
		for _, frame := range [][]byte{
			shimTestFrame(1, map[string]any{"id": 1, "result": acp.InitializeResponse{ProtocolVersion: 1}}),
			shimTestFrame(2, map[string]any{"id": 2, "result": acp.NewSessionResponse{SessionId: "acp-s-1"}}),
			shimTestText(3, "partial answer"),
		} {
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": frame}})
		}
		writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
	}))
	defer server.Close()
	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	store := managed.NewMemoryStore()
	node := managed.NodeSpec{ID: "node", RuntimeID: "codex", Prompt: "answer"}
	_, _, err = store.CreateOrGetRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-eof", ClusterID: "c1", Domain: managed.DomainAutomation, Nodes: []managed.NodeSpec{node},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := managed.RunACPNode(t.Context(), managed.RemoteACPOptions{
		Client: client, Target: e2bclient.EnvdTarget{DirectURL: server.URL}, BlobSink: transcriptstore.NewMemoryBlobSink(),
		IndexStore: store, WorkspaceID: "ws", RunID: "run-eof", WriterEpoch: 1, Attempt: 1, Node: node,
	})
	if err == nil || !strings.Contains(err.Error(), "without a terminal response") ||
		res.State == string(managed.StateCompleted) || res.OutputText != "partial answer" {
		t.Fatalf("unexpected interrupted ACP result: %+v, %v", res, err)
	}
}
