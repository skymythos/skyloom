package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func discoveryFault(t *testing.T, s *Service) api.Fault {
	t.Helper()
	raw, err := json.Marshal(remoteBinding("streamable-http", "/mcp"))
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/discover", bytes.NewReader(raw))
	request.Header.Set("Authorization", "Bearer "+strings.Repeat("m", 32))
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadGateway {
		t.Fatalf("status %d body %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "personal-secret") || strings.Contains(response.Body.String(), "upstream.test") {
		t.Fatalf("sensitive response %s", response.Body.String())
	}
	var fault api.Fault
	if err := json.Unmarshal(response.Body.Bytes(), &fault); err != nil {
		t.Fatal(err)
	}
	return fault
}

func TestRemoteDiscoveryHTTPFaults(t *testing.T) {
	for _, status := range []int{302, 401, 403, 404, 429, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "personal-secret upstream.test")
			}))
			defer server.Close()
			s := remoteService(t, map[string]string{"upstream.test": server.URL})
			fault := discoveryFault(t, s)
			if fault.Code != "upstream_http_error" || fault.UpstreamStatus != status {
				t.Fatalf("fault %+v", fault)
			}
		})
	}
}

func TestRemoteDiscoveryListFailures(t *testing.T) {
	for _, test := range []struct {
		name    string
		status  int
		code    string
		rpcCode int
	}{
		{"rpc", 200, "upstream_protocol_error", -32042},
		{"http400rpc", 400, "upstream_protocol_error", -32042},
		{"http403rpc", 403, "upstream_protocol_error", -32042},
		{"rpcTransportCode", 400, "upstream_protocol_error", -32005},
	} {
		t.Run(test.name, func(t *testing.T) { testRemoteDiscoveryListFailure(t, test.status, test.code, test.rpcCode) })
	}
}

func TestRemoteNegotiatesAfterUnsupportedProtocolVersion(t *testing.T) {
	upstream := mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "1"}, nil)
	upstream.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) { return nil, nil })
	normal := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	var discoveries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &request)
		if request.Method == "server/discover" && discoveries.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":"unsupported","data":{"supported":["2026-07-28"]}}}`, request.ID, mcp.CodeUnsupportedProtocolVersion)
			return
		}
		normal.ServeHTTP(w, r)
	}))
	defer server.Close()
	s := remoteService(t, map[string]string{"upstream.test": server.URL})
	result, err := s.Discover(t.Context(), remoteBinding("streamable-http", "/mcp"))
	if err != nil || len(result.Tools) != 1 || discoveries.Load() < 2 {
		t.Fatalf("result=%v err=%v discoveries=%d", result, err, discoveries.Load())
	}
}

func testRemoteDiscoveryListFailure(t *testing.T, status int, code string, rpcCode int) {
	t.Helper()
	upstream := mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "1"}, nil)
	normal := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &request)
		if request.Method == "tools/list" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":"personal-secret upstream.test"}}`, request.ID, rpcCode)
			return
		}
		normal.ServeHTTP(w, r)
	}))
	defer server.Close()
	s := remoteService(t, map[string]string{"upstream.test": server.URL})
	fault := discoveryFault(t, s)
	if fault.Code != code || fault.RPCCode != rpcCode || (status != 200 && fault.UpstreamStatus != status) {
		t.Fatalf("fault %+v", fault)
	}
}

func TestRemoteNetworkFailureClassification(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code string
	}{
		{"timeout", context.DeadlineExceeded, "upstream_timeout"},
		{"dns", &net.DNSError{Err: "personal-secret", Name: "upstream.test"}, "upstream_dns_error"},
		{"tls", &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}, "upstream_tls_error"},
		{"connect", &net.OpError{Op: "dial", Err: errors.New("personal-secret")}, "upstream_connection_failed"},
		{"invalid", errors.New("personal-secret"), "upstream_invalid_response"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := remoteService(t, nil)
			s.config.Client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, tc.err })
			fault := discoveryFault(t, s)
			if fault.Code != tc.code {
				t.Fatalf("fault %+v", fault)
			}
			if !errors.Is(classifyUpstream(tc.err), ErrUpstream) {
				t.Fatal("ErrUpstream compatibility lost")
			}
		})
	}
}

func TestRemoteDiscoveryProbeFailureDoesNotMaskInitialize(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		timeout    bool
		status     int
	}{
		{"server", "upstream_http_error", false, 503},
		{"timeout", "upstream_timeout", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Method string `json:"method"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.Method == "server/discover" {
					w.WriteHeader(400)
					return
				}
				w.WriteHeader(503)
			}))
			defer server.Close()
			s := remoteService(t, map[string]string{"upstream.test": server.URL})
			if tc.timeout {
				base := s.config.Client.Transport
				s.config.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					data, _ := io.ReadAll(r.Body)
					r.Body = io.NopCloser(bytes.NewReader(data))
					var req struct {
						Method string `json:"method"`
					}
					_ = json.Unmarshal(data, &req)
					if req.Method == "initialize" {
						return nil, context.DeadlineExceeded
					}
					return base.RoundTrip(r)
				})
			}
			fault := discoveryFault(t, s)
			if fault.Code != tc.code || fault.UpstreamStatus != tc.status {
				t.Fatalf("fault %+v", fault)
			}
		})
	}
}

func TestRemoteDiscoveryResponseSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, strings.Repeat("x", (2<<20)+1))
	}))
	defer server.Close()
	s := remoteService(t, map[string]string{"upstream.test": server.URL})
	fault := discoveryFault(t, s)
	if fault.Code != "upstream_limit_exceeded" {
		t.Fatalf("fault %+v", fault)
	}
}

type staleRemoteReader struct{}

func (staleRemoteReader) Read([]byte) (int, error) { return 0, context.DeadlineExceeded }

func TestRemoteOldBodyCannotOverwriteNewRequest(t *testing.T) {
	tracker := &remoteDiagnostics{}
	old := tracker.begin(true)
	body := &remoteDiagnosticBody{ReadCloser: io.NopCloser(staleRemoteReader{}), tracker: tracker, epoch: old}
	current := tracker.begin(true)
	tracker.observe(current, &http.Response{StatusCode: 503}, nil)
	_, _ = body.Read(make([]byte, 1))
	var diagnostic *upstreamDiagnostic
	if !errors.As(tracker.failure(errors.New("failure")), &diagnostic) || diagnostic.code != "upstream_http_error" || diagnostic.status != 503 {
		t.Fatalf("diagnostic %+v", diagnostic)
	}
}
