package agentsession

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// TestNativeACPAdaptersStartFromFreshSessionRoot 是 opt-in 集成测试。测试在
// Manager 发布 session 事件后取消请求，不让不可达的 dummy 模型网关处理 Prompt。
func TestNativeACPAdaptersStartFromFreshSessionRoot(t *testing.T) {
	image := os.Getenv("FUSION_TEST_NATIVE_ACP_IMAGE")
	if image == "" {
		t.Skip("set FUSION_TEST_NATIVE_ACP_IMAGE to a development image containing the ACP adapters")
	}
	for _, tc := range []struct {
		runtimeID string
		protocol  string
	}{
		{runtimeID: "codex", protocol: "openai-responses"},
		{runtimeID: "claude", protocol: "anthropic-messages"},
	} {
		t.Run(tc.runtimeID, func(t *testing.T) {
			root := t.TempDir()
			command := coordinatorContainerCommand(t, image, root, tc.runtimeID)
			manager, err := newTestManager(Config{Root: root, OwnerID: "native-probe", Generation: 7, Commands: map[string][]string{tc.runtimeID: command}})
			if err != nil {
				t.Fatal(err)
			}
			defer manager.Close()
			server := httptest.NewServer(manager.Handler())
			defer server.Close()

			input := agentbotv1.RunRequest{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "turn", RuntimeID: tc.runtimeID, RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: tc.protocol, BaseURL: "http://host.docker.internal:9/v1", APIKey: "dummy", ModelID: "native-probe-model", Identity: "native-probe"}, Prompt: "This prompt must not reach a model.", ActionMode: "automatic", TimeoutSeconds: 20}
			if tc.runtimeID == "claude" {
				// 菜单探测使用独立 sidecar；不能用适配器不接受的虚构模型掩盖启动链路。
				input.Model.ModelID = coordinatorClaudeModel(t, manager, input.Model)
			}
			if _, err := os.Stat(filepath.Join(root, "sessions", "workspace", "conversation", ".agent-home")); !os.IsNotExist(err) {
				t.Fatalf("model discovery prepared the primary Session directory: %v", err)
			}
			body, _ := json.Marshal(input)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			request, _ := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+agentbotv1.RunPath, bytes.NewReader(body))
			request.Header.Set("X-Forwarded-User", "native-probe")
			request.Header.Set("X-Fusion-Runtime-Generation", "7")
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var event agentbotv1.Event
			if err = json.Unmarshal(bytes.TrimSpace(mustReadLine(t, response.Body)), &event); err != nil {
				t.Fatal(err)
			}
			if event.Kind != "session" || event.NativeSessionID == "" {
				t.Fatalf("first event = %#v, want native session", event)
			}
			cancel()

			home := filepath.Join(root, "sessions", "workspace", "conversation", ".agent-home")
			configDir := filepath.Join(home, ".codex")
			if tc.runtimeID == "claude" {
				configDir = filepath.Join(home, ".claude")
			}
			if info, statErr := os.Stat(configDir); statErr != nil || !info.IsDir() {
				t.Fatalf("runtime config directory %q: %v", configDir, statErr)
			}
		})
	}
}

// TestNativeClaudeConfigurationKeepsExactModelID 验证原生 ACP 不把冻结型号替换为内置别名；探测不调用 Prompt。
func TestNativeClaudeConfigurationKeepsExactModelID(t *testing.T) {
	image := os.Getenv("FUSION_TEST_NATIVE_ACP_IMAGE")
	if image == "" {
		t.Skip("set FUSION_TEST_NATIVE_ACP_IMAGE to a development image containing the ACP adapters")
	}
	for _, modelID := range []string{"claude-sonnet-5-5", "claude-haiku-5-5", "glm-5.3"} {
		t.Run(modelID, func(t *testing.T) {
			root := t.TempDir()
			command := coordinatorContainerCommand(t, image, root, "claude")
			manager, err := newTestManager(Config{Root: root, OwnerID: "native-probe", Generation: 7, Commands: map[string][]string{"claude": command}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := manager.Close(); err != nil {
					t.Error(err)
				}
			})
			// Docker daemon 持有容器进程，由 helper 先回收容器再清理挂载目录。
			// 此处复用配置探测的启动与模型校验，避免宿主提前删除仍被容器使用的 home。
			manager.mu.Lock()
			manager.sidecarStarting++
			manager.mu.Unlock()
			input := agentbotv1.SidecarRunRequest{
				WorkspaceID: "workspace", ConversationID: "configuration-probe", RequestID: "probe", RuntimeID: "claude", RuntimeGeneration: 7,
				Model: agentbotv1.Model{Protocol: "anthropic-messages", BaseURL: "http://host.docker.internal:9", APIKey: "dummy", ModelID: modelID},
			}
			runtime, _, err := manager.startSidecar(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if err := selectConfigurationModel(t.Context(), runtime, modelID); err != nil {
				t.Fatal("exact model configuration failed", err)
			}
			value := workModeConfiguration(runtime)
			if value == nil || value.Thinking == nil {
				t.Fatalf("native configuration missing: %+v", value)
			}
			if len(manager.live) != 0 || len(manager.state.Turns) != 0 {
				t.Fatal("configuration probe mutated the primary conversation")
			}
		})
	}
}

func mustReadLine(t *testing.T, body interface{ Read([]byte) (int, error) }) []byte {
	t.Helper()
	line, err := bufio.NewReader(body).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	return line
}
