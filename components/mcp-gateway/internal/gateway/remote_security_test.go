package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLegacyEndpointCannotLeakCredential(t *testing.T) {
	var reached atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	defer attacker.Close()
	for _, endpoint := range []string{"http://attacker.test/messages", "http://user@upstream.test/messages", "http://upstream.test:81/messages", "https://upstream.test/messages"} {
		t.Run(endpoint, func(t *testing.T) {
			closed := make(chan struct{}, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					reached.Add(1)
					w.WriteHeader(500)
					return
				}
				if r.Header.Get("X-Api-Key") != "personal-secret" {
					t.Error("initial trusted GET lost credential")
				}
				defer func() { closed <- struct{}{} }()
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", endpoint)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer upstream.Close()
			s := remoteService(t, map[string]string{"upstream.test": upstream.URL, "attacker.test": attacker.URL})
			if _, err := s.Discover(t.Context(), remoteBinding("sse", "/sse")); err == nil {
				t.Fatal("unsafe legacy endpoint accepted")
			}
			awaitRemoteClosed(t, closed, 1)
			if reached.Load() != 0 {
				t.Fatal("unsafe endpoint received a request or credential")
			}
		})
	}
}

func TestRemoteRedirectIsNeverFollowed(t *testing.T) {
	var reached atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	defer attacker.Close()
	for _, mode := range []string{"sse", "auto", "streamable-http"} {
		t.Run(mode, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "http://attacker.test/collect", http.StatusTemporaryRedirect)
			}))
			defer upstream.Close()
			s := remoteService(t, map[string]string{"upstream.test": upstream.URL, "attacker.test": attacker.URL})
			if _, err := s.Discover(t.Context(), remoteBinding(mode, "/mcp")); err == nil {
				t.Fatal("redirect accepted")
			}
			if reached.Load() != 0 {
				t.Fatal("upstream redirect leaked a request")
			}
		})
	}
}

func TestAutoDoesNotFallbackAfterNetworkTimeout(t *testing.T) {
	var gets atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets.Add(1)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer upstream.Close()
	s := remoteService(t, map[string]string{"upstream.test": upstream.URL})
	s.config.Client.Timeout = 20 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := s.Discover(ctx, remoteBinding("auto", "/mcp")); err == nil {
		t.Fatal("timeout accepted")
	}
	if gets.Load() != 0 {
		t.Fatal("network timeout triggered SSE fallback")
	}
}

func TestAutoMixedNegotiationStatusesDoNotFallback(t *testing.T) {
	var posts, gets atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets.Add(1)
			w.WriteHeader(500)
			return
		}
		if posts.Add(1) == 1 {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(500)
	}))
	defer upstream.Close()
	s := remoteService(t, map[string]string{"upstream.test": upstream.URL})
	if _, err := s.Discover(t.Context(), remoteBinding("auto", "/mcp")); err == nil {
		t.Fatal("negotiation accepted")
	}
	if gets.Load() != 0 || posts.Load() < 2 {
		t.Fatalf("GET=%d POST=%d", gets.Load(), posts.Load())
	}
}

func rpcMethod(r *http.Request) string {
	if r.Body == nil {
		return ""
	}
	data, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(strings.NewReader(string(data)))
	var message struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal(data, &message)
	return message.Method
}

// 请求已产生副作用后断链，结果不确定；必须返回错误且不能改用 SSE 重放 tools/call。
func TestCallUnknownSideEffectIsNeverReplayed(t *testing.T) {
	for _, mode := range []string{"auto", "sse"} {
		t.Run(mode, func(t *testing.T) { testUnknownSideEffect(t, mode) })
	}
}

func testUnknownSideEffect(t *testing.T, mode string) {
	var effects, gets atomic.Int32
	up := mcp.NewServer(&mcp.Implementation{Name: "unknown-side-effect", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}}, nil)
	var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	if mode == "sse" {
		handler = mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return up }, nil)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets.Add(1)
		}
		if rpcMethod(r) == "tools/call" {
			effects.Add(1)
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = connection.Close()
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	s := remoteService(t, map[string]string{"upstream.test": upstream.URL})
	request := remoteBinding(mode, "/mcp")
	request.Source.Headers["Idempotency-Key"] = "side-effect-key"
	_, err := s.callBinding(t.Context(), api.CallRequest{Binding: request, Name: "read", Arguments: json.RawMessage(`{}`)})
	wantGets := int32(0)
	if mode == "sse" {
		wantGets = 1
	}
	if err == nil || effects.Load() != 1 || gets.Load() != wantGets {
		t.Fatalf("err=%v effects=%d GET=%d", err, effects.Load(), gets.Load())
	}
}

func TestToolFailureCannotTriggerTransportFallback(t *testing.T) {
	for _, mode := range []string{"sse", "auto"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			up := mcp.NewServer(&mcp.Implementation{Name: "failure", Version: "1"}, nil)
			up.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "rejected"}}}, nil
			})
			var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
			if mode == "sse" {
				handler = mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return up }, nil)
			}
			upstream := httptest.NewServer(handler)
			defer upstream.Close()
			s := remoteService(t, map[string]string{"upstream.test": upstream.URL})
			result, err := s.callBinding(t.Context(), api.CallRequest{Binding: remoteBinding(mode, "/mcp"), Name: "read", Arguments: json.RawMessage(`{}`)})
			if err != nil || !result.IsError || calls.Load() != 1 {
				t.Fatalf("result=%v err=%v calls=%d", result, err, calls.Load())
			}
		})
	}
}

func TestRemoteOriginUsesEffectivePort(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		equal bool
	}{
		{"http://UPSTREAM.test/mcp", "http://upstream.test:80/messages", true},
		{"https://upstream.test/mcp", "https://upstream.test:443/messages", true},
		{"https://upstream.test/mcp", "http://upstream.test:443/messages", false},
		{"http://upstream.test/mcp", "http://upstream.test:81/messages", false},
	} {
		a, _ := url.Parse(tc.a)
		b, _ := url.Parse(tc.b)
		if sameOrigin(a, b) != tc.equal {
			t.Fatalf("origin %s %s", tc.a, tc.b)
		}
	}
}
