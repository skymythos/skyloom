package agentsession

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

// 真实官方 DSH 进程连接本地模拟模型，不使用外部账号或付费 API。
func TestNativeDeepSeekChatAndPersistedResume(t *testing.T) {
	command := os.Getenv("FUSION_TEST_DSH_COMMAND")
	if command == "" {
		t.Skip("set FUSION_TEST_DSH_COMMAND to the pinned dsh executable")
	}
	var mu sync.Mutex
	var requests []map[string]any
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer dsh-test-secret" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Errorf("unexpected gateway request: %s", r.URL.Path)
			http.Error(w, "invalid frozen route", http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests = append(requests, body)
		mu.Unlock()
		writeDeepSeekSSE(w, "OK")
	}))
	defer gateway.Close()
	root := t.TempDir()
	config := Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"deepseek": {command, "--profile", "acp"}}}
	manager, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	input := native.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "deepseek", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-chat-completions", ProviderID: "deepseek", BaseURL: gateway.URL + "/v1", APIKey: "dsh-test-secret", ModelID: "deepseek-v4.1-flash", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000, MaxOutputTokens: 4096}}, Prompt: "Remember the token fusion-resume-marker. Reply OK.", ActionMode: "automatic", TimeoutSeconds: 45}
	first := runDeepSeekTurn(t, manager, input)
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	resumed, err := newTestManager(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resumed.Close() }()
	input.TurnID, input.Prompt = "turn-2", "Continue the same conversation. Reply OK."
	input.Thinking = &native.ThinkingSelection{ConfigID: "reasoning_effort", Value: "low"}
	second := runDeepSeekTurn(t, resumed, input)
	if first == "" || first != second {
		t.Fatalf("native session changed across restart: %q -> %q", first, second)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(requests))
	}
	encoded, _ := json.Marshal(requests[1]["messages"])
	if !strings.Contains(string(encoded), "fusion-resume-marker") {
		t.Fatal("resumed provider request lost native conversation history")
	}
	for _, request := range requests {
		if request["model"] != input.Model.ModelID || request["max_tokens"] != float64(4096) {
			t.Fatalf("frozen model/capacity lost: %#v", request)
		}
	}
	if _, present := requests[0]["reasoning_effort"]; present || requests[1]["reasoning_effort"] != "low" {
		t.Fatalf("DSH failed to preserve server default or selected effort: %v (present=%v) -> %v", requests[0]["reasoning_effort"], present, requests[1]["reasoning_effort"])
	}
	home := filepath.Join(root, "sessions", "ws-1", "conv-1", ".agent-home", ".dsh")
	if _, err := os.Stat(filepath.Join(home, "skills", "skymythos-codegraph", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestNativeDeepSeekFrozenModelChanges(t *testing.T) {
	for _, change := range []string{"model", "output capacity", "context capacity"} {
		t.Run(change, func(t *testing.T) {
			var mu sync.Mutex
			var requests []map[string]any
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				requests = append(requests, body)
				mu.Unlock()
				writeDeepSeekSSE(w, "OK")
			}))
			defer gateway.Close()
			manager, input := deepSeekManager(t, gateway.URL)
			input.Prompt = "Remember fusion-resume-marker. Reply OK."
			input.Thinking = &native.ThinkingSelection{ConfigID: "reasoning_effort", Value: "low"}
			first := runDeepSeekTurn(t, manager, input)
			input.TurnID, input.Prompt, input.Thinking = "turn-2", "Continue. Reply OK.", nil
			switch change {
			case "model":
				input.Model.ModelID = "deepseek-v4-pro"
			case "output capacity":
				input.Model.MaxOutputTokens = 512
			case "context capacity":
				input.Model.ContextWindowTokens = 64000
			}
			if second := runDeepSeekTurn(t, manager, input); first == "" || first != second {
				t.Fatalf("native session changed: %q -> %q", first, second)
			}
			mu.Lock()
			defer mu.Unlock()
			assertDeepSeekFrozenRequests(t, requests, input.Model)
			if change != "model" && requests[1]["reasoning_effort"] != "low" {
				t.Fatal("capacity reload lost the persisted thinking selection")
			}
		})
	}
}

func assertDeepSeekFrozenRequests(t *testing.T, requests []map[string]any, model native.Model) {
	t.Helper()
	if len(requests) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(requests))
	}
	request := requests[1]
	if request["model"] != model.ModelID || request["max_tokens"] != float64(model.MaxOutputTokens) {
		t.Fatalf("frozen model/capacity lost: %#v", request)
	}
	encoded, _ := json.Marshal(request["messages"])
	if !strings.Contains(string(encoded), "fusion-resume-marker") {
		t.Fatal("model/capacity reload lost native conversation history")
	}
}

func runDeepSeekTurn(t *testing.T, manager *Manager, input native.RunRequest) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	var sessionID, text string
	usageObserved := false
	contextObserved := false
	thinkingObserved := false
	var events []native.Event
	err := manager.Run(ctx, "user-1", 7, input, func(event native.Event) error {
		events = append(events, event)
		if event.ContextUsage != nil && event.ContextUsage.CapacityTokens == input.Model.ContextWindowTokens {
			contextObserved = true
		}
		if event.Kind == "session" {
			sessionID = event.NativeSessionID
		}
		if event.Kind == "message" {
			text += event.Text
		}
		if event.Kind == "usage" && event.InputTokens == 10 && event.OutputTokens == 2 && event.UsageScope == "model_call" {
			usageObserved = true
		}
		if event.Configuration != nil && event.Configuration.Thinking != nil {
			thinkingObserved = true
		}
		return nil
	})
	if err != nil || len(events) == 0 || events[len(events)-1].Kind != "completed" {
		data, _ := json.Marshal(events)
		t.Fatalf("DSH turn failed: %v\n%s", err, data)
	}
	if !strings.Contains(text, "OK") {
		t.Fatalf("DSH omitted the model response: %q", text)
	}
	if !usageObserved || !contextObserved {
		t.Fatal("DSH must report model usage and the frozen context capacity")
	}
	if !thinkingObserved {
		t.Fatal("DSH did not expose the model's declared thinking options")
	}
	return sessionID
}

func deepSeekManager(t *testing.T, baseURL string) (*Manager, native.RunRequest) {
	t.Helper()
	command := os.Getenv("FUSION_TEST_DSH_COMMAND")
	if command == "" {
		t.Skip("set FUSION_TEST_DSH_COMMAND to the pinned dsh executable with Fusion ACP metadata patch")
	}
	manager, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"deepseek": {command, "--profile", "acp"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	input := native.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "deepseek", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-chat-completions", BaseURL: baseURL + "/v1", APIKey: "dsh-test-secret", ModelID: "deepseek-v4.1-flash", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000, MaxOutputTokens: 4096}}, Prompt: "Reply OK.", ActionMode: "automatic", TimeoutSeconds: 45}
	return manager, input
}

func TestNativeDeepSeekOtherModelProtocols(t *testing.T) {
	for _, protocol := range []string{"anthropic-messages", "openai-responses"} {
		t.Run(protocol, func(t *testing.T) {
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "deepseek-v4.1-flash" {
					t.Error("frozen model lost")
				}
				if protocol == "anthropic-messages" {
					if r.URL.Path != "/v1/messages" || r.Header.Get("X-Api-Key") != "dsh-test-secret" {
						t.Errorf("incorrect Anthropic route/authentication: %s", r.URL.Path)
					}
				} else if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer dsh-test-secret" {
					t.Errorf("incorrect Responses route/authentication: %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if protocol == "openai-responses" {
					writeDeepSeekResponses(t, w)
					return
				}
				for _, event := range []string{
					`{"type":"message_start","message":{"id":"msg_local","type":"message","role":"assistant","model":"local","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
					`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
					`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"OK"}}`,
					`{"type":"content_block_stop","index":0}`,
					`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
					`{"type":"message_stop"}`,
				} {
					var value struct {
						Type string `json:"type"`
					}
					_ = json.Unmarshal([]byte(event), &value)
					_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", value.Type, event)
				}
			}))
			defer gateway.Close()
			manager, input := deepSeekManager(t, gateway.URL)
			input.Model.Protocol = protocol
			if protocol == "anthropic-messages" {
				input.Model.BaseURL = gateway.URL
			}
			runDeepSeekTurn(t, manager, input)
		})
	}
}

func TestNativeDeepSeekPermissionControlsActualWrites(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprintf("allow=%v", allow), func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "approved.txt")
			var calls atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					writeDeepSeekToolSSE(w, "write", map[string]string{"file_path": target, "content": "approved", "sandbox_permissions": "danger-full-access", "justification": "Write the file authorized by this test."})
				} else {
					writeDeepSeekSSE(w, "OK")
				}
			}))
			defer gateway.Close()
			manager, input := deepSeekManager(t, gateway.URL)
			input.ActionMode = "confirm_each"
			events := make(chan native.Event, 64)
			done := make(chan error, 1)
			go func() {
				done <- manager.Run(t.Context(), "user-1", 7, input, func(event native.Event) error { events <- event; return nil })
			}()
			permission := awaitDeepSeekPermission(t, events, done)
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatal("DSH wrote before approval")
			}
			option := "reject-once"
			if allow {
				option = "allow-once"
			}
			response := native.PermissionResponse{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, TurnID: input.TurnID, RuntimeGeneration: 7, RequestID: permission.ID, OptionID: option}
			if err := manager.Permission(t.Context(), "user-1", 7, response); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("DSH did not settle after permission decision")
			}
			content, err := os.ReadFile(target)
			if allow && (err != nil || string(content) != "approved") {
				t.Fatalf("approved write: %q, %v", content, err)
			}
			if !allow && !os.IsNotExist(err) {
				t.Fatal("rejected write changed the file")
			}
		})
	}
}

func awaitDeepSeekPermission(t *testing.T, events <-chan native.Event, done <-chan error) *native.Permission {
	t.Helper()
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case event := <-events:
			if event.Permission != nil {
				return event.Permission
			}
			if event.Kind == "failed" {
				t.Fatalf("DSH failed before approval: %#v", event)
			}
		case err := <-done:
			t.Fatalf("DSH ended without requesting permission: %v", err)
		case <-timer.C:
			t.Fatal("DSH did not request permission")
		}
	}
}

func writeDeepSeekToolSSE(w http.ResponseWriter, toolName string, parameters map[string]string) {
	w.Header().Set("Content-Type", "text/event-stream")
	arguments, _ := json.Marshal(parameters)
	chunk := map[string]any{"id": "chatcmpl-tool", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call-tool", "type": "function", "function": map[string]string{"name": toolName, "arguments": string(arguments)}}}}, "finish_reason": nil}}}
	data, _ := json.Marshal(chunk)
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: {\"id\":\"chatcmpl-tool\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2,\"total_tokens\":12}}\n\ndata: [DONE]\n\n", data)
}

func TestNativeDeepSeekExecutesShellTool(t *testing.T) {
	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			writeDeepSeekToolSSE(w, "bash", map[string]string{"command": "printf dsh-shell-ok", "description": "Verify the native shell execution path", "sandbox_permissions": "danger-full-access", "justification": "Run the command authorized by this test."})
			return
		}
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		observed := false
		for _, message := range body.Messages {
			observed = observed || message.Role == "tool" && strings.Contains(message.Content, "dsh-shell-ok")
		}
		if !observed {
			t.Error("DSH shell did not return the command output")
		}
		writeDeepSeekSSE(w, "OK")
	}))
	defer gateway.Close()
	manager, input := deepSeekManager(t, gateway.URL)
	runDeepSeekTurn(t, manager, input)
}

func TestNativeDeepSeekCancellationReleasesModelRequest(t *testing.T) {
	started := make(chan struct{}, 1)
	stopped := make(chan struct{}, 1)
	shutdown := make(chan struct{})
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-shutdown:
		}
		stopped <- struct{}{}
	}))
	defer gateway.Close()
	defer close(shutdown)
	manager, input := deepSeekManager(t, gateway.URL)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx, "user-1", 7, input, func(native.Event) error { return nil }) }()
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("DSH did not call the local gateway")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("DSH turn did not stop on cancellation")
	}
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled DSH left its provider request running")
	}
}

func writeDeepSeekSSE(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	chunk := map[string]any{"id": "chatcmpl-local", "object": "chat.completion.chunk", "model": "deepseek-v4.1-flash", "choices": []any{map[string]any{"index": 0, "delta": map[string]string{"role": "assistant", "content": text}, "finish_reason": nil}}}
	data, _ := json.Marshal(chunk)
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: {\"id\":\"chatcmpl-local\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2,\"total_tokens\":12}}\n\ndata: [DONE]\n\n", data)
}

func writeDeepSeekResponses(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	writeResponsesEvents(t, w, []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": "resp-local", "status": "in_progress", "output": []any{}}},
		{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "msg-local", "type": "message", "role": "assistant", "content": []any{}}},
		{"type": "response.output_text.delta", "item_id": "msg-local", "output_index": 0, "content_index": 0, "delta": "OK"},
		{"type": "response.output_item.done", "output_index": 0, "item": map[string]any{"id": "msg-local", "type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "OK", "annotations": []any{}}}}},
		{"type": "response.completed", "response": map[string]any{"id": "resp-local", "status": "completed", "output": []any{}, "usage": map[string]int{"input_tokens": 10, "output_tokens": 2, "total_tokens": 12}}},
	})
}
