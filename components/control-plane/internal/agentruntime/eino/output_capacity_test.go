package eino

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestRuntimeUsesModelOutputCapacityOnlyWhenProtocolRequiresIt(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolAnthropicMessages, modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolOpenAIChatCompletions} {
		for _, capacity := range []int{0, 8192, 131072} {
			for _, structured := range []bool{false, true} {
				t.Run(string(protocol)+"/"+fmt.Sprintf("%d/structured=%t", capacity, structured), func(t *testing.T) {
					calls := 0
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						calls++
						var body map[string]json.RawMessage
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
							t.Error(err)
						}
						if protocol == modelconfig.ModelProtocolAnthropicMessages {
							var got int
							_ = json.Unmarshal(body["max_tokens"], &got)
							if got != capacity {
								t.Errorf("max_tokens=%d, model capability=%d", got, capacity)
							}
						} else {
							for _, key := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
								if _, found := body[key]; found {
									t.Errorf("unexpected platform limit %s", key)
								}
							}
						}
						w.Header().Set("Content-Type", "application/json")
						switch protocol {
						case modelconfig.ModelProtocolAnthropicMessages:
							_, _ = w.Write([]byte(`{"id":"msg","type":"message","role":"assistant","content":[{"type":"text","text":"{}"}],"stop_reason":"end_turn"}`))
						case modelconfig.ModelProtocolOpenAIChatCompletions:
							_, _ = w.Write([]byte(`{"id":"chat","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"{}"},"finish_reason":"stop"}]}`))
						default:
							_, _ = w.Write([]byte(`{"id":"resp","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"{}"}]}]}`))
						}
					}))
					defer server.Close()
					request := agentruntime.RuntimeRequest{Protocol: protocol, BaseURL: server.URL, Model: "model", APIKey: "fixture", MaxOutputTokens: capacity, UserMessage: "return JSON", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}}
					if structured {
						request.StructuredOutput = &agentruntime.StructuredOutput{Name: "object", Schema: json.RawMessage(`{"type":"object","additionalProperties":false}`), Strict: true}
					}
					runtime, _ := New()
					result, err := runtime.Run(t.Context(), request)
					if protocol == modelconfig.ModelProtocolAnthropicMessages && capacity == 0 {
						if err == nil || calls != 0 || result.Presentation.FailureReason != "model_output_capacity_unknown" {
							t.Fatalf("missing model capacity: calls=%d reason=%q err=%v", calls, result.Presentation.FailureReason, err)
						}
					} else if err != nil || calls != 1 {
						t.Fatalf("calls=%d err=%v", calls, err)
					}
				})
			}
		}
	}
}
