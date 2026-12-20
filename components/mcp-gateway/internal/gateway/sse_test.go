package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type sseWire struct {
	mu       sync.Mutex
	endpoint string
}

func (w *sseWire) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost {
		w.mu.Lock()
		w.endpoint = r.URL.String()
		w.mu.Unlock()
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (w *sseWire) messageURL(t *testing.T) *url.URL {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	endpoint, err := url.Parse(w.endpoint)
	if err != nil || endpoint.Query().Get("sessionid") == "" {
		t.Fatal("SSE did not announce a message endpoint", err)
	}
	return endpoint
}

func connectSSE(t *testing.T, prepared api.Prepared) (*mcp.ClientSession, *sseWire) {
	t.Helper()
	wire := &sseWire{}
	client := &http.Client{Transport: headerTransport{base: wire, headers: prepared.Headers}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	endpoint := strings.Replace(prepared.URL, "/mcp/", "/sse/", 1)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "legacy-acceptance", Version: "1"}, nil).Connect(ctx, &mcp.SSEClientTransport{Endpoint: endpoint, HTTPClient: client}, nil)
	if err != nil {
		t.Fatal("SSE connection failed", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, wire
}

func TestSSEDiscoveryExecutionAndLiveCatalog(t *testing.T) {
	s, _, calls := fixture(t)
	q := binding()
	q.Source.AllowedTools = nil
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	setSSEPolicy(t, s, p.ConnectionID, []string{"read"}, true)
	session, _ := connectSSE(t, p)
	if got := session.InitializeResult().ProtocolVersion; got == "2026-07-28" {
		t.Fatal("legacy SSE advertised a Streamable-only protocol version")
	}
	if tools := session.InitializeResult().Capabilities.Tools; tools == nil || tools.ListChanged {
		t.Fatal("gateway must expose pull-based tools without refresh notification loops")
	}
	assertSSETools(t, session, "read")
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
	if err != nil || result.IsError || calls.Load() != 1 {
		t.Fatalf("SSE execution failed: %+v %v calls=%d", result, err, calls.Load())
	}
	setSSEPolicy(t, s, p.ConnectionID, []string{}, true)
	assertSSETools(t, session)
	result, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
	if (err == nil && !result.IsError) || calls.Load() != 1 {
		t.Fatal("existing SSE session bypassed tool revocation", result, err)
	}
	setSSEPolicy(t, s, p.ConnectionID, []string{"write"}, true)
	assertSSETools(t, session, "write")
	result, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "write", Arguments: map[string]any{}})
	if err != nil || result.IsError || calls.Load() != 2 {
		t.Fatal("refreshed SSE tool could not execute", result, err)
	}
	setSSEPolicy(t, s, p.ConnectionID, nil, false)
	if _, err := session.ListTools(t.Context(), nil); err == nil {
		t.Fatal("disabled binding exposed its old SSE catalog")
	}
}

func setSSEPolicy(t *testing.T, s *Service, id string, tools []string, enabled bool) {
	t.Helper()
	if _, err := s.policy(t.Context(), api.PolicyRequest{ConnectionID: id, AllowedTools: tools, Enabled: enabled}); err != nil {
		t.Fatal(err)
	}
}

func assertSSETools(t *testing.T, session *mcp.ClientSession, names ...string) {
	t.Helper()
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != len(names) {
		t.Fatalf("SSE tools: %+v %v", tools, err)
	}
	for i, name := range names {
		if tools.Tools[i].Name != name {
			t.Fatal("SSE returned a stale tool catalog")
		}
	}
}

func TestOpenAPIToolExecutesThroughSSE(t *testing.T) {
	s, _, _ := fixture(t)
	var calls int
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/hello" || r.Header.Get("X-Api-Key") != "personal-secret" {
			t.Error("OpenAPI mapping or credential lost")
		}
		return &http.Response{StatusCode: 204, Header: http.Header{}, Body: http.NoBody}, nil
	})}
	q := binding()
	q.Source.Type, q.Source.URL, q.Source.AllowedTools = "openapi", "http://api.test", nil
	q.Source.Document = `{"openapi":"3.1.0","info":{"title":"test","version":"1"},"paths":{"/hello":{"get":{"operationId":"hello","responses":{"204":{"description":"ok"}}}}}}`
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := connectSSE(t, p)
	assertSSETools(t, session, "hello")
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "hello", Arguments: json.RawMessage(`{}`)})
	if err != nil || result.IsError || calls != 1 {
		t.Fatal("SSE-to-HTTP execution failed", result, err, calls)
	}
}
