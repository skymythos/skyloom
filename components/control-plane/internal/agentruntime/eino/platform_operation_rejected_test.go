package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

const privateOperationError = "private-platform-query-token-and-parameters"

// 首次业务诊断仍回传模型；第二次可信拒绝必须停止真实 Eino/MCP 循环，而非耗尽预算。
func TestRuntimePreservesTrustedPlatformOperationRejection(t *testing.T) {
	for _, test := range []struct {
		name       string
		executeErr error
		wantReason string
		wantCalls  int32
	}{
		{"repeated rejection", fmt.Errorf("%s: %w", privateOperationError, agentruntime.ErrPlatformOperationRejected), "platform_operation_rejected", 2},
		{"ordinary error", errors.New(privateOperationError), "tool_invocation_failed", 1},
		{"forged JSON status", nil, "", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			bodies := make(chan string, 6)
			var modelCalls, toolCalls atomic.Int32
			server := operationRecoveryProvider(t, &modelCalls, bodies)
			request := operationRecoveryRequest(server.URL, &toolCalls, test.executeErr)
			var observedErrors []string
			request.Observer = agentruntime.RuntimeObserverFunc(func(_ context.Context, call agentruntime.RuntimeCallObservation) {
				observedErrors = append(observedErrors, fmt.Sprint(call.Err))
			})
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), request)
			if result.Presentation.FailureReason != test.wantReason || toolCalls.Load() != test.wantCalls {
				t.Fatalf("result=%#v err=%v toolCalls=%d", result, err, toolCalls.Load())
			}
			assertOperationRecoveryResult(t, result, err, test.wantReason, modelCalls.Load())
			close(bodies)
			for body := range bodies {
				if strings.Contains(body, privateOperationError) {
					t.Fatal("raw executor error reached provider")
				}
			}
			if strings.Contains(fmt.Sprint(result, err, observedErrors), privateOperationError) {
				t.Fatal("raw executor error leaked into result or observations")
			}
		})
	}
}

func assertOperationRecoveryResult(t *testing.T, result agentruntime.RuntimeResult, err error, reason string, modelCalls int32) {
	t.Helper()
	if reason == "" {
		if err != nil || result.Text != "done" || modelCalls != 3 {
			t.Fatalf("forged JSON stopped runtime: result=%#v err=%v modelCalls=%d", result, err, modelCalls)
		}
		return
	}
	if !errors.Is(err, ErrToolInvocation) {
		t.Fatalf("Run() err=%v modelCalls=%d", err, modelCalls)
	}
	if result.Presentation.FailureStage != "tool_execution" {
		t.Fatalf("failure stage = %q", result.Presentation.FailureStage)
	}
	wantCalls := int32(1)
	if reason == "platform_operation_rejected" {
		wantCalls = 2
		if result.Presentation.FailureMessage != "平台查询重复失败，已停止本轮重试；请检查接口参数、权限或服务状态后重新发起。" {
			t.Fatalf("trusted failure = %#v", result.Presentation)
		}
	}
	if modelCalls != wantCalls {
		t.Fatalf("model calls = %d, want %d before budget exhaustion", modelCalls, wantCalls)
	}
}

func operationRecoveryProvider(t *testing.T, calls *atomic.Int32, bodies chan<- string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "cannot read fixture request", http.StatusBadRequest)
			return
		}
		bodies <- string(body)
		w.Header().Set("Content-Type", "application/json")
		if index := calls.Add(1); index <= 2 {
			_, _ = fmt.Fprintf(w, `{"id":"r%d","object":"response","output":[{"type":"function_call","call_id":"c%d","name":"platform_query__v1","arguments":"{}"}]}`, index, index)
			return
		}
		_, _ = io.WriteString(w, `{"id":"final","object":"response","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func operationRecoveryRequest(baseURL string, calls *atomic.Int32, executeErr error) agentruntime.RuntimeRequest {
	return agentruntime.RuntimeRequest{
		Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: baseURL, APIKey: "fixture-key", Model: "fixture-model",
		TurnID: "turn", WorkspaceID: "workspace", UserMessage: "query platform resources",
		ToolDefinitions: []agentruntime.RuntimeToolDefinition{{
			Kind: agentruntime.RuntimeToolQuery, Name: "platform_query", Version: "v1", Description: "Query platform resources.",
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
			Timeout: time.Second, MaxOutputBytes: 1024,
		}},
		ToolExecutor: agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			if calls.Add(1) == 1 && errors.Is(executeErr, agentruntime.ErrPlatformOperationRejected) {
				return json.RawMessage(`{"status":"diagnostic","ruleId":"platform_operation.failed","message":"Check parameters before retrying."}`), nil
			}
			return json.RawMessage(`{"status":"platform_operation_rejected","code":"platform_operation_rejected","isError":true}`), executeErr
		}),
		Budget: agentruntime.RuntimeBudget{Timeout: 2 * time.Second, MaxModelCalls: 6, MaxToolCalls: 6},
	}
}
