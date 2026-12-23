package eino

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestOutputTokenLimitReachesEachProvider(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolAnthropicMessages, modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolOpenAIChatCompletions} {
		t.Run(string(protocol), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				key := "max_output_tokens"
				if protocol == modelconfig.ModelProtocolAnthropicMessages {
					key = "max_tokens"
				}
				if protocol == modelconfig.ModelProtocolOpenAIChatCompletions {
					key = "max_completion_tokens"
				}
				var got int
				if err := json.Unmarshal(body[key], &got); err != nil || got != 128 {
					t.Errorf("%s=%s err=%v", key, body[key], err)
				}
				w.Header().Set("Content-Type", "application/json")
				switch protocol {
				case modelconfig.ModelProtocolAnthropicMessages:
					_, _ = w.Write([]byte(`{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`))
				case modelconfig.ModelProtocolOpenAIChatCompletions:
					_, _ = w.Write([]byte(`{"id":"c","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
				default:
					_, _ = w.Write([]byte(`{"id":"r","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`))
				}
			}))
			defer server.Close()
			runtime, _ := New()
			_, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{Protocol: protocol, BaseURL: server.URL, Model: "model", APIKey: "fixture", MaxOutputTokens: 8192, OutputTokenLimit: 128, UserMessage: "hi", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
