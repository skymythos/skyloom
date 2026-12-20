package codemode

import (
	"context"
	"strconv"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type executionContextKey struct{}

// Trace 仅记录有界关联元数据。即使已采样，源码、参数、证据与结果也只留在内容平面。
func startProgram(ctx context.Context, request Request) (context.Context, trace.Span) {
	attributes := []attribute.KeyValue{
		attribute.String("fusion.codemode.source_digest", Digest(request.Code)),
		attribute.String("fusion.codemode.runtime_digest", Digest(runtimeSource)),
		attribute.String("fusion.codemode.sdk_version", "1"),
	}
	if id, ok := ctx.Value(executionContextKey{}).(string); ok {
		attributes = append(attributes, attribute.String("fusion.codemode.execution_id", id))
	}
	return otel.Tracer("fusion/sandboxdiagnostic/codemode").Start(ctx, "codemode.execute", trace.WithAttributes(attributes...))
}

func endProgram(span trace.Span, result Result, err error) {
	status := result.Status
	code := result.ErrorCode
	if err != nil {
		status, code = "failed", "startup_failed"
	}
	span.SetAttributes(attribute.String("fusion.codemode.status", status), attribute.String("fusion.codemode.error_code", code), attribute.Int("fusion.codemode.query_count", len(result.Calls)))
	if status != "completed" {
		span.SetStatus(codes.Error, code)
	} else {
		span.SetStatus(codes.Ok, "")
	}
	span.End()
}

func tracedQuery(ctx context.Context, call Call, query Query) (jsonResult []byte, code string) {
	ctx, span := otel.Tracer("fusion/sandboxdiagnostic/codemode").Start(ctx, "tool.call", trace.WithAttributes(
		attribute.String("fusion.tool.name", call.Method), attribute.String("fusion.tool.call_id", strconv.Itoa(call.ID))))
	defer span.End()
	value, code := executeQuery(ctx, query, call.Arguments)
	if code != "" {
		span.SetStatus(codes.Error, code)
	} else {
		span.SetStatus(codes.Ok, "")
	}
	return value, code
}
