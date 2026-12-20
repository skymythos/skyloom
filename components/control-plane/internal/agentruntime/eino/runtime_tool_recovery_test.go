package eino

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// 原生 MCP 的恢复提示不扩展旧 Eino 循环：旧消费者仍安全停止，不获得自动重试或可信终止的新语义。
func TestRuntimeToolRecoveryRetainsLegacyEinoFailureBoundary(t *testing.T) {
	for _, recovery := range []error{agentruntime.ErrRuntimeToolStateChanged, agentruntime.ErrRuntimeToolResourceNotFound, agentruntime.ErrRuntimeToolManagedWorkRequiresDispatch} {
		t.Run(recovery.Error(), func(t *testing.T) {
			var modelCalls, toolCalls atomic.Int32
			server := operationRecoveryProvider(t, &modelCalls, make(chan string, 6))
			request := operationRecoveryRequest(server.URL, &toolCalls, fmt.Errorf("%s: %w", privateOperationError, recovery))
			runtime, err := New()
			if err != nil {
				t.Fatal(err)
			}
			result, err := runtime.Run(t.Context(), request)
			if result.Presentation.FailureReason != "tool_invocation_failed" || toolCalls.Load() != 1 || modelCalls.Load() != 1 || errors.Is(err, agentruntime.ErrPlatformOperationRejected) {
				t.Fatalf("legacy retry/terminal behavior changed: result=%+v err=%v model=%d tool=%d", result.Presentation, err, modelCalls.Load(), toolCalls.Load())
			}
			assertOperationRecoveryResult(t, result, err, "tool_invocation_failed", modelCalls.Load())
		})
	}
}
