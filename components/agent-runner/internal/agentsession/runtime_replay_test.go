package agentsession

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

// 轨迹以重构前 Manager 与受控 ACP 帧为基线，Prompt 显式携带持续输入合同的 TurnID。
// 只替换进程，真实
// HTTP 受理、会话设置、owner、事件持久化、幂等回放和重启恢复全部运行。
func TestRuntimeTransportReplayPreservesLifecycle(t *testing.T) {
	for _, tc := range []struct{ id, protocol string }{
		{"codex", "openai-responses"}, {"claude", "anthropic-messages"},
		{"pi", "openai-chat-completions"}, {"deepseek", "openai-chat-completions"},
		{"qwen", "openai-chat-completions"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			root := t.TempDir()
			config := Config{Root: root, OwnerID: "user-1", Generation: 7}
			config.Commands = map[string][]string{tc.id: replayCommand(t, tc.id, "open", root)}
			manager, err := newTestManager(config)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = manager.Close() })
			input := native.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", RuntimeID: tc.id, RuntimeGeneration: 7, ActionMode: "confirm_each", Model: native.Model{Protocol: tc.protocol, BaseURL: "http://gateway.invalid/v1", APIKey: "replay-secret", ModelID: "m", Capabilities: modelv1.Capabilities{ContextWindowTokens: 8192, MaxOutputTokens: 1024}}}
			input.TurnID, input.Prompt = "one", "one"
			first := replayRequest(t, manager, input)
			input.TurnID, input.Prompt = "two", "two"
			if second := replayRequest(t, manager, input); !strings.Contains(second, "reply-2") {
				t.Fatal(second)
			}
			input.TurnID, input.Prompt = "one", "must-not-run"
			if replayRequest(t, manager, input) != first {
				t.Fatal("completed turn was executed again")
			}
			if _, err := os.Stat(filepath.Join(root, "open.done")); err != nil {
				t.Fatal("transcript not consumed:", err)
			}
			if err := manager.Close(); err != nil {
				t.Fatal(err)
			}
			config.Commands = map[string][]string{tc.id: replayCommand(t, tc.id, "resume", root)}
			manager, err = newTestManager(config)
			if err != nil {
				t.Fatal(err)
			}
			input.TurnID, input.Prompt = "three", "three"
			if result := replayRequest(t, manager, input); !strings.Contains(result, "reply-1") {
				t.Fatal(result)
			}
			if _, err := os.Stat(filepath.Join(root, "resume.done")); err != nil {
				t.Fatal("resume transcript not consumed:", err)
			}
		})
	}
}

func replayCommand(t *testing.T, runtimeID, phase, root string) []string {
	t.Helper()
	directory, err := filepath.Abs("testdata/runtime-replay")
	if err != nil {
		t.Fatal(err)
	}
	return []string{"python3", filepath.Join(directory, "replay.py"), filepath.Join(directory, runtimeID+"-"+phase+".json"), root, filepath.Join(root, phase+".done")}
}

func replayRequest(t *testing.T, manager *Manager, input native.RunRequest) string {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, native.RunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	manager.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"kind":"completed"`) {
		t.Fatal(response.Code, response.Body.String())
	}
	return response.Body.String()
}
