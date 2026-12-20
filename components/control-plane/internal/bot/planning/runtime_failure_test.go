package flowplanner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func TestRuntimeAgentPreservesSafeFailureCategory(t *testing.T) {
	for _, tc := range []struct {
		name         string
		presentation agentruntime.RuntimePresentation
		want         string
	}{
		{"tool", agentruntime.RuntimePresentation{FailureStage: "tool_execution", FailureReason: "tool_invocation_failed"}, "规划工具执行失败 [tool_execution/tool_invocation_failed]"},
		{"authentication", agentruntime.RuntimePresentation{FailureStage: "model_response", FailureReason: "authentication_failed", FailureStatusCode: 401}, "模型服务拒绝了认证信息 [model_response/authentication_failed] HTTP 401"},
		{"unknown output capacity", agentruntime.RuntimePresentation{FailureStage: "runtime_setup", FailureReason: "model_output_capacity_unknown"}, "模型未声明最大输出能力，请在模型配置中补充 [runtime_setup/model_output_capacity_unknown]"},
		{"output limit", agentruntime.RuntimePresentation{FailureStage: "model_response", FailureReason: "output_token_limit", FailureStatusCode: 200}, "模型输出已达到令牌上限 [model_response/output_token_limit] HTTP 200"},
		{"timeout", agentruntime.RuntimePresentation{FailureStage: "model_request", FailureReason: "timeout"}, "请求超时 [model_request/timeout]"},
		{"remote", agentruntime.RuntimePresentation{FailureStage: "runtime_transport", FailureReason: "runtime_unavailable", FailureTransportCode: "Unavailable"}, "规划运行服务不可用 [runtime_transport/runtime_unavailable] RPC Unavailable"},
		{"unknown", agentruntime.RuntimePresentation{FailureStage: "private-stage", FailureReason: "private-reason", FailureMessage: "private-body"}, "模型或规划工具调用失败，当前记录缺少具体诊断"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.presentation.Reasoning = "private-reasoning"
			runtime := runtimeAgentRuntime{run: func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				return agentruntime.RuntimeResult{Presentation: tc.presentation}, errors.New("private-error secret")
			}}
			agent := newRuntimeAgentForTest(t, runtime, newRuntimeAgentSession())
			_, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
			if !errors.Is(err, ErrPlanningFailed) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("failure = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "secret") {
				t.Fatalf("raw diagnostic leaked: %v", err)
			}
		})
	}
}
