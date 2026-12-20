package eino

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

// 读取真实 SDK 发出的请求，避免只测 messages() 而遗漏各供应商系统提示转换。
func TestRuntimeTrustedContextPromptDistinguishesIdentityFromResourceScope(t *testing.T) {
	for _, test := range []struct {
		protocol modelconfig.ModelProtocol
		response string
	}{
		{modelconfig.ModelProtocolOpenAIResponses, `{"id":"r1","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`},
		{modelconfig.ModelProtocolOpenAIChatCompletions, `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`},
		{modelconfig.ModelProtocolAnthropicMessages, `{"id":"m1","type":"message","role":"assistant","model":"fixture","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`},
	} {
		t.Run(string(test.protocol), func(t *testing.T) {
			requests := make(chan json.RawMessage, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, "invalid fixture request", http.StatusBadRequest)
					return
				}
				requests <- body
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, test.response)
			}))
			defer server.Close()
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
				Protocol: test.protocol, BaseURL: server.URL, Model: "fixture", APIKey: "fixture-key", MaxOutputTokens: 1024,
				UserMessage: "query workspace resources", TrustedContext: `{"userId":"user-current","workspaceId":"workspace-current"}`,
				Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1},
			})
			if err != nil || result.Text != "done" {
				t.Fatalf("Run() result=%#v err=%v", result, err)
			}
			assertTrustedResourceScopePrompt(t, string(<-requests))
		})
	}
}

func assertTrustedResourceScopePrompt(t *testing.T, body string) {
	t.Helper()
	for _, expected := range []string{
		"TrustedRequestContext", "Do not ask the user for identifiers already present", "user-current", "workspace-current",
		"Do not include userId, workspaceRole, platformRole, or credentials in tool arguments",
		"Resource scope fields such as workspaceId may be supplied only when the tool schema or operation describe declares them",
		"Dedicated Workspace tools without resource scope fields keep their automatic Conversation Workspace binding",
		"do not assume generic platform operations automatically bind resource scope",
		"Authorization is still enforced only by the Control Plane",
	} {
		if !strings.Contains(body, expected) {
			t.Errorf("provider request is missing prompt rule %q", expected)
		}
	}
	if strings.Contains(body, "do not include userId, workspaceId, workspaceRole, or platformRole") {
		t.Error("provider request still globally forbids resource workspaceId")
	}
}
