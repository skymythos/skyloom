package sessionmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRequestIDWrapperDerivesStableScopedIDAndOverwritesCallerHeader(t *testing.T) {
	var ids []string
	handler := withRequestID(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		ids = append(ids, request.Header.Get("X-Fusion-MCP-Request-ID"))
		body, _ := io.ReadAll(request.Body)
		if string(body) != `{"jsonrpc":"2.0","id":7,"method":"tools/call"}` {
			t.Fatalf("body = %s", body)
		}
	}), "conversation\x00turn\x00locator")
	for i := 0; i < 2; i++ {
		request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call"}`))
		request.Header.Set("X-Fusion-MCP-Request-ID", "forged")
		handler.ServeHTTP(httptest.NewRecorder(), request)
	}
	if len(ids) != 2 || ids[0] == "" || ids[0] == "forged" || ids[0] != ids[1] {
		t.Fatalf("ids = %#v", ids)
	}
}

func TestRequestIDWrapperRejectsOversizedBodyBeforeOrdinaryToolHandler(t *testing.T) {
	called := false
	handler := withRequestID(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }), "scope")
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(strings.Repeat("x", (2<<20)+1)))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusRequestEntityTooLarge || called {
		t.Fatalf("status = %d, called = %t", recorder.Code, called)
	}
}

func TestRegistryAuthenticatesAndCallsTurnBoundToolWithCapturedPrincipal(t *testing.T) {
	registry, err := New("http://control-plane.invalid:8082")
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(registry)
	defer httpServer.Close()
	registry.baseURL, _ = parseURLForTest(httpServer.URL)

	var received agentruntime.RuntimeToolCall
	tools := testTools(t, func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		principal, ok := iam.PrincipalFromContext(ctx)
		if !ok || principal.SubjectID != "user-1" {
			return nil, errors.New("missing principal")
		}
		received = call
		return json.RawMessage(`{"count":1}`), nil
	})
	endpoint, closeSession, err := registry.Open(t.Context(), iam.Principal{SubjectID: "user-1"}, "conversation-1", "turn-1", "workspace-1", tools)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession()
	if strings.Contains(endpoint.URL, "Bearer") || len(endpoint.Headers) != 2 || endpoint.Headers[1].Name != "X-Fusion-MCP-Catalog-SHA256" || endpoint.Headers[1].Value == "" {
		t.Fatalf("endpoint leaked credentials: %#v", endpoint)
	}

	session := connect(t, endpoint.URL, endpoint.Headers[0].Value)
	defer session.Close()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "workspace_tasks__v1", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("CallTool() = %#v, %v", result, err)
	}
	if received.TurnID != "turn-1" || received.WorkspaceID != "workspace-1" {
		t.Fatalf("received = %#v", received)
	}
}

func TestRegistryOnlyDeclaresTrustedQueryToolsReadOnly(t *testing.T) {
	var definitions []agentruntime.RuntimeToolDefinition
	for _, kind := range []agentruntime.RuntimeToolKind{agentruntime.RuntimeToolQuery, agentruntime.RuntimeToolCommand, agentruntime.RuntimeToolProposal} {
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{Kind: kind, Name: "tool_" + string(kind), Version: "v1", Description: "test", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024})
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := New("http://platform.invalid")
	if err != nil {
		t.Fatal(err)
	}
	endpoint, closeSession, err := registry.Open(t.Context(), iam.Principal{SubjectID: "user"}, "conversation", "turn", "workspace", tools)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession()
	if len(endpoint.ReadOnlyTools) != 1 || endpoint.ReadOnlyTools[0] != "tool_query__v1" {
		t.Fatalf("command/proposal acquired read-only authority: %+v", endpoint.ReadOnlyTools)
	}
}

func TestRegistryCatalogRevisionIsOrderIndependentAndChangesWithSchema(t *testing.T) {
	registry, _ := New("http://control-plane.invalid:8082")
	firstTool := testTools(t, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	})[0]
	second, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolQuery, Name: "knowledge_search", Version: "v1", Description: "Search knowledge.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 2048,
	}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user"}
	a, closeA, err := registry.Open(t.Context(), principal, "a", "turn-a", "workspace", []agentruntime.RuntimeTool{firstTool, second[0]})
	if err != nil {
		t.Fatal(err)
	}
	b, closeB, err := registry.Open(t.Context(), principal, "b", "turn-b", "workspace", []agentruntime.RuntimeTool{second[0], firstTool})
	if err != nil {
		t.Fatal(err)
	}
	closeA()
	closeB()
	changed := testToolsWithSchema(t, `{"type":"object","properties":{"limit":{"type":"integer"}},"additionalProperties":false}`)
	c, closeC, err := registry.Open(t.Context(), principal, "c", "turn-c", "workspace", changed)
	if err != nil {
		t.Fatal(err)
	}
	defer closeC()
	if catalogHeader(a) == "" || catalogHeader(a) != catalogHeader(b) || catalogHeader(a) == catalogHeader(c) {
		t.Fatalf("catalog revisions = %q, %q, %q", catalogHeader(a), catalogHeader(b), catalogHeader(c))
	}
}

func TestRegistryRejectsMissingWrongAndCrossConversationCredentials(t *testing.T) {
	registry, _ := New("http://control-plane.invalid:8082")
	httpServer := httptest.NewServer(registry)
	defer httpServer.Close()
	registry.baseURL, _ = parseURLForTest(httpServer.URL)
	tools := testTools(t, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	})
	a, closeA, _ := registry.Open(t.Context(), iam.Principal{SubjectID: "a"}, "a", "turn-a", "workspace-a", tools)
	b, closeB, _ := registry.Open(t.Context(), iam.Principal{SubjectID: "b"}, "b", "turn-b", "workspace-b", tools)
	defer closeA()
	defer closeB()
	for name, target := range map[string][2]string{
		"missing": {a.URL, ""}, "wrong": {a.URL, "Bearer wrong"}, "cross": {a.URL, b.Headers[0].Value},
	} {
		t.Run(name, func(t *testing.T) {
			request, _ := http.NewRequest(http.MethodPost, target[0], strings.NewReader(`{}`))
			if target[1] != "" {
				request.Header.Set("Authorization", target[1])
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d", response.StatusCode)
			}
		})
	}
}

func TestRegistryCloseRevokesAndOldHandleCannotCloseNewTurn(t *testing.T) {
	registry, _ := New("http://control-plane.invalid:8082")
	httpServer := httptest.NewServer(registry)
	defer httpServer.Close()
	registry.baseURL, _ = parseURLForTest(httpServer.URL)
	tools := testTools(t, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	})
	first, closeFirst, err := registry.Open(t.Context(), iam.Principal{SubjectID: "user"}, "conversation", "turn-1", "workspace", tools)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := registry.Open(t.Context(), iam.Principal{SubjectID: "user"}, "conversation", "turn-x", "workspace", tools); !errors.Is(err, ErrSessionActive) {
		t.Fatalf("concurrent Open error = %v", err)
	}
	closeFirst()
	assertUnauthorized(t, first.URL, first.Headers[0].Value)
	second, closeSecond, err := registry.Open(t.Context(), iam.Principal{SubjectID: "user"}, "conversation", "turn-2", "workspace", tools)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSecond()
	if first.URL != second.URL || first.Headers[0].Value != second.Headers[0].Value {
		t.Fatalf("conversation endpoint was not stable = %#v %#v", first, second)
	}
	closeFirst()
	session := connect(t, second.URL, second.Headers[0].Value)
	_ = session.Close()
}

func TestRegistryTurnCancellationCancelsToolAndRevokesEndpoint(t *testing.T) {
	registry, _ := New("http://control-plane.invalid:8082")
	httpServer := httptest.NewServer(registry)
	defer httpServer.Close()
	registry.baseURL, _ = parseURLForTest(httpServer.URL)
	started := make(chan struct{})
	canceled := make(chan struct{})
	tools := testTools(t, func(ctx context.Context, _ agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	})
	turnContext, cancelTurn := context.WithCancel(context.Background())
	endpoint, _, err := registry.Open(turnContext, iam.Principal{SubjectID: "user"}, "conversation", "turn", "workspace", tools)
	if err != nil {
		t.Fatal(err)
	}
	session := connect(t, endpoint.URL, endpoint.Headers[0].Value)
	done := make(chan error, 1)
	go func() {
		_, callErr := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "workspace_tasks__v1", Arguments: map[string]any{}})
		done <- callErr
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("tool did not start")
	}
	cancelTurn()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("tool was not canceled")
	}
	assertUnauthorized(t, endpoint.URL, endpoint.Headers[0].Value)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("MCP call did not finish after cancellation")
	}
	_ = session.Close()
}

func testTools(t *testing.T, execute agentruntime.RuntimeToolExecutorFunc) []agentruntime.RuntimeTool {
	return testToolsWithExecutorAndSchema(t, execute, `{"type":"object","properties":{},"additionalProperties":false}`)
}

func testToolsWithSchema(t *testing.T, schema string) []agentruntime.RuntimeTool {
	return testToolsWithExecutorAndSchema(t, func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}, schema)
}

func testToolsWithExecutorAndSchema(t *testing.T, execute agentruntime.RuntimeToolExecutorFunc, schema string) []agentruntime.RuntimeTool {
	t.Helper()
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolQuery, Name: "workspace_tasks", Version: "v1", Description: "List tasks.",
		InputSchema:  json.RawMessage(schema),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}}, execute)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func catalogHeader(endpoint agentbotv1.MCPServer) string {
	for _, header := range endpoint.Headers {
		if header.Name == "X-Fusion-MCP-Catalog-SHA256" {
			return header.Value
		}
	}
	return ""
}

func connect(t *testing.T, endpoint, authorization string) *mcp.ClientSession {
	t.Helper()
	client := &http.Client{Transport: authTransport{authorization: authorization, base: http.DefaultTransport}}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: client}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

type authTransport struct {
	authorization string
	base          http.RoundTripper
}

func (transport authTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.Header.Set("Authorization", transport.authorization)
	return transport.base.RoundTrip(clone)
}

func assertUnauthorized(t *testing.T, endpoint, authorization string) {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{}`))
	request.Header.Set("Authorization", authorization)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func parseURLForTest(value string) (*url.URL, error) { return url.Parse(value) }
