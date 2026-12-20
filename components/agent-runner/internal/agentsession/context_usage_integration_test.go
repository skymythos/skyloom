package agentsession

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

// 使用真实 Codex 和固定版本 ACP Adapter，网关只提供可控的本地 Responses 数据。
func TestNativeCodexReportsContextUsage(t *testing.T) {
	runNativeCodexContextUsage(t, "gpt-5.6-sol", 0, false)
}

func TestNativeCodexGatewayContextUsage(t *testing.T) {
	t.Run("known capacity", func(t *testing.T) {
		runNativeCodexContextUsage(t, "deepseek-v4.1-flash", 1000000, false)
	})
	t.Run("unknown capacity", func(t *testing.T) {
		runNativeCodexContextUsage(t, "deepseek-v4.1-flash", 0, true)
	})
}

func runNativeCodexContextUsage(t *testing.T, modelID string, capacity int, unknown bool) {
	t.Helper()
	image := os.Getenv("FUSION_TEST_NATIVE_ACP_IMAGE")
	if image == "" {
		t.Skip("set FUSION_TEST_NATIVE_ACP_IMAGE to an image containing Codex and its ACP adapter")
	}
	gateway := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"response.created","response":{"id":"usage-probe","status":"in_progress","output":[]}}`,
			`{"type":"response.output_item.added","output_index":0,"item":{"id":"usage-message","type":"message","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","item_id":"usage-message","output_index":0,"content_index":0,"delta":"上下文统计验证"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"id":"usage-message","type":"message","role":"assistant","content":[{"type":"output_text","text":"上下文统计验证","annotations":[]}]}}`,
			`{"type":"response.completed","response":{"id":"usage-probe","status":"completed","output":[],"usage":{"input_tokens":42000,"output_tokens":1000,"total_tokens":43000}}}`,
		} {
			var typed struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal([]byte(event), &typed)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typed.Type, event)
		}
	}))
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	gateway.Listener = listener
	gateway.Start()
	defer gateway.Close()
	root := t.TempDir()
	name := fmt.Sprintf("fusion-context-usage-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	command := []string{"docker", "run", "--rm", "-i", "--name", name, "--user", "10001:10001", "--cap-drop=ALL", "--security-opt", "no-new-privileges:true", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,size=64m"}
	for _, key := range []string{"HOME", "CODEX_HOME", "CODEX_CONFIG", "NO_BROWSER"} {
		command = append(command, "-e", key)
	}
	command = append(command, "-v", root+":"+root, "--entrypoint", "codex-acp", image)
	manager, err := newTestManager(Config{CodexModelCatalogPath: nativeBundledModelCatalog(t, image, root), Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": command}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-usage", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: fmt.Sprintf("http://host.docker.internal:%d/v1", listener.Addr().(*net.TCPAddr).Port), APIKey: "dummy", ModelID: modelID, Capabilities: modelv1.Capabilities{ContextWindowTokens: capacity}, Identity: "local-usage-probe"}, Prompt: "仅回复验证成功", ActionMode: "automatic", TimeoutSeconds: 30}
	events := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
	if len(events) == 0 || events[len(events)-1].Kind != "completed" {
		t.Fatalf("原生聊天未完成：%+v", events)
	}
	for _, event := range events {
		if event.Kind != "usage" {
			continue
		}
		raw, _ := json.Marshal(event)
		var value struct {
			ContextUsage *struct {
				UsedTokens     int
				CapacityTokens int
			}
		}
		_ = json.Unmarshal(raw, &value)
		if value.ContextUsage != nil && value.ContextUsage.UsedTokens == 43000 {
			if unknown && value.ContextUsage.CapacityTokens != 0 || !unknown && value.ContextUsage.CapacityTokens <= 0 || capacity > 0 && value.ContextUsage.CapacityTokens > capacity {
				t.Fatalf("上下文容量语义错误：%+v", value.ContextUsage)
			}
			t.Logf("真实 Codex 上下文：已用 %d，容量 %d", value.ContextUsage.UsedTokens, value.ContextUsage.CapacityTokens)
			return
		}
	}
	t.Fatalf("聊天已完成，但原生上下文统计丢失：%+v", events)
}
