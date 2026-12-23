package flowplanner

import (
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// Only project known operational categories. Raw errors, provider messages,
// reasoning and tool arguments must never enter durable creation failures.
func planningRuntimeFailure(p agentruntime.RuntimePresentation) error {
	stage := p.FailureStage
	switch stage {
	case "runtime_setup", "runtime_transport", "runtime_loop", "model_request", "model_response", "tool_execution":
	default:
		stage = "unknown"
	}
	message := map[string]string{
		"authentication_failed":         "模型服务拒绝了认证信息",
		"access_denied":                 "模型服务拒绝了当前访问",
		"rate_limited":                  "模型服务请求频率已达到上限",
		"timeout":                       "请求超时",
		"upstream_unavailable":          "模型服务暂时不可用",
		"provider_rejected":             "模型服务拒绝了本次请求",
		"invalid_response":              "模型服务返回内容无法解析",
		"model_output_capacity_unknown": "模型未声明最大输出能力，请在模型配置中补充",
		"output_token_limit":            "模型输出已达到令牌上限",
		"empty_response":                "模型服务返回了空响应",
		"connection_refused":            "无法连接模型服务",
		"dns_failure":                   "无法解析模型服务地址",
		"tls_failure":                   "模型服务安全连接失败",
		"invalid_runtime_request":       "规划运行请求配置无效",
		"invalid_runtime_configuration": "规划运行环境配置无效",
		"invalid_tool_configuration":    "规划工具配置无效",
		"tool_runtime_setup_failed":     "规划工具运行环境初始化失败",
		"tool_budget_exhausted":         "规划工具调用次数已达到上限",
		"model_budget_exhausted":        "规划模型调用次数已达到上限",
		"tool_unavailable":              "模型请求了不可用的规划工具",
		"invalid_tool_arguments":        "规划工具参数无法处理",
		"tool_timeout":                  "规划工具执行超时",
		"request_cancelled":             "规划请求已取消",
		"tool_output_too_large":         "规划工具返回内容超过限制",
		"invalid_tool_output":           "规划工具返回内容未通过校验",
		"tool_invocation_failed":        "规划工具执行失败",
		"transport_failed":              "控制面与规划运行服务的连接失败",
		"runtime_unavailable":           "规划运行服务不可用",
		"protocol_failed":               "规划运行协议处理失败",
	}[p.FailureReason]
	if message == "" {
		return fmt.Errorf("%w: 模型或规划工具调用失败，当前记录缺少具体诊断", ErrPlanningFailed)
	}
	detail := fmt.Sprintf("%s [%s/%s]", message, stage, p.FailureReason)
	if p.FailureStatusCode >= 100 && p.FailureStatusCode <= 599 {
		detail += fmt.Sprintf(" HTTP %d", p.FailureStatusCode)
	}
	switch p.FailureTransportCode {
	case "Unavailable", "DeadlineExceeded", "ResourceExhausted", "Unauthenticated", "PermissionDenied", "Canceled", "Internal", "Unknown":
		detail += " RPC " + p.FailureTransportCode
	}
	return fmt.Errorf("%w: %s", ErrPlanningFailed, detail)
}
