package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestUnknownInvocationFailureDoesNotClaimProviderRejection(t *testing.T) {
	for _, status := range []int{0, http.StatusOK} {
		if got := providerFailureReason(errors.New("transport or decoding failure"), status); got != "invocation_failed" {
			t.Fatalf("status=%d reason=%q", status, got)
		}
	}
	if got := providerFailureReason(errors.New("bad request"), http.StatusBadRequest); got != "provider_rejected" {
		t.Fatalf("reason=%q", got)
	}
}

func TestRuntimeTimeoutRetainsCategoryForRemoteTransport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(200 * time.Millisecond):
		}
	}))
	defer server.Close()
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages, modelconfig.ModelProtocolOpenAIResponses} {
		t.Run(string(protocol), func(t *testing.T) {
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: protocol, BaseURL: server.URL + "/v1", APIKey: "secret", Model: "test", UserMessage: "help", Budget: agentruntime.RuntimeBudget{Timeout: 20 * time.Millisecond, MaxModelCalls: 1}})
			if !errors.Is(err, context.DeadlineExceeded) || result.Presentation.FailureReason != "timeout" {
				t.Fatalf("reason=%q err=%v", result.Presentation.FailureReason, err)
			}
		})
	}
}

func TestProviderPresentationAcrossProtocols(t *testing.T) {
	cases := []struct {
		protocol modelconfig.ModelProtocol
		response string
	}{
		{modelconfig.ModelProtocolOpenAIChatCompletions, `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"answer","reasoning_content":"public reason"},"finish_reason":"stop"}]}`},
		{modelconfig.ModelProtocolAnthropicMessages, `{"id":"m1","type":"message","role":"assistant","model":"test","content":[{"type":"thinking","thinking":"public reason","signature":"opaque-secret"},{"type":"text","text":"answer"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`},
		{modelconfig.ModelProtocolOpenAIResponses, `{"id":"r1","object":"response","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"public reason"}],"encrypted_content":"opaque-secret"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`},
	}
	for _, tc := range cases {
		t.Run(string(tc.protocol), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Trace-Id", "provider-trace-1")
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: tc.protocol, BaseURL: server.URL + "/v1", APIKey: "secret", Model: "test", UserMessage: "help", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
			if err != nil || result.Text != "answer" || result.Presentation.Reasoning != "public reason" || len(result.Presentation.TraceIDs) != 1 || result.Presentation.TraceIDs[0] != "provider-trace-1" {
				t.Fatalf("result=%#v err=%v", result, err)
			}
		})
	}
}

func TestProviderFailureRetainsTraceAndSafeCategoryWithoutResponseBody(t *testing.T) {
	for _, status := range []struct {
		code   int
		reason string
	}{{http.StatusUnauthorized, "authentication_failed"}, {http.StatusForbidden, "access_denied"}, {http.StatusTooManyRequests, "rate_limited"}, {http.StatusServiceUnavailable, "upstream_unavailable"}} {
		for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages, modelconfig.ModelProtocolOpenAIResponses} {
			t.Run(string(protocol)+fmt.Sprintf("/%d", status.code), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("X-Trace-Id", "failed-trace")
					w.WriteHeader(status.code)
					_, _ = w.Write([]byte(`{"error":{"message":"private failure body"}}`))
				}))
				defer server.Close()
				runtime, _ := New()
				result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: protocol, BaseURL: server.URL + "/v1", APIKey: "secret", Model: "test", UserMessage: "help", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
				if err == nil || result.Text != "" || result.Presentation.Reasoning != "" || result.Presentation.FailureReason != status.reason || len(result.Presentation.TraceIDs) != 1 || result.Presentation.TraceIDs[0] != "failed-trace" {
					t.Fatalf("result=%#v err=%v", result, err)
				}
				if strings.Contains(result.Presentation.FailureReason, "private") {
					t.Fatalf("failure reason leaked provider body: %q", result.Presentation.FailureReason)
				}
			})
		}
	}
}

func TestPresentationRetainsToolLoopRounds(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Trace-Id", fmt.Sprintf("trace-%d", index))
		if index == 1 {
			_, _ = w.Write([]byte(`{"id":"r1","object":"response","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"first reason"}]},{"type":"function_call","call_id":"c1","name":"get_task_status__v1","arguments":"{}"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"r2","object":"response","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"second reason"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`))
	}))
	defer server.Close()
	runtime, _ := New()
	result, err := runtime.Run(t.Context(), queryRuntimeRequest(t, server.URL, &queryToolExecutor{result: json.RawMessage(`{}`)}, 2, 1, 1024, time.Second))
	if err != nil || result.Presentation.Reasoning != "first reason\n\nsecond reason" || len(result.Presentation.TraceIDs) != 2 || result.Presentation.TraceIDs[0] != "trace-1" || result.Presentation.TraceIDs[1] != "trace-2" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

// delayedDeadlineContext models an expired budget whose timer callback has not
// propagated cancellation yet. HTTP clients have an independent timeout timer.
type delayedDeadlineContext struct {
	context.Context
	deadline time.Time
}

func (c delayedDeadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestRuntimeTimeoutBeforeContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(200 * time.Millisecond):
		}
	}))
	defer server.Close()
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages, modelconfig.ModelProtocolOpenAIResponses} {
		t.Run(string(protocol), func(t *testing.T) {
			ctx := delayedDeadlineContext{Context: t.Context(), deadline: time.Now().Add(10 * time.Millisecond)}
			runtime, _ := New()
			result, err := runtime.Run(ctx, agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: protocol, BaseURL: server.URL + "/v1", APIKey: "test", Model: "test", UserMessage: "help", Budget: agentruntime.RuntimeBudget{Timeout: 20 * time.Millisecond, MaxModelCalls: 1}})
			if ctx.Err() != nil {
				t.Fatalf("parent cancellation was not delayed: %v", ctx.Err())
			}
			if !errors.Is(err, context.DeadlineExceeded) || result.Presentation.FailureReason != "timeout" {
				t.Fatalf("reason=%q err=%v", result.Presentation.FailureReason, err)
			}
		})
	}
}

func TestRuntimeUserCancellationIsNotTimeout(t *testing.T) {
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages, modelconfig.ModelProtocolOpenAIResponses} {
		t.Run(string(protocol), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				cancel()
				select {
				case <-r.Context().Done():
				case <-time.After(200 * time.Millisecond):
				}
			}))
			defer server.Close()
			runtime, _ := New()
			result, err := runtime.Run(ctx, agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: protocol, BaseURL: server.URL + "/v1", APIKey: "test", Model: "test", UserMessage: "help", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
			if !errors.Is(err, context.Canceled) || result.Presentation.FailureReason == "timeout" {
				t.Fatalf("reason=%q err=%v", result.Presentation.FailureReason, err)
			}
		})
	}
}
