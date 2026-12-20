package agentsession

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 真实固定版本CLI/ACP连接本地模型替身，检查最终模型请求，而非仅核对配置字符串。
func TestNativeCoordinatorAdaptersRemoveExecutionAndKeepMCP(t *testing.T) {
	image := os.Getenv("FUSION_TEST_NATIVE_ACP_IMAGE")
	if image == "" {
		t.Skip("set FUSION_TEST_NATIVE_ACP_IMAGE to verify real Codex/Claude adapters")
	}
	for _, runtimeID := range []string{"codex", "claude"} {
		t.Run(runtimeID, func(t *testing.T) { verifyRealCoordinator(t, image, runtimeID) })
	}
}

func verifyRealCoordinator(t *testing.T, image, runtimeID string) {
	t.Helper()
	requests := make(chan []string, 8)
	gateway := coordinatorModelGateway(t, requests)
	root := t.TempDir()
	command := coordinatorContainerCommand(t, image, root, runtimeID)
	config := Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{runtimeID: command}}
	if runtimeID == "codex" {
		config.CodexModelCatalogPath = nativeBundledModelCatalog(t, image, root)
	}
	manager, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.Close() }()
	protocol := "anthropic-messages"
	if runtimeID == "codex" {
		protocol = "openai-responses"
	}
	input := native.RunRequest{WorkspaceID: "ws", ConversationID: "main", TurnID: "probe", RuntimeID: runtimeID, RuntimeGeneration: 7, ProjectCoordinator: true, Model: native.Model{Protocol: protocol, BaseURL: gateway + "/v1", APIKey: "dummy", ModelID: "coordinator-probe-model", Identity: "coordinator-local-probe"}, Prompt: "只汇报已收到目标", ActionMode: "automatic", TimeoutSeconds: 30, MCPServers: []native.MCPServer{{Name: "skymythos-platform", URL: gateway + "/mcp"}}}
	if runtimeID == "claude" {
		input.Model.ModelID = coordinatorClaudeModel(t, manager, input.Model)
	}
	assertCoordinatorTurn(t, manager, input)
	select {
	case names := <-requests:
		assertCoordinatorModelTools(t, names)
		t.Logf("%s real CLI model tools: %v", runtimeID, names)
	default:
		t.Fatal("real CLI did not reach local model gateway")
	}
}

func coordinatorContainerCommand(t *testing.T, image, root, runtimeID string) []string {
	t.Helper()
	label := fmt.Sprintf("fusion-coordinator-probe=%d", time.Now().UnixNano())
	t.Cleanup(func() {
		ids, _ := exec.Command("docker", "ps", "-aq", "--filter", "label="+label).Output()
		for id := range strings.FieldsSeq(string(ids)) {
			_ = exec.Command("docker", "rm", "-f", id).Run()
		}
	})
	command := []string{"docker", "run", "--rm", "-i", "--label", label, "--user", "10001:10001", "--cap-drop=ALL", "--security-opt", "no-new-privileges:true", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,size=64m"}
	for _, key := range []string{"HOME", "CODEX_HOME", "CODEX_CONFIG", "CLAUDE_CONFIG_DIR", "ANTHROPIC_MODEL", "ANTHROPIC_CUSTOM_MODEL_OPTION", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "NO_BROWSER", "FUSION_PROJECT_COORDINATOR"} {
		command = append(command, "-e", key)
	}
	entrypoint := "codex-acp"
	if runtimeID == "claude" {
		entrypoint = "claude-agent-acp"
	}
	return append(command, "-v", root+":"+root, "--entrypoint", entrypoint, image)
}

func coordinatorModelGateway(t *testing.T, requests chan<- []string) string {
	t.Helper()
	var requested atomic.Bool
	var dispatched atomic.Int32
	t.Cleanup(func() {
		if dispatched.Load() != 1 {
			t.Errorf("real CLI did not execute the platform dispatch exactly once: %d", dispatched.Load())
		}
	})
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "coordinator-probe", Version: "1"}, nil)
	mcpServer.AddTool(&mcp.Tool{Name: "project_thread_dispatch__v1", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		dispatched.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"phase":"pending"}`}}}, nil
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true}))
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			http.Error(w, "invalid model request", 400)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/count_tokens") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"input_tokens":1}`))
			return
		}
		names := coordinatorRequestToolNames(body["tools"])
		select {
		case requests <- names:
		default:
		}
		for _, name := range names {
			if strings.Contains(name, "project_thread_dispatch") && !requested.Swap(true) {
				writeCoordinatorDispatchResponse(w, name, coordinatorDispatchNamespace(body["tools"]), strings.Contains(r.URL.Path, "messages"))
				return
			}
		}
		writeCoordinatorModelResponse(w, strings.Contains(r.URL.Path, "messages"))
	})
	server := httptest.NewUnstartedServer(mux)
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	server.Listener = listener
	server.Start()
	t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
	return fmt.Sprintf("http://host.docker.internal:%d", listener.Addr().(*net.TCPAddr).Port)
}

func coordinatorClaudeModel(t *testing.T, manager *Manager, model native.Model) string {
	t.Helper()
	home := filepath.Join(manager.cfg.Root, "probe-home")
	if err := manager.native.Prepare(home, "claude", model, ""); err != nil {
		t.Fatal(err)
	}
	argv := manager.cfg.Commands["claude"]
	command := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
	command.Env = append(os.Environ(), manager.native.Environment(home, "claude", model, nil, "")...)
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = command.Process.Kill(); _ = command.Wait() }()
	connection := acp.NewClientSideConnection(acpbot.NewClient("claude", &harness.Configuration{}, port.Observer{}, nil), stdin, stdout)
	if _, err = connection.Initialize(t.Context(), acp.InitializeRequest{ProtocolVersion: acp.ProtocolVersion(1)}); err != nil {
		t.Fatal(err)
	}
	created, err := connection.NewSession(t.Context(), acp.NewSessionRequest{Cwd: manager.cfg.Root})
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range created.ConfigOptions {
		if option.Select != nil && option.Select.Id == "model" {
			for _, candidate := range harness.SelectOptions(option.Select.Options) {
				if candidate.Value != "" {
					return string(candidate.Value)
				}
			}
		}
	}
	t.Fatal("real Claude adapter returned no model menu")
	return ""
}

func coordinatorRequestToolNames(raw json.RawMessage) []string {
	var tools []struct {
		Name  string          `json:"name"`
		Tools json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(raw, &tools)
	var names []string
	for _, tool := range tools {
		if len(tool.Tools) > 0 {
			names = append(names, coordinatorRequestToolNames(tool.Tools)...)
		} else {
			names = append(names, tool.Name)
		}
	}
	return names
}

func assertCoordinatorModelTools(t *testing.T, names []string) {
	t.Helper()
	dispatch := false
	for _, name := range names {
		lower := strings.ToLower(name)
		dispatch = dispatch || strings.Contains(name, "project_thread_dispatch")
		switch lower {
		case "bash", "edit", "write", "notebookedit", "shell", "shell_command", "exec_command", "write_stdin", "apply_patch", "spawn_agent", "wait_agent", "send_input", "resume_agent", "close_agent":
			t.Fatalf("coordinator exposes execution/write tool: %s", name)
		}
	}
	if !dispatch {
		t.Fatalf("native restriction also removed platform dispatch: %v", names)
	}
}

func writeCoordinatorModelResponse(w http.ResponseWriter, anthropic bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	events := []string{
		`{"type":"response.created","response":{"id":"probe","status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"id":"message","type":"message","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","item_id":"message","output_index":0,"content_index":0,"delta":"coordinator ready"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"id":"message","type":"message","role":"assistant","content":[{"type":"output_text","text":"coordinator ready","annotations":[]}]}}`,
		`{"type":"response.completed","response":{"id":"probe","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
	}
	if anthropic {
		events = []string{
			`{"type":"message_start","message":{"id":"probe","type":"message","role":"assistant","model":"coordinator-probe-model","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"coordinator ready"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		}
	}
	for _, event := range events {
		var typed struct{ Type string }
		_ = json.Unmarshal([]byte(event), &typed)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typed.Type, event)
	}
}

func writeCoordinatorDispatchResponse(w http.ResponseWriter, name, namespace string, anthropic bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	item := map[string]any{"id": "dispatch", "type": "function_call", "call_id": "dispatch-call", "name": name, "arguments": `{}`}
	if namespace != "" {
		item["namespace"] = namespace
	}
	events := []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": "dispatch-probe", "status": "in_progress", "output": []any{}}},
		{"type": "response.output_item.added", "output_index": 0, "item": item},
		{"type": "response.function_call_arguments.delta", "item_id": "dispatch", "output_index": 0, "delta": `{}`},
		{"type": "response.output_item.done", "output_index": 0, "item": item},
		{"type": "response.completed", "response": map[string]any{"id": "dispatch-probe", "status": "completed", "output": []any{item}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}},
	}
	if anthropic {
		events = []map[string]any{
			{"type": "message_start", "message": map[string]any{"id": "dispatch-probe", "type": "message", "role": "assistant", "model": "fixture", "content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 0}}},
			{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "tool_use", "id": "dispatch", "name": name, "input": map[string]any{}}},
			{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "input_json_delta", "partial_json": `{}`}},
			{"type": "content_block_stop", "index": 0},
			{"type": "message_delta", "delta": map[string]any{"stop_reason": "tool_use"}, "usage": map[string]int{"output_tokens": 1}},
			{"type": "message_stop"},
		}
	}
	for _, event := range events {
		encoded, _ := json.Marshal(event)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], encoded)
	}
}

func coordinatorDispatchNamespace(raw json.RawMessage) string {
	var tools []struct {
		Name  string          `json:"name"`
		Tools json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(raw, &tools)
	for _, tool := range tools {
		if len(tool.Tools) > 0 && strings.Contains(string(tool.Tools), "project_thread_dispatch") {
			return tool.Name
		}
	}
	return ""
}
