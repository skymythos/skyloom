package discovery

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
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type discoveryRoundTrip func(*http.Request) (*http.Response, error)

func (f discoveryRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func requireDiscoveryFailure(t *testing.T, err error, code string, status, rpc int) {
	t.Helper()
	var failure *mcpgateway.Failure
	if !errors.Is(err, ErrDiscovery) || !errors.As(err, &failure) || failure.Code != code || failure.UpstreamStatus != status || failure.RPCCode != rpc {
		t.Fatalf("failure=%v diagnostic=%+v", err, failure)
	}
	if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "private.example") {
		t.Fatalf("sensitive failure %v", err)
	}
}

func TestDiscoveryHTTPFailures(t *testing.T) {
	for _, status := range []int{302, 401, 403, 404, 429, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "secret-value private.example")
			}))
			defer server.Close()
			_, err := listTools(t.Context(), server.URL, server.Client())
			requireDiscoveryFailure(t, err, "upstream_http_error", status, 0)
		})
	}
}

func TestDiscoveryListFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		result string
		code   string
		rpc    int
	}{
		{"rpc", 200, `"error":{"code":-32042,"message":"secret-value private.example"}`, "upstream_protocol_error", -32042},
		{"http403rpc", 403, `"error":{"code":-32042,"message":"secret-value"}`, "upstream_protocol_error", -32042},
		{"http400rpc", 400, `"error":{"code":-32005,"message":"secret-value"}`, "upstream_protocol_error", -32005},
		{"loop", 200, `"result":{"tools":[],"nextCursor":"repeat"}`, "upstream_limit_exceeded", 0},
		{"invalid", 200, `"result":{"tools":"secret-value"}`, "upstream_invalid_response", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
			normal := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				var request struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				_ = json.Unmarshal(body, &request)
				if request.Method == "tools/list" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,%s}`, request.ID, tc.result)
					return
				}
				normal.ServeHTTP(w, r)
			}))
			defer server.Close()
			_, err := listTools(t.Context(), server.URL, server.Client())
			status := 0
			if tc.status != 200 {
				status = tc.status
			}
			requireDiscoveryFailure(t, err, tc.code, status, tc.rpc)
		})
	}
}

func TestDiscoveryNetworkFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"timeout", context.DeadlineExceeded, "upstream_timeout"},
		{"dns", &net.DNSError{Err: "secret-value", Name: "private.example"}, "upstream_dns_error"},
		{"tls", &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}, "upstream_tls_error"},
		{"connection", &net.OpError{Op: "dial", Err: errors.New("secret-value")}, "upstream_connection_failed"},
		{"invalid", errors.New("secret-value"), "upstream_invalid_response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: discoveryRoundTrip(func(*http.Request) (*http.Response, error) { return nil, tc.err })}
			_, err := listTools(t.Context(), "https://private.example/mcp", client)
			requireDiscoveryFailure(t, err, tc.code, 0, 0)
		})
	}
}

func TestDiscoveryRejectsEndpointWithTypedFailure(t *testing.T) {
	_, err := MCPTools(t.Context(), mcpendpoint.Policy{}, definitionFor("http://127.0.0.1/mcp"))
	requireDiscoveryFailure(t, err, "endpoint_rejected", 0, 0)
	_, err = pinnedDial(mcpendpoint.Policy{})(t.Context(), "tcp", "127.0.0.1:1")
	requireDiscoveryFailure(t, err, "endpoint_rejected", 0, 0)
}

func TestDiscoveryTransportCapturesBodyLimit(t *testing.T) {
	tracker := &discoveryTransport{base: discoveryRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: &boundedBody{ReadCloser: io.NopCloser(strings.NewReader("abc")), remaining: 1}}, nil
	})}
	request := httptest.NewRequest(http.MethodGet, "https://private.example/mcp", nil)
	response, err := tracker.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	_, err = io.ReadAll(response.Body)
	requireDiscoveryFailure(t, tracker.failure(err), "upstream_limit_exceeded", 0, 0)
}

func TestDiscoveryProbeFailureDoesNotMaskInitialize(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		timeout    bool
		status     int
	}{
		{"server", "upstream_http_error", false, 503},
		{"timeout", "upstream_timeout", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			client := server.Client()
			if tc.timeout {
				base := client.Transport
				client.Transport = discoveryRoundTrip(func(r *http.Request) (*http.Response, error) {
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
			_, err := listTools(t.Context(), server.URL, client)
			requireDiscoveryFailure(t, err, tc.code, tc.status, 0)
		})
	}
}

type staleDiscoveryReader struct{}

func (staleDiscoveryReader) Read([]byte) (int, error) { return 0, context.DeadlineExceeded }

func TestDiscoveryOldBodyCannotOverwriteNewRequest(t *testing.T) {
	tracker := &discoveryTransport{}
	old := tracker.begin(true)
	body := &discoveryBody{ReadCloser: io.NopCloser(staleDiscoveryReader{}), tracker: tracker, epoch: old}
	current := tracker.begin(true)
	tracker.record(current, discoveryFailure("upstream_http_error", 503, 0))
	_, _ = body.Read(make([]byte, 1))
	requireDiscoveryFailure(t, tracker.failure(errors.New("failure")), "upstream_http_error", 503, 0)
}
