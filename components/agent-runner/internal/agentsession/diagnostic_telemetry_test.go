package agentsession

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func diagnosticTraceExporter(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous); _ = provider.Shutdown(context.WithoutCancel(t.Context())) })
	return exporter
}

func TestDiagnosticSpanRecordsSafeManagerOutcome(t *testing.T) {
	exporter := diagnosticTraceExporter(t)
	manager, _, _ := diagnosticTestManager(t, "codex")
	request := diagnosticRequest("inspect")
	request.Origin = diagnosticArtifactRequest().Origin
	if _, err := manager.Diagnose(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	request.Target.Generation--
	if _, err := manager.Diagnose(t.Context(), request); err == nil {
		t.Fatal("stale target accepted")
	}
	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("diagnostic spans=%d", len(spans))
	}
	if spans[0].Name != "sandbox.diagnostic" || spans[0].Status.Code != codes.Ok || spans[1].Status.Code != codes.Error {
		t.Fatalf("incorrect diagnostic terminal spans: %+v", spans)
	}
	for _, span := range spans {
		for _, attribute := range span.Attributes {
			if strings.Contains(attribute.Value.AsString(), "secret") {
				t.Fatal("model credential entered diagnostic span")
			}
		}
	}
}

func TestDiagnosticSpanParentsCodeExecutionAcrossLocalMCP(t *testing.T) {
	exporter := diagnosticTraceExporter(t)
	manager, cwd, _ := diagnosticTestManager(t, "codex")
	manager.cfg.DisableDiagnosticCodeMode = false
	request := diagnosticRequest("inspect")
	request.Origin = diagnosticArtifactRequest().Origin
	ctx, finish := startDiagnosticSpan(t.Context(), request)
	input, _, err := manager.prepareDiagnostic(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	servers, cleanup, err := manager.prepareDiagnosticCodeMode(ctx, request, input, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	session := connectDiagnosticCodeMCP(t, servers[0].URL, servers[0].Headers[0].Value)
	stopCollection := startDiagnosticArtifactCollection(t, manager, request)
	defer stopCollection()
	receipt := callDiagnosticProgram(t, session, `export default async function(input, diagnostic) { return await diagnostic.readFile({path: "evidence.txt"}); }`)
	if receipt.Status != "completed" {
		t.Fatalf("execution failed: %+v", receipt)
	}
	cleanup()
	finish("completed", nil)
	spans := exporter.GetSpans()
	if len(spans) != 3 {
		t.Fatalf("expected diagnostic/execution/query spans, got %d", len(spans))
	}
	query, execution, diagnostic := spans[0], spans[1], spans[2]
	if diagnostic.Name != "sandbox.diagnostic" || execution.Name != "codemode.execute" || query.Name != "tool.call" {
		t.Fatalf("unexpected spans: %+v", spans)
	}
	if execution.Parent.SpanID() != diagnostic.SpanContext.SpanID() || query.Parent.SpanID() != execution.SpanContext.SpanID() {
		t.Fatal("local MCP lost actual diagnostic parent relationship")
	}
}
