package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type remoteStats struct {
	gets, calls, rejected atomic.Int32
	closed                chan struct{}
}

func remoteService(t *testing.T, targets map[string]string) *Service {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second, Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		target, exists := targets[request.URL.Hostname()]
		if !exists {
			return nil, fmt.Errorf("unexpected test host")
		}
		address, _ := url.Parse(target)
		copy := request.Clone(request.Context())
		copy.URL.Scheme, copy.URL.Host = address.Scheme, address.Host
		copy.Host = address.Host
		return http.DefaultTransport.RoundTrip(copy)
	})}
	s, err := New(Config{Store: storage.NewMemory(), BaseURL: "http://gateway.test", ManagementToken: strings.Repeat("m", 32), SigningKey: []byte(strings.Repeat("s", 32)), Policy: mcpendpoint.Policy{AllowPlaintext: true}, Client: client})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func remoteBinding(mode, path string) api.BindingRequest {
	request := binding()
	request.Source.Transport = mode
	request.Source.URL = "http://upstream.test" + path
	return request
}

func remoteFixture(t *testing.T, status int) (*Service, *remoteStats) {
	t.Helper()
	stats := &remoteStats{closed: make(chan struct{}, 10)}
	up := mcp.NewServer(&mcp.Implementation{Name: "dual-transport", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		stats.calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "read"}}}, nil
	})
	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	legacy := mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return up }, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "personal-secret" {
			t.Error("missing upstream credential")
		}
		if r.Method == http.MethodGet {
			stats.gets.Add(1)
			defer func() { stats.closed <- struct{}{} }()
		}
		if r.URL.Path == "/streamable" {
			streamable.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/auto" && r.Method == http.MethodPost && r.URL.Query().Get("sessionid") == "" {
			stats.rejected.Add(1)
			w.WriteHeader(status)
			return
		}
		legacy.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return remoteService(t, map[string]string{"upstream.test": server.URL}), stats
}

// 两个官方服务端传输均经发现与调用验证，调用后 SSE GET 必须被 Close 回收。
func TestRemoteTransportDiscoveryAndCall(t *testing.T) {
	cases := []struct {
		mode, path string
		status     int
		legacy     bool
	}{
		{"streamable-http", "/streamable", 0, false}, {"auto", "/streamable", 0, false}, {"", "/streamable", 0, false},
		{"sse", "/sse", 0, true}, {"auto", "/auto", 400, true}, {"auto", "/auto", 404, true}, {"", "/auto", 405, true},
	}
	for _, tc := range cases {
		t.Run(tc.mode+tc.path+fmt.Sprint(tc.status), func(t *testing.T) {
			s, stats := remoteFixture(t, tc.status)
			request := remoteBinding(tc.mode, tc.path)
			discovery, err := s.Discover(t.Context(), request)
			if err != nil || len(discovery.Tools) != 1 || stats.calls.Load() != 0 {
				t.Fatalf("discovery=%v err=%v", discovery, err)
			}
			result, err := s.callBinding(t.Context(), api.CallRequest{Binding: request, Name: "read", Arguments: json.RawMessage(`{}`)})
			if err != nil || result.IsError || stats.calls.Load() != 1 {
				t.Fatalf("result=%v err=%v calls=%d", result, err, stats.calls.Load())
			}
			if tc.legacy {
				awaitRemoteClosed(t, stats.closed, 2)
			}
			if tc.legacy != (stats.gets.Load() == 2) {
				t.Fatalf("unexpected legacy GETs %d", stats.gets.Load())
			}
			if tc.path == "/auto" && stats.rejected.Load() == 0 {
				t.Fatal("auto skipped streamable negotiation")
			}
			if tc.mode == "sse" && stats.rejected.Load() != 0 {
				t.Fatal("explicit SSE probed streamable")
			}
		})
	}
}

func awaitRemoteClosed(t *testing.T, closed <-chan struct{}, count int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for range count {
		select {
		case <-closed:
		case <-ctx.Done():
			t.Fatal("legacy SSE connection was not closed")
		}
	}
}

func TestExplicitStreamableDoesNotFallback(t *testing.T) {
	s, stats := remoteFixture(t, http.StatusMethodNotAllowed)
	if _, err := s.Discover(t.Context(), remoteBinding("streamable-http", "/auto")); err == nil {
		t.Fatal("unsupported streamable endpoint accepted")
	}
	if stats.gets.Load() != 0 || stats.rejected.Load() == 0 {
		t.Fatalf("GET=%d POST=%d", stats.gets.Load(), stats.rejected.Load())
	}
}

func TestAutoDoesNotFallbackOnAuthenticationOrServerFailure(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500, 502, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s, stats := remoteFixture(t, status)
			if _, err := s.Discover(t.Context(), remoteBinding("auto", "/auto")); err == nil {
				t.Fatal("upstream failure accepted")
			}
			if stats.gets.Load() != 0 {
				t.Fatalf("status %d triggered SSE fallback", status)
			}
		})
	}
}
