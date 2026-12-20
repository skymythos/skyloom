package eino

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestAnthropicCacheCreationUsageReachesCallAndResult(t *testing.T) {
	stream := strings.ReplaceAll(anthropicTextStream("done"), `"input_tokens":1`, `"input_tokens":3,"cache_read_input_tokens":2,"cache_creation_input_tokens":4`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
	}))
	defer server.Close()
	var callUsage agentruntime.Usage
	runtime, _ := New()
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
		MaxOutputTokens: 65536, Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "secret", Model: "claude", UserMessage: "hi",
		Budget: agentruntime.RuntimeBudget{MaxModelCalls: 1},
		Observer: agentruntime.RuntimeObserverFunc(func(_ context.Context, call agentruntime.RuntimeCallObservation) {
			if call.Kind == agentruntime.RuntimeCallModel && call.Phase == agentruntime.RuntimeCallCompleted {
				callUsage = call.Usage
			}
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	for label, usage := range map[string]agentruntime.Usage{"call": callUsage, "result": result.Usage} {
		if usage.InputTokens != 9 || usage.CacheReadTokens != 2 || usage.CacheWriteTokens != 4 || usage.OutputTokens != 1 {
			t.Errorf("%s usage = %+v", label, usage)
		}
	}
}

func TestOpenAIChatUsageDoesNotInferCacheCreation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chat","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":1,"total_tokens":10,"prompt_tokens_details":{"cached_tokens":2}}}`)
	}))
	defer server.Close()
	runtime, _ := New()
	result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
		Protocol: modelconfig.ModelProtocolOpenAIChatCompletions, BaseURL: server.URL, APIKey: "secret", Model: "chat", UserMessage: "hi",
		Budget: agentruntime.RuntimeBudget{Timeout: 30 * time.Second, MaxModelCalls: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Usage.InputTokens != 9 || result.Usage.CacheReadTokens != 2 || result.Usage.CacheWriteTokens != 0 {
		t.Fatalf("OpenAI Chat usage = %+v", result.Usage)
	}
}
