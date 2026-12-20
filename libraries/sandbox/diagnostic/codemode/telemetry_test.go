package codemode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestExecutionTraceLinksQueriesWithoutSourceOrEvidenceBodies(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	defer func() { otel.SetTracerProvider(previous); _ = provider.Shutdown(t.Context()) }()
	ctx, parent := provider.Tracer("diagnostic-test").Start(t.Context(), "sandbox.diagnostic")
	journal, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	tools := Tools{"inspectTask": func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{"private":"evidence-content"}`), nil
	}}
	request := Request{Code: `export default (_,d)=>d.inspectTask({private:'argument-content'})`, Input: json.RawMessage(`{}`)}
	id, result, err := journal.Execute(ctx, "trusted-source-identity", testRunner(t), request, tools)
	if err != nil || result.Status != "completed" {
		t.Fatalf("execute %+v %v", result, err)
	}
	parent.End()
	spans := exporter.GetSpans()
	if len(spans) != 3 {
		t.Fatalf("expected diagnostic -> execution -> query: %d", len(spans))
	}
	query, execution, diagnostic := spans[0], spans[1], spans[2]
	if query.Name != "tool.call" || execution.Name != "codemode.execute" || query.Parent.SpanID() != execution.SpanContext.SpanID() || execution.Parent.SpanID() != diagnostic.SpanContext.SpanID() {
		t.Fatal("lost actual execution parent relationship")
	}
	foundID := false
	for _, span := range spans {
		for _, attr := range span.Attributes {
			value := attr.Value.String()
			for _, private := range []string{"evidence-content", "argument-content", "export default", "trusted-source-identity"} {
				if strings.Contains(value, private) {
					t.Errorf("private content in span %s", attr.Key)
				}
			}
			if attr.Key == attribute.Key("fusion.codemode.execution_id") && value == id {
				foundID = true
			}
		}
	}
	if !foundID {
		t.Fatal("missing durable execution correlation")
	}
}
