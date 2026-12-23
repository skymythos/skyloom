package eino

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

// A successful SSE handshake can end in a provider error after partial output.
// Exercise the actual SDK boundary: never accept that partial output or expose
// the provider's message, and do not mislabel a declared overload as bad JSON.
func TestAnthropicStreamErrorsPreserveProviderFailure(t *testing.T) {
	tests := []struct{ kind, reason string }{
		{"overloaded_error", "upstream_unavailable"},
		{"api_error", "upstream_unavailable"},
		{"rate_limit_error", "rate_limited"},
		{"timeout_error", "timeout"},
		{"authentication_error", "authentication_failed"},
		{"permission_error", "access_denied"},
		{"invalid_request_error", "provider_rejected"},
		{"not_found_error", "provider_rejected"},
		{"billing_error", "provider_rejected"},
		{"private-unknown-kind", "invalid_response"},
		{"malformed-event", "invalid_response"},
	}
	for _, test := range tests {
		t.Run(test.kind, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			defer slog.SetDefault(previous)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				stream := anthropicTextStream("unfinished private proposal")
				_, _ = io.WriteString(w, stream[:strings.Index(stream, "event: content_block_stop")])
				if test.kind == "malformed-event" {
					_, _ = io.WriteString(w, "event: error\ndata: private-provider-message\n\n")
				} else {
					_, _ = fmt.Fprintf(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":%q,\"message\":\"private-provider-message\"}}\n\n", test.kind)
				}
			}))
			defer server.Close()
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), agentruntime.RuntimeRequest{
				Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: server.URL, APIKey: "private-api-key", Model: "model", UserMessage: "hi", MaxOutputTokens: 1024,
				Budget: agentruntime.RuntimeBudget{MaxModelCalls: 1},
			})
			if !errors.Is(err, ErrInvocation) || result.Text != "" || result.Presentation.FailureStage != "model_response" || result.Presentation.FailureReason != test.reason || result.Presentation.FailureStatusCode != http.StatusOK {
				t.Fatalf("presentation=%#v err=%v", result.Presentation, err)
			}
			encoded, _ := json.Marshal(result)
			for _, secret := range []string{"private-provider-message", "private-api-key", "private-unknown-kind", "unfinished private proposal"} {
				if strings.Contains(string(encoded)+logs.String()+err.Error(), secret) {
					t.Fatalf("private provider data leaked: %s", secret)
				}
			}
			if !strings.Contains(logs.String(), "failureReason="+test.reason) || !strings.Contains(logs.String(), "errorType=") {
				t.Fatalf("missing safe diagnostic metadata: %s", logs.String())
			}
		})
	}
}

func TestProviderFailureDetailsPreserveFailureBoundary(t *testing.T) {
	tests := []struct {
		name, stage, reason, message string
		status                       int
		err                          error
	}{
		{name: "http rejection", status: http.StatusUnauthorized, stage: "model_response", reason: "authentication_failed", message: "模型服务拒绝了认证信息"},
		{name: "connection refused", err: syscall.ECONNREFUSED, stage: "model_request", reason: "connection_refused", message: "无法连接模型服务"},
		{name: "unknown", err: errors.New("private provider detail"), stage: "model_request", reason: "invocation_failed", message: "当前记录未包含具体原因，需根据本轮标识排查"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := providerFailureDetails(test.err, test.status)
			if got.FailureStage != test.stage || got.FailureReason != test.reason || got.FailureMessage != test.message || got.FailureStatusCode != test.status {
				t.Fatalf("details=%#v", got)
			}
		})
	}
}

func TestPostModelFailuresCarrySpecificStage(t *testing.T) {
	tests := []struct {
		name, response, stage, reason string
		maxModelCalls, maxToolCalls   int
	}{
		{name: "malformed tool arguments", response: `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{"}]}`, stage: "tool_execution", reason: "invalid_tool_arguments", maxModelCalls: 2, maxToolCalls: 1},
		{name: "empty Responses tool arguments remain invalid", response: `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":""}]}`, stage: "tool_execution", reason: "invalid_tool_arguments", maxModelCalls: 2, maxToolCalls: 1},
		{name: "unknown tool", response: `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"unknown__v1","arguments":"{}"}]}`, stage: "tool_execution", reason: "tool_unavailable", maxModelCalls: 2, maxToolCalls: 1},
		{name: "model budget", response: `{"id":"resp_tool","object":"response","output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_task_status__v1","arguments":"{}"}]}`, stage: "runtime_loop", reason: "model_budget_exhausted", maxModelCalls: 2, maxToolCalls: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, test.response)
			}))
			defer server.Close()
			executor := &queryToolExecutor{result: json.RawMessage(`{"status":"running"}`)}
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), queryRuntimeRequest(t, server.URL, executor, test.maxModelCalls, test.maxToolCalls, 1024, time.Second))
			if err == nil || result.Presentation.FailureStage != test.stage || result.Presentation.FailureReason != test.reason || result.Presentation.FailureMessage == "" {
				t.Fatalf("presentation=%#v err=%v", result.Presentation, err)
			}
		})
	}
}

func TestAllProtocolsPreserveConnectionRefusedAtActualRequestBoundary(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	baseURL := "http://" + listener.Addr().String()
	_ = listener.Close()
	for _, protocol := range []modelconfig.ModelProtocol{modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolOpenAIChatCompletions, modelconfig.ModelProtocolAnthropicMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			runtime, _ := New()
			result, runErr := runtime.Run(t.Context(), agentruntime.RuntimeRequest{MaxOutputTokens: 65536, Protocol: protocol, BaseURL: baseURL, APIKey: "secret", Model: "model", UserMessage: "hello", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
			if runErr == nil || result.Presentation.FailureStage != "model_request" || result.Presentation.FailureReason != "connection_refused" || result.Presentation.FailureStatusCode != 0 {
				t.Fatalf("presentation=%#v err=%v", result.Presentation, runErr)
			}
		})
	}
}

func TestSuccessfulEmptyResponseIsDistinctFromDecodeFailure(t *testing.T) {
	got := providerFailureDetails(ErrEmptyModelResponse, http.StatusOK)
	if got.FailureStage != "model_response" || got.FailureReason != "empty_response" || got.FailureMessage != "模型服务返回了空响应" {
		t.Fatalf("details=%#v", got)
	}
}

var _ agentruntime.Runtime = (*Runtime)(nil)
