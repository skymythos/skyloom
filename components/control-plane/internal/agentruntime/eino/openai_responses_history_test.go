package eino

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	openai "github.com/openai/openai-go/v3"
)

// A second assistant_chat turn carries the prior user/assistant exchange as
// History. The Responses API request must encode the assistant history as an
// output message; encoding it as user_input_text is rejected by the SDK before
// any HTTP request is sent, which surfaced as invocation_failed in production.
func TestOpenAIResponsesRuntimeSendsAssistantHistoryAsOutputMessage(t *testing.T) {
	var requests int
	var input []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		var body struct {
			Input []map[string]any `json:"input"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		input = body.Input
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"resp_2","object":"response","usage":{"input_tokens":900,"output_tokens":12,"total_tokens":912},"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"第二轮回复"}]}]}`)
	}))
	defer server.Close()

	runtime, _ := NewOpenAIResponses()
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
		Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "platform-secret", Model: "luna",
		TurnID: "turn-2", WorkspaceID: "workspace-1", SystemPrompt: "You are the platform assistant.", PersonalContext: "用户偏好中文。",
		TrustedContext: `{"userId":"user-1","workspaceId":"workspace-1","workspaceRole":"workspace_admin"}`,
		History: []agentruntime.RuntimeMessage{
			{Role: "user", Text: "你好"},
			{Role: "assistant", Text: "你好，有什么可以帮你？"},
		},
		UserMessage: "第二个问题",
		Budget:      agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 1, MaxToolCalls: 0},
	})
	if err != nil {
		t.Fatalf("Run() second turn failed before/while sending the request: err=%v presentation=%+v requests=%d", err, result.Presentation, requests)
	}
	if requests != 1 || result.Text != "第二轮回复" || result.Usage.ModelCalls != 1 || result.Usage.InputTokens != 900 {
		t.Fatalf("Run() = %#v, requests = %d", result, requests)
	}
	var roles []string
	for _, item := range input {
		role, _ := item["role"].(string)
		roles = append(roles, role)
	}
	if len(input) != 6 || roles[3] != "user" || roles[4] != "assistant" || roles[5] != "user" {
		t.Fatalf("request input roles = %v (items = %d)", roles, len(input))
	}
	assistant := input[4]
	content, _ := assistant["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("assistant history content = %#v", assistant)
	}
	block, _ := content[0].(map[string]any)
	if block["type"] != "output_text" || block["text"] != "你好，有什么可以帮你？" {
		t.Fatalf("assistant history block = %#v", block)
	}
}

func TestRedactedFailureTextStripsCredentialsURLsAndProviderBodies(t *testing.T) {
	t.Parallel()
	request := agentruntime.RuntimeRequest{APIKey: "sk-live-secret-123"}
	err := errors.New(`post https://api.example.com/v1/responses?key=abc failed: Authorization: Bearer sk-live-secret-123 rejected, x-api-key=sk-live-secret-123`)
	text := redactedFailureText(request, err)
	for _, forbidden := range []string{"sk-live-secret-123", "api.example.com", "?key=abc"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("redacted text %q still contains %q", text, forbidden)
		}
	}
	if !strings.Contains(text, "[redacted-url]") || !strings.Contains(text, "[redacted-credential]") {
		t.Fatalf("redacted text = %q", text)
	}
	long := errors.New(strings.Repeat("x", 2*maxLoggedFailureTextBytes))
	if got := redactedFailureText(request, long); len(got) > maxLoggedFailureTextBytes+len("…(truncated)") {
		t.Fatalf("truncated text length = %d", len(got))
	}
	providerErr := &openai.Error{StatusCode: 0}
	if got := redactedFailureText(request, fmt.Errorf("wrapped: %w", providerErr)); got != "provider error status=0 (body redacted)" {
		t.Fatalf("provider error text = %q", got)
	}
}

func TestLogUnclassifiedFailureEmitsRedactedWarning(t *testing.T) {
	var buffer bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buffer, nil)))
	defer slog.SetDefault(previous)

	request := agentruntime.RuntimeRequest{TurnID: "turn-2", WorkspaceID: "workspace-1", APIKey: "sk-secret", Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "luna", History: make([]agentruntime.RuntimeMessage, 2)}
	logUnclassifiedFailure(request, failurePresentation("model_response", "rate_limited", 429, ""), errors.New("ignored"))
	if buffer.Len() != 0 {
		t.Fatalf("classified failure must not log, got %q", buffer.String())
	}
	logUnclassifiedFailure(request, failurePresentation("model_request", "invocation_failed", 0, ""), errors.New(`invalid content block type "user_input_text" with assistant role at https://api.example.com sk-secret`))
	logged := buffer.String()
	for _, needle := range []string{"level=WARN", "turnId=turn-2", "workspaceId=workspace-1", "failureStage=model_request", "historyMessages=2", "errorType=*errors.errorString", "user_input_text", "[redacted-url]", "[redacted-credential]"} {
		if !strings.Contains(logged, needle) {
			t.Fatalf("log %q missing %q", logged, needle)
		}
	}
	for _, forbidden := range []string{"sk-secret", "api.example.com"} {
		if strings.Contains(logged, forbidden) {
			t.Fatalf("log %q leaks %q", logged, forbidden)
		}
	}
}
