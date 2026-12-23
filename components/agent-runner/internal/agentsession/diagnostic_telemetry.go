package agentsession

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

func startDiagnosticSpan(ctx context.Context, request sandboxdiagnostic.Request) (context.Context, func(string, error)) {
	ctx, span := otel.Tracer("fusion/agentsession").Start(ctx, "sandbox.diagnostic", trace.WithAttributes(
		attribute.String("fusion.diagnostic.delegation_id", request.DelegationID),
		attribute.String("fusion.diagnostic.context_id", request.ContextID),
		attribute.String("fusion.workspace.id", request.Target.WorkspaceID),
		attribute.String("fusion.diagnostic.target_kind", request.Target.Kind)))
	return ctx, func(status string, err error) {
		span.SetAttributes(attribute.String("fusion.diagnostic.status", status))
		if err != nil {
			span.SetStatus(codes.Error, status)
		} else {
			span.SetStatus(codes.Ok, "")
		}
		span.End()
	}
}

func diagnosticExecutionParent(ctx, session context.Context) context.Context {
	parent := trace.SpanContextFromContext(session)
	if parent.IsValid() {
		return trace.ContextWithSpanContext(ctx, parent)
	}
	return ctx
}
