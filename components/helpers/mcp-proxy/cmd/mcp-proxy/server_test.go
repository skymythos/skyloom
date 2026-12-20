package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type failedGatewayTransport struct{}

func (failedGatewayTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("fixture unavailable")
}

func TestGatewayProxyReportsTransportFailureWithoutCredentialLeak(t *testing.T) {
	upstream, _ := url.Parse("https://gateway.example/mcp/" + strings.Repeat("a", 64))
	proxy := upstreamProxy(upstream, failedGatewayTransport{}, http.Header{"Authorization": []string{"Bearer private-lease"}}, true)
	response := httptest.NewRecorder()
	proxy.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18100/mcp", strings.NewReader(`{"jsonrpc":"2.0"}`)))
	if response.Code != http.StatusBadGateway || strings.Contains(response.Body.String(), "private-lease") {
		t.Fatal(response.Code, response.Body.String())
	}
}

func TestGatewayHealthFailureIsNotReportedReady(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || r.Header.Get("Authorization") != "Bearer lease" {
			t.Error("health request lost origin path or lease")
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(fixture.Close)
	upstream, _ := url.Parse(fixture.URL + "/mcp/" + strings.Repeat("a", 64))
	headers := http.Header{"Authorization": []string{"Bearer lease"}}
	proxy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("health routed to tool proxy") })
	handler := proxyHandler(proxy, fixture.Client(), upstream, "/healthz", headers)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18100/healthz", nil))
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "Bearer lease") {
		t.Fatal(response.Code, response.Body.String())
	}
}

func TestGatewayHealthRejectsInvalidAndUnreachableEndpoints(t *testing.T) {
	client := &http.Client{Transport: failedGatewayTransport{}}
	for _, address := range []string{"http://invalid%host/healthz", "https://gateway.example/healthz"} {
		if err := probeUpstream(context.Background(), client, address, nil); err == nil {
			t.Fatal("unhealthy endpoint accepted", address)
		}
	}
}

func TestOrdinaryProxyPreservesUpstreamPathPrefix(t *testing.T) {
	seen := make(chan string, 1)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen <- r.URL.Path; w.WriteHeader(http.StatusOK) }))
	t.Cleanup(fixture.Close)
	upstream, _ := url.Parse(fixture.URL + "/remote")
	proxy := upstreamProxy(upstream, fixture.Client().Transport, nil, false)
	response := httptest.NewRecorder()
	proxy.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18100/mcp", nil))
	if response.Code != http.StatusOK {
		t.Fatal(response.Code)
	}
	if path := <-seen; path != "/remote/mcp" {
		t.Fatal("ordinary upstream prefix changed", path)
	}
}

func TestInvalidProxyConfigurationFailsBeforeServing(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	for _, test := range []struct {
		name   string
		change func(map[string]string)
		want   string
	}{
		{"listen", func(e map[string]string) { e["FUSION_MCP_PROXY_LISTEN"] = "not-an-address" }, "FUSION_MCP_PROXY_LISTEN"},
		{"health path", func(e map[string]string) { e["FUSION_MCP_PROXY_HEALTH_PATH"] = "/healthz?token=x" }, "FUSION_MCP_PROXY_HEALTH_PATH"},
		{"mapping", func(e map[string]string) { e["FUSION_MCP_PROXY_CREDENTIAL_HEADERS"] = "{" }, "decode credential header mapping"},
		{"missing lease", func(e map[string]string) { delete(e, "GATEWAY_LEASE") }, "missing or invalid"},
		{"invalid lease", func(e map[string]string) { e["GATEWAY_LEASE"] = "invalid\nlease" }, "missing or invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			environment := gatewayProxyEnvironment("https://gateway.example", "/mcp/"+strings.Repeat("a", 64))
			environment["FUSION_MCP_PROXY_LISTEN"] = listener.Addr().String()
			test.change(environment)
			if err := run(func(name string) string { return environment[name] }); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("configuration error = %v, want %q", err, test.want)
			}
		})
	}
}
