package eino

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestRuntimeAcceptsLongTimeoutBudgetAndRejectsOverMax(t *testing.T) {
	t.Parallel()
	protocols := []struct {
		protocol modelconfig.ModelProtocol
		path     string
		response string
		wantText string
	}{
		{
			protocol: modelconfig.ModelProtocolAnthropicMessages,
			path:     "/v1/messages",
			response: anthropicTextStream("long-run-ok"),
			wantText: "long-run-ok",
		},
		{
			protocol: modelconfig.ModelProtocolOpenAIChatCompletions,
			path:     "/v1/chat/completions",
			response: "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"long-run-ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n",
			wantText: "long-run-ok",
		},
		{
			protocol: modelconfig.ModelProtocolOpenAIResponses,
			path:     "/v1/responses",
			response: openAIResponsesTextStream(),
			wantText: "hello split-secret done",
		},
	}
	for _, tc := range protocols {
		t.Run(string(tc.protocol), func(t *testing.T) {
			t.Parallel()
			var sawStream bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					http.NotFound(w, r)
					return
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
					sawStream, _ = body["stream"].(bool)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.response)
			}))
			defer server.Close()

			runtime, err := New()
			if err != nil {
				t.Fatalf("New(): %v", err)
			}
			base := agentruntime.RuntimeRequest{
				MaxOutputTokens: 65536,
				Protocol:        tc.protocol,
				BaseURL:         server.URL,
				APIKey:          "split-secret",
				Model:           "claude-test",
				UserMessage:     "create skill",
				Budget:          agentruntime.RuntimeBudget{Timeout: 15 * time.Minute, MaxModelCalls: 1},
			}
			result, err := runtime.Run(t.Context(), base)
			if err != nil || result.Text != tc.wantText {
				t.Fatalf("Run(15m) result=%#v err=%v", result, err)
			}
			if !sawStream {
				t.Fatalf("%s 15m budget without onDelta should use streaming to avoid non-streaming proxy cutoffs", tc.protocol)
			}

			base.Budget.Timeout = time.Minute
			sawStream = false
			result, err = runtime.Run(t.Context(), base)
			if err != nil || result.Text != tc.wantText {
				t.Fatalf("Run(1m) result=%#v err=%v", result, err)
			}
			if !sawStream {
				t.Fatalf("%s 1m budget should use streaming to avoid non-streaming proxy cutoffs", tc.protocol)
			}

			base.Budget.Timeout = maxQueryTimeout
			result, err = runtime.Run(t.Context(), base)
			if err != nil || result.Text != tc.wantText {
				t.Fatalf("Run(maxQueryTimeout) result=%#v err=%v", result, err)
			}

			base.Budget.Timeout = time.Minute
			sawStream = false
			result, err = runtime.Run(t.Context(), base)
			if err != nil || result.Text != tc.wantText {
				t.Fatalf("Run(1m) result=%#v err=%v", result, err)
			}
			if !sawStream {
				t.Fatalf("%s 1m budget should use streaming to avoid non-streaming proxy cutoffs", tc.protocol)
			}

			base.Budget.Timeout = maxQueryTimeout + time.Second
			if _, err := runtime.Run(t.Context(), base); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("Run(over max) err=%v, want ErrInvalidRequest", err)
			}
		})
	}
}

func TestToolCallOutcomePhaseMarksMCPIsErrorAsFailed(t *testing.T) {
	t.Parallel()
	if got := toolCallOutcomePhase(json.RawMessage(`{"content":"ok"}`)); got != agentruntime.RuntimeCallCompleted {
		t.Fatalf("normal output phase = %q, want completed", got)
	}
	if got := toolCallOutcomePhase(json.RawMessage(`{"content":"403 forbidden","isError":true}`)); got != agentruntime.RuntimeCallFailed {
		t.Fatalf("isError output phase = %q, want failed", got)
	}
}
