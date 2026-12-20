package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestUntrustedToolDefinitionsAreBoundedAndCannotPanicServer(t *testing.T) {
	good := func() *mcp.Tool { return &mcp.Tool{Name: "valid", InputSchema: map[string]any{"type": "object"}} }
	for _, tool := range []*mcp.Tool{
		nil, {Name: "bad name", InputSchema: map[string]any{"type": "object"}},
		{Name: "missing"}, {Name: "scalar", InputSchema: true},
		{Name: "array", InputSchema: map[string]any{"type": "array"}},
		{Name: "broken", InputSchema: json.RawMessage(`{"`)},
		{Name: "bad-output", InputSchema: map[string]any{"type": "object"}, OutputSchema: make(chan int)},
	} {
		if err := validateTools([]*mcp.Tool{tool}); !errors.Is(err, ErrUpstream) {
			t.Fatalf("invalid declaration accepted: %+v, %v", tool, err)
		}
	}
	if validateTools([]*mcp.Tool{good()}) != nil || validateTools(nil) != nil {
		t.Fatal("valid tool list rejected")
	}
	if validateTools([]*mcp.Tool{good(), good()}) == nil || validateTools(make([]*mcp.Tool, 1001)) == nil {
		t.Fatal("duplicate or oversized directory accepted")
	}
	large := good()
	large.Description = strings.Repeat("x", 2<<20)
	if validateTools([]*mcp.Tool{large}) == nil {
		t.Fatal("oversized declaration accepted")
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "validation", Version: "1"}, nil)
	handler := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) { return nil, nil }
	if err := addTool(server, good(), handler); err != nil {
		t.Fatal(err)
	}
	bad := good()
	bad.InputSchema = map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "object", "x-mcp-header": "invalid"}}}
	if err := addTool(server, bad, handler); !errors.Is(err, ErrUpstream) {
		t.Fatal("SDK declaration panic was not rejected", err)
	}
}
