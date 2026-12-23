package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRemoteArrayOutputWorksWithLegacyRuntimeAndLivePolicy(t *testing.T) {
	for _, transport := range []string{"streamable-http", "sse"} {
		t.Run(transport, func(t *testing.T) {
			var calls atomic.Int32
			upstream := mcp.NewServer(&mcp.Implementation{Name: "array-output", Version: "1"}, nil)
			upstream.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}, OutputSchema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `["actual"]`}}, StructuredContent: []string{"actual"}}, nil
			})
			up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
			defer up.Close()
			service := remoteService(t, map[string]string{"upstream.test": up.URL})
			gateway := httptest.NewServer(service.Handler())
			defer gateway.Close()
			service.config.BaseURL = gateway.URL
			request := remoteBinding("streamable-http", "/mcp")
			prepared, err := service.Prepare(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			var session *mcp.ClientSession
			if transport == "sse" {
				session, _ = connectSSE(t, prepared)
			} else {
				client := mcp.NewClient(&mcp.Implementation{Name: "runtime", Version: "1"}, nil)
				session, err = client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: prepared.URL, HTTPClient: &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: prepared.Headers}}}, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = session.Close() }()
			}
			tools, err := session.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(tools.Tools) != 1 || tools.Tools[0].OutputSchema != nil {
				t.Fatalf("legacy runtime received non-object schema: %+v", tools)
			}
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: json.RawMessage(`{}`)})
			if err != nil || result.IsError || result.StructuredContent != nil || len(result.Content) != 1 || result.Content[0].(*mcp.TextContent).Text != `["actual"]` {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if _, err = service.policy(t.Context(), api.PolicyRequest{ConnectionID: prepared.ConnectionID, Enabled: true, AllowedTools: []string{}}); err != nil {
				t.Fatal(err)
			}
			denied, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: json.RawMessage(`{}`)})
			if err == nil && (denied == nil || !denied.IsError) || calls.Load() != 1 {
				t.Fatalf("cached call bypassed policy: %+v %v calls=%d", denied, err, calls.Load())
			}
		})
	}
}

func TestRuntimeOutputCompatibilityPreservesDataAndObjects(t *testing.T) {
	object := map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}}
	for _, schema := range []any{nil, object, map[string]any{"type": "array"}, map[string]any{"anyOf": []any{object, map[string]any{"type": "null"}}}, true} {
		original := &mcp.Tool{Name: "read", InputSchema: object, OutputSchema: schema}
		converted, err := runtimeOutputTool(original)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(schema)
		wantObject := string(raw) == `{"properties":{"ok":{"type":"boolean"}},"type":"object"}`
		if wantObject && (converted != original || converted.OutputSchema == nil) {
			t.Fatal("object schema changed")
		}
		if !wantObject && converted.OutputSchema != nil {
			t.Fatal("non-object schema leaked")
		}
		if schema != nil && original.OutputSchema == nil {
			t.Fatal("mutated upstream schema")
		}
	}
	for _, value := range []any{map[string]any{"ok": true}, []string{"a"}, "text", 123, true, json.RawMessage(`null`)} {
		original := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "upstream"}}, StructuredContent: value, IsError: true}
		converted, err := runtimeOutputResult(original)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(value)
		if raw[0] == '{' {
			if converted != original {
				t.Fatal("object result changed")
			}
			continue
		}
		if converted.StructuredContent != nil || len(converted.Content) != 2 || converted.Content[0].(*mcp.TextContent).Text != "upstream" || converted.Content[1].(*mcp.TextContent).Text != string(raw) || !converted.IsError {
			t.Fatalf("result lost data: %+v", converted)
		}
		if original.StructuredContent == nil || len(original.Content) != 1 {
			t.Fatal("mutated upstream result")
		}
	}
	for _, result := range []*mcp.CallToolResult{nil, {Content: []mcp.Content{&mcp.TextContent{Text: "plain"}}}} {
		got, err := runtimeOutputResult(result)
		if got != result || err != nil {
			t.Fatal("unstructured result changed")
		}
	}
	if _, err := runtimeOutputTool(nil); err == nil {
		t.Fatal("nil tool accepted")
	}
	if _, err := runtimeOutputTool(&mcp.Tool{OutputSchema: make(chan int)}); err == nil {
		t.Fatal("unencodable schema accepted")
	}
	if _, err := runtimeOutputResult(&mcp.CallToolResult{StructuredContent: make(chan int)}); err == nil {
		t.Fatal("unencodable result accepted")
	}
}
