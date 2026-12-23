package agentsession

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// 使用镜像内真实 Codex 与 ACP Adapter，验证最终 HTTP 工具集合而非仅配置字符串。
func TestNativeCodexGatewayDoesNotAssumeHostedWebSearch(t *testing.T) {
	runNativeCodexGatewayProbe(t, false)
}

func TestNativeCodexGatewayRejectionIsFailed(t *testing.T) {
	runNativeCodexGatewayProbe(t, true)
}

func runNativeCodexGatewayProbe(t *testing.T, reject bool) {
	t.Helper()
	image := os.Getenv("FUSION_TEST_NATIVE_ACP_IMAGE")
	if image == "" {
		t.Skip("set FUSION_TEST_NATIVE_ACP_IMAGE to an image containing Codex and its ACP adapter")
	}
	requests := make(chan []string, 8)
	var expectedModel atomic.Value
	expectedModel.Store("gpt-6-astra-2026-09-03")
	gateway := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Input []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"input"`
			Model     string          `json:"model"`
			Reasoning json.RawMessage `json:"reasoning"`
			Parallel  bool            `json:"parallel_tool_calls"`
			Tools     []struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"tools"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		assertNativeQuestionPolicy(t, body)
		var reasoning struct{ Effort, Summary string }
		_ = json.Unmarshal(body.Reasoning, &reasoning)
		if body.Model != expectedModel.Load().(string) || body.Parallel || reasoning.Effort != "" || reasoning.Summary != "" {
			t.Errorf("模型身份或未声明推理/并行能力不匹配：model=%s reasoning=%s parallel=%v", body.Model, body.Reasoning, body.Parallel)
		}
		var kinds []string
		hostedSearch := false
		for _, tool := range body.Tools {
			kinds = append(kinds, tool.Type)
			hostedSearch = hostedSearch || strings.HasPrefix(tool.Type, "web_search")
		}
		requests <- kinds
		if hostedSearch || reject {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"unsupported_web_search_tool","message":"unsupported WebSearch tool"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": "response-probe", "status": "in_progress", "output": []any{}}},
			{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "message-probe", "type": "message", "role": "assistant", "content": []any{}}},
			{"type": "response.output_text.delta", "item_id": "message-probe", "output_index": 0, "content_index": 0, "delta": "本地网关验证成功"},
			{"type": "response.output_item.done", "output_index": 0, "item": map[string]any{"id": "message-probe", "type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "本地网关验证成功", "annotations": []any{}}}}},
			{"type": "response.completed", "response": map[string]any{"id": "response-probe", "status": "completed", "output": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}},
		} {
			payload, _ := json.Marshal(event)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], payload)
		}
	}))
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	gateway.Listener = listener
	gateway.Start()
	defer gateway.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	root := t.TempDir()
	name := fmt.Sprintf("fusion-codex-tool-probe-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		ids, _ := exec.Command("docker", "ps", "-aq", "--filter", "label=fusion-catalog-probe="+name).Output()
		for _, id := range strings.Fields(string(ids)) {
			_ = exec.Command("docker", "rm", "-f", id).Run()
		}
	})
	command := []string{"docker", "run", "--rm", "-i", "--label", "fusion-catalog-probe=" + name, "--user", "10001:10001", "--cap-drop=ALL", "--security-opt", "no-new-privileges:true", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,size=64m"}
	for _, key := range []string{"HOME", "CODEX_HOME", "CODEX_CONFIG", "NO_BROWSER"} {
		command = append(command, "-e", key)
	}
	command = append(command, "-v", root+":"+root, "--entrypoint", "codex-acp", image)
	cfg := Config{Questions: &questionStoreProbe{created: make(chan struct{})}, Root: root, OwnerID: "user-1", Generation: 7, CodexModelCatalogPath: nativeBundledModelCatalog(t, image, root), Commands: map[string][]string{"codex": command}}
	manager, err := newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { manager.Close() }()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: fmt.Sprintf("http://host.docker.internal:%d/v1", port), APIKey: "dummy", ModelID: "gpt-6-astra-2026-09-03", Identity: "local-probe"}, Prompt: "仅回复验证成功", ActionMode: "automatic", TimeoutSeconds: 30}
	input.Model.ContextWindowTokens = 1000000
	events := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
	for _, event := range events {
		if strings.Contains(event.Text, "Model metadata for") || strings.Contains(event.Text, "fallback metadata") {
			t.Fatalf("Gateway 模型仍缺少 Codex 元数据：%s", event.Text)
		}
	}
	select {
	case kinds := <-requests:
		t.Logf("真实 Codex 请求工具类型：%v", kinds)
		for _, kind := range kinds {
			if strings.HasPrefix(kind, "web_search") {
				t.Fatalf("未声明托管搜索能力的 Gateway 收到了 %s", kind)
			}
		}
	default:
		t.Fatalf("未捕获 Responses 请求；事件：%+v", events)
	}
	last := events[len(events)-1]
	if reject {
		if last.Kind != "failed" || last.ErrorCode != "provider_error" {
			t.Fatalf("真实 Adapter 的 HTTP 400 未传播为失败：%+v", events)
		}
		for _, event := range events {
			if event.Kind == "completed" || (event.Kind == "message" && strings.Contains(event.Text, "unsupported_web_search_tool")) {
				t.Fatalf("上游拒绝被误报为成功或助手正文：%+v", event)
			}
		}
		if status := manager.state.Turns[turnKey("ws-1", "conv-1", "turn-1")].Status; status != "failed" {
			t.Fatalf("持久轮次状态 = %s，预期 failed", status)
		}
		return
	}
	if last.Kind != "completed" || !strings.Contains(last.Text, "本地网关验证成功") {
		t.Fatalf("未完成本地 Responses 调用：%+v", events)
	}

	nativeSession := assertNativeCatalogTurn(t, events, 950000)
	input.Model.ModelID = "qwen3.8-max"
	input.Model.ContextWindowTokens = 500000
	expectedModel.Store(input.Model.ModelID)
	input.TurnID = "turn-2"
	events = decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
	if got := assertNativeCatalogTurn(t, events, 475000); got != nativeSession {
		t.Fatalf("切换模型丢失原生会话：%s -> %s", nativeSession, got)
	}
	manager.Close()
	manager, err = newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	input.TurnID = "turn-3"
	events = decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
	if got := assertNativeCatalogTurn(t, events, 475000); got != nativeSession {
		t.Fatalf("恢复后丢失原生会话：%s -> %s", nativeSession, got)
	}
	// 侧聊通过独立临时 HOME 启动，主会话恢复记录仍然保留。
	manager.Close()
	manager, err = newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sidecar := sidecarInput("catalog-sidecar", "仅回复验证成功")
	sidecar.Model = input.Model
	events = serveSidecar(t, manager.Handler(), sidecar)
	assertNativeCatalogTurn(t, events, 475000)
	// 此处验证跨 Docker 的真实 ACP 行为。容器进程不属于宿主 docker 客户端进程组，
	// 临时目录清理由直接子进程的 TestSidecarUsesEphemeralReadOnlySessionAndCleansIt 验证。

}

func nativeBundledModelCatalog(t *testing.T, image, root string) string {
	t.Helper()
	data, err := exec.Command("docker", "run", "--rm", "--entrypoint", "codex", image, "debug", "models", "--bundled").Output()
	if err != nil {
		t.Fatal(err)
	}
	path := root + "/bundled-models.json"
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertNativeCatalogTurn(t *testing.T, events []agentbotv1.Event, capacity int) string {
	t.Helper()
	var sessionID string
	foundCapacity := false
	for _, event := range events {
		if strings.Contains(event.Text, "Model metadata for") || strings.Contains(event.Text, "fallback metadata") {
			t.Fatalf("第三方模型元数据未加载：%s", event.Text)
		}
		if event.NativeSessionID != "" {
			sessionID = event.NativeSessionID
		}
		if event.ContextUsage != nil && event.ContextUsage.CapacityTokens == capacity {
			foundCapacity = true
		}
	}
	if len(events) == 0 || events[len(events)-1].Kind != "completed" || !foundCapacity {
		t.Fatalf("真实调用未完成或有效容量不是 %d：%+v", capacity, events)
	}
	return sessionID
}
