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

// 使用镜像内真实 Codex/ACP 和 exec_command，验证凭据与提交身份能穿过
// Codex shell_environment_policy 到达实际 shell，且工具输出不包含凭据。
func TestNativeCodexShellReceivesScopedGitCredentialAndBotIdentity(t *testing.T) {
	image := os.Getenv("FUSION_TEST_NATIVE_ACP_IMAGE")
	if image == "" {
		t.Skip("set FUSION_TEST_NATIVE_ACP_IMAGE to an image containing Codex and its ACP adapter")
	}
	const command = `set -eu
printf 'protocol=https\nhost=github.com\npath=SkyMythos-ai/fusion-harness.git\n\n' | git credential fill | python3 -c 'import json,os,sys; expected=json.loads(os.environ["FUSION_AGENT_GIT_CREDENTIALS"])[0]; got=dict(line.rstrip().split("=",1) for line in sys.stdin if "=" in line); assert got.get("username")==expected["username"] and got.get("password")==expected["token"]; print("credential-ok")'
mkdir .git-probe
git -C .git-probe init -q
git -C .git-probe config user.name stale-repository-user
git -C .git-probe config user.email stale@example.test
printf 'probe\n' > .git-probe/probe.txt
git -C .git-probe add probe.txt
git -C .git-probe commit -q -m probe
git -C .git-probe show -s '--format=identity:%an <%ae>|%cn <%ce>'`

	var calls atomic.Int32
	gateway := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(body)
		bodyText := fmt.Sprint(body)
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			tools, _ := body["tools"].([]any)
			found := false
			for _, raw := range tools {
				tool, _ := raw.(map[string]any)
				found = found || tool["name"] == "exec_command"
			}
			if !found {
				t.Errorf("真实 Codex 请求未提供 exec_command：%s", encoded)
			}
			arguments, _ := json.Marshal(map[string]any{"cmd": command, "yield_time_ms": 10000, "max_output_tokens": 2000})
			item := map[string]any{"id": "call-item-git", "call_id": "call-git", "type": "function_call", "name": "exec_command", "arguments": string(arguments), "status": "completed"}
			writeResponsesEvents(t, w, []map[string]any{
				{"type": "response.created", "response": map[string]any{"id": "response-git-call", "status": "in_progress", "output": []any{}}},
				{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "call-item-git", "call_id": "call-git", "type": "function_call", "name": "exec_command", "arguments": ""}},
				{"type": "response.function_call_arguments.delta", "item_id": "call-item-git", "output_index": 0, "delta": string(arguments)},
				{"type": "response.function_call_arguments.done", "item_id": "call-item-git", "output_index": 0, "name": "exec_command", "arguments": string(arguments)},
				{"type": "response.output_item.done", "output_index": 0, "item": item},
				{"type": "response.completed", "response": map[string]any{"id": "response-git-call", "status": "completed", "output": []any{item}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}},
			})
			return
		}
		if !strings.Contains(bodyText, "credential-ok") || !strings.Contains(bodyText, "identity:fusion-bot <no-reply@skymythos.ai>|fusion-bot <no-reply@skymythos.ai>") {
			t.Errorf("exec_command 未验证凭据或 bot 身份：%s", encoded)
		}
		if strings.Contains(bodyText, "native-git-token-value") {
			t.Errorf("工具输出泄露 Git token：%s", encoded)
		}
		message := map[string]any{"id": "message-git", "type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "Git shell probe completed", "annotations": []any{}}}}
		writeResponsesEvents(t, w, []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": "response-git-done", "status": "in_progress", "output": []any{}}},
			{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "message-git", "type": "message", "role": "assistant", "content": []any{}}},
			{"type": "response.output_text.delta", "item_id": "message-git", "output_index": 0, "content_index": 0, "delta": "Git shell probe completed"},
			{"type": "response.output_item.done", "output_index": 0, "item": message},
			{"type": "response.completed", "response": map[string]any{"id": "response-git-done", "status": "completed", "output": []any{message}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}},
		})
	}))
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	gateway.Listener = listener
	gateway.Start()
	defer gateway.Close()

	root := t.TempDir()
	name := fmt.Sprintf("fusion-native-git-probe-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	dockerCommand := []string{"docker", "run", "--rm", "-i", "--name", name, "--user", "10001:10001", "--cap-drop=ALL", "--security-opt", "no-new-privileges:true", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,size=64m"}
	for _, key := range []string{
		"HOME", "CODEX_HOME", "CODEX_CONFIG", "NO_BROWSER",
		"FUSION_AGENT_GIT_CREDENTIALS", "FUSION_AGENT_GIT_CREDENTIAL_HELPER",
		"GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL", "GIT_TERMINAL_PROMPT", "GIT_CONFIG_PARAMETERS",
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
	} {
		dockerCommand = append(dockerCommand, "-e", key)
	}
	dockerCommand = append(dockerCommand, "-v", root+":"+root, "--entrypoint", "codex-acp", image)
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, CodexModelCatalogPath: nativeBundledModelCatalog(t, image, root), Commands: map[string][]string{"codex": dockerCommand}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	input := agentbotv1.RunRequest{
		WorkspaceID: "ws-1", ConversationID: "conv-git-shell", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7,
		Model:  agentbotv1.Model{Protocol: "openai-responses", BaseURL: fmt.Sprintf("http://host.docker.internal:%d/v1", listener.Addr().(*net.TCPAddr).Port), APIKey: "dummy", ModelID: "deepseek-v4-flash", Identity: "git-shell-probe"},
		Prompt: "Run the requested Git verification.", ActionMode: "automatic", TimeoutSeconds: 30,
		GitCredentials: []agentbotv1.GitCredential{{ScopeURL: "https://github.com", Username: "fusion-user", Token: "native-git-token-value", Identity: "revision-1"}},
	}
	events := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
	if len(events) == 0 || events[len(events)-1].Kind != "completed" || calls.Load() < 2 {
		t.Fatalf("真实 Codex Git shell 探针未完成：calls=%d events=%+v", calls.Load(), events)
	}
	encodedEvents, _ := json.Marshal(events)
	if strings.Contains(string(encodedEvents), input.GitCredentials[0].Token) {
		t.Fatalf("持久事件泄露 Git token：%s", encodedEvents)
	}
}

func writeResponsesEvents(t *testing.T, w http.ResponseWriter, events []map[string]any) {
	t.Helper()
	for _, event := range events {
		payload, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], payload)
	}
}
