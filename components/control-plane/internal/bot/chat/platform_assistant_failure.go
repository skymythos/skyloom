package workspaceagent

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// assistantDelegationError 保留可检查的原因，但 Error 和持久回执只展示固定安全分类。
type assistantDelegationError struct {
	failure agentbotv1.PlatformAssistantFailure
	cause   error
}

func (failure *assistantDelegationError) Error() string {
	return failure.failure.Stage + ":" + failure.failure.Code
}
func (failure *assistantDelegationError) Unwrap() error { return failure.cause }

func assistantStageFailure(stage, code string, cause error) error {
	return &assistantDelegationError{failure: agentbotv1.PlatformAssistantFailure{Stage: stage, Code: code}, cause: cause}
}

func assistantErrorCode(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrQueryToolAuthorization):
		return "access_denied"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrConflict):
		return "state_changed"
	case errors.Is(err, ErrCapabilityUnavailable), errors.Is(err, ErrQueryToolUnavailable):
		return "capability_unavailable"
	default:
		return "dependency_failed"
	}
}

func assistantRuntimeFailure(result agentruntime.RuntimeResult, cause error) error {
	code := assistantRuntimeFailureCode(result.Presentation.FailureReason)
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		code = assistantErrorCode(cause)
	}
	return assistantStageFailure(assistantRuntimeFailureStage(result.Presentation.FailureStage), code, errors.Join(ErrRuntimeFailed, cause))
}

func assistantRuntimeFailureStage(stage string) string {
	switch stage {
	case "runtime_setup", "runtime_loop", "model_request", "model_response", "tool_execution":
		return stage
	default:
		return "runtime"
	}
}

func assistantRuntimeFailureCode(reason string) string {
	switch reason {
	case "authentication_failed", "access_denied", "rate_limited", "timeout", "upstream_unavailable", "provider_rejected",
		"invalid_response", "empty_response", "connection_refused", "dns_failure", "tls_failure", "invocation_failed",
		"output_token_limit", "incomplete_tool_call", "invalid_tool_call_batch", "model_budget_exhausted", "tool_budget_exhausted",
		"request_cancelled", "invalid_planner_tool_policy", "invalid_runtime_configuration", "invalid_runtime_request",
		"invalid_tool_configuration", "model_output_capacity_unknown", "tool_runtime_setup_failed", "invalid_commit_receipt",
		"invalid_tool_arguments", "invalid_tool_output", "platform_operation_rejected", "tool_invocation_failed", "tool_no_progress",
		"tool_output_too_large", "tool_timeout", "tool_unavailable":
		return reason
	default:
		return "runtime_failed"
	}
}

func assistantFailureDetails(err error) *agentbotv1.PlatformAssistantFailure {
	if failure, ok := errors.AsType[*assistantDelegationError](err); ok {
		value := failure.failure
		return &value
	}
	return &agentbotv1.PlatformAssistantFailure{Stage: "delegation", Code: assistantErrorCode(err)}
}

func startAssistantDelegationTrace(ctx context.Context, request PlatformAssistantDelegationRequest) (context.Context, func(error) error) {
	ctx, span := otel.Tracer("fusion/platform-assistant").Start(ctx, "platform.assistant.delegation", trace.WithAttributes(
		attribute.String("fusion.workspace.id", request.WorkspaceID),
		attribute.String("fusion.session.id", request.ConversationID),
		attribute.String("source.turn_id", request.TurnID),
		attribute.String("fusion.diagnostic.delegation_id", request.Receipt.DelegationID),
	))
	return ctx, func(err error) error {
		defer span.End()
		if err == nil {
			span.SetStatus(codes.Ok, "")
			return nil
		}
		failure := assistantFailureDetails(err)
		if span.SpanContext().TraceID().IsValid() {
			failure.TraceID = span.SpanContext().TraceID().String()
		}
		span.SetAttributes(attribute.String("fusion.diagnostic.failure_stage", failure.Stage), attribute.String("fusion.diagnostic.failure_code", failure.Code))
		span.SetStatus(codes.Error, failure.Stage+":"+failure.Code)
		// 原始依赖错误可能含模型密钥、响应体或路径，不能传给 RecordError。
		span.RecordError(errors.New(failure.Stage + ":" + failure.Code))
		return &assistantDelegationError{failure: *failure, cause: err}
	}
}
