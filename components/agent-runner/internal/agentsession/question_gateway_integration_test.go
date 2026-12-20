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

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// 使用真实 Adapter 与 Codex；受控模型调用提问工具，问题创建后必须等待回答才续跑。
func TestNativeCodexQuestionWaitsAndResumes(t *testing.T) {
	image := os.Getenv("FUSION_TEST_NATIVE_ACP_IMAGE")
	if image == "" {
		t.Skip("set FUSION_TEST_NATIVE_ACP_IMAGE to run native question integration")
	}
	for _, workMode := range []string{"default", "plan"} {
		t.Run(workMode, func(t *testing.T) {
			store := &questionStoreProbe{created: make(chan struct{})}
			var calls atomic.Int64
			gateway := nativeQuestionGateway(t, &calls)
			root := t.TempDir()
			command := nativeQuestionCommand(t, image, root)
			manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Questions: store, CodexModelCatalogPath: nativeBundledModelCatalog(t, image, root), Commands: map[string][]string{"codex": command}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = manager.Close() }()
			input := native.RunRequest{WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", RuntimeID: "codex", RuntimeGeneration: 7, WorkMode: workMode, ActionMode: "automatic", TimeoutSeconds: 30, Model: native.Model{Protocol: "openai-responses", BaseURL: gateway, APIKey: "dummy", ModelID: "deepseek-v4-flash", Identity: "question-probe"}, Prompt: "请确认执行位置，收到答案后继续"}
			done := make(chan []native.Event, 1)
			go func() { done <- decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input))) }()
			select {
			case <-store.created:
			case <-time.After(30 * time.Second):
				t.Fatal("Default 模式未创建结构化问题")
			}
			select {
			case <-done:
				t.Fatal("等待答案时本轮已完成")
			default:
			}
			if calls.Load() != 1 {
				t.Fatal("等待答案时已执行依赖问题的模型调用")
			}
			store.mu.Lock()
			if store.question.TurnID != "turn" || store.question.State != uq.StatePending {
				t.Error("问题未绑定正在执行的轮次")
			}
			store.question.State, store.question.Answers = uq.StateAnswered, json.RawMessage(`{"target":"Platform"}`)
			store.mu.Unlock()
			select {
			case events := <-done:
				last := events[len(events)-1]
				if last.Kind != "completed" || !strings.Contains(last.Text, "收到 Platform") || calls.Load() != 2 {
					t.Fatalf("回答后未续跑：%+v", last)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("回答后未恢复执行")
			}
			store.mu.Lock()
			defer store.mu.Unlock()
			if !store.returned || store.interrupted {
				t.Fatal("结构化答案未确认投递")
			}
		})
	}
}

func nativeQuestionCommand(t *testing.T, image, root string) []string {
	t.Helper()
	name := fmt.Sprintf("fusion-question-probe-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	command := []string{"docker", "run", "--rm", "-i", "--name", name, "--user", "10001:10001", "--cap-drop=ALL", "--security-opt", "no-new-privileges:true", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,size=64m"}
	for _, key := range []string{"HOME", "CODEX_HOME", "CODEX_CONFIG", "NO_BROWSER"} {
		command = append(command, "-e", key)
	}
	return append(command, "-v", root+":"+root, "--entrypoint", "codex-acp", image)
}

func nativeQuestionGateway(t *testing.T, calls *atomic.Int64) string {
	t.Helper()
	gateway := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]json.RawMessage
		if r.URL.Path != "/v1/responses" || json.NewDecoder(r.Body).Decode(&request) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		assertNativeQuestionPolicy(t, request)
		first := calls.Add(1) == 1
		if !first && !strings.Contains(string(request["input"]), "Platform") {
			t.Error("模型未收到用户结构化答案")
		}
		writeNativeQuestionResponse(w, first)
	}))
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	gateway.Listener = listener
	gateway.Start()
	t.Cleanup(gateway.Close)
	return fmt.Sprintf("http://host.docker.internal:%d/v1", listener.Addr().(*net.TCPAddr).Port)
}

func writeNativeQuestionResponse(w http.ResponseWriter, ask bool) {
	item := map[string]any{"id": "message-question-probe", "type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "收到 Platform，继续执行", "annotations": []any{}}}}
	if ask {
		item = map[string]any{"id": "function-question-probe", "type": "function_call", "call_id": "question-call", "name": "request_user_input", "arguments": `{"questions":[{"id":"target","header":"执行位置","question":"在哪里执行？","options":[{"label":"Platform","description":"平台沙箱"},{"label":"Local","description":"本机开发环境"}]}]}`}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(event map[string]any) {
		raw, _ := json.Marshal(event)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
	}
	emit(map[string]any{"type": "response.created", "response": map[string]any{"id": "response-question-probe", "status": "in_progress", "output": []any{}}})
	emit(map[string]any{"type": "response.output_item.added", "output_index": 0, "item": item})
	if ask {
		emit(map[string]any{"type": "response.function_call_arguments.delta", "item_id": item["id"], "output_index": 0, "delta": item["arguments"]})
	} else {
		emit(map[string]any{"type": "response.output_text.delta", "item_id": item["id"], "output_index": 0, "content_index": 0, "delta": "收到 Platform，继续执行"})
	}
	emit(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
	emit(map[string]any{"type": "response.completed", "response": map[string]any{"id": "response-question-probe", "status": "completed", "output": []any{item}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}})
}
