package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixture(t *testing.T) (*Service, *httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	up := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	for _, name := range []string{"read", "write"} {
		up.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: r.Params.Name}}}, nil
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/public" {
			if r.Header.Get("X-Api-Key") != "" || r.Header.Get("Authorization") != "" {
				t.Error("no-auth source received a credential")
			}
		} else if r.Header.Get("X-Api-Key") != "personal-secret" {
			t.Error("missing upstream credential")
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	target, _ := url.Parse(upstream.URL)
	client := &http.Client{Timeout: time.Second * 10, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		copy := r.Clone(r.Context())
		copy.URL.Scheme = target.Scheme
		copy.URL.Host = target.Host
		copy.Host = target.Host
		return http.DefaultTransport.RoundTrip(copy)
	})}
	s, err := New(Config{Store: storage.NewMemory(), BaseURL: "http://gateway.test", ManagementToken: strings.Repeat("m", 32), SigningKey: []byte(strings.Repeat("s", 32)), Policy: mcpendpoint.Policy{AllowPlaintext: true}, Client: client})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s.Handler())
	t.Cleanup(server.Close)
	s.config.BaseURL = server.URL
	return s, server, &calls
}

func binding() api.BindingRequest {
	return api.BindingRequest{OwnerUserID: "alice", WorkspaceID: "ws", EnvironmentID: "dev", AssetID: "asset", Version: "1.0.0", Source: api.Source{Type: "remote_mcp", URL: "http://upstream.test/mcp", Headers: map[string]string{"X-Api-Key": "personal-secret"}, Auth: api.Authentication{Type: "header"}, AllowedTools: []string{"read"}}}
}

func TestNoAuthMCPDiscoveryAndExecutionSendNoCredential(t *testing.T) {
	s, _, calls := fixture(t)
	q := binding()
	q.Source.URL = "http://upstream.test/public"
	q.Source.Headers = nil
	q.Source.Auth = api.Authentication{Type: "none"}
	discovery, err := s.Discover(t.Context(), q)
	if err != nil || len(discovery.Tools) != 1 {
		t.Fatal("no-auth discovery failed", err)
	}
	result, err := s.callBinding(t.Context(), api.CallRequest{Binding: q, Name: "read", Arguments: json.RawMessage(`{}`)})
	if err != nil || result.IsError || calls.Load() != 1 {
		t.Fatal("no-auth MCP execution failed", err)
	}
}

func TestGatewayDiscoveryCallIsolationAndLivePolicy(t *testing.T) {
	s, server, calls := fixture(t)
	request := binding()
	p, err := s.Prepare(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Headers["Authorization"], "personal-secret") {
		t.Fatal("upstream secret escaped")
	}
	probe, probeErr := s.remote(t.Context(), request.Source, request.Source.Headers)
	if probeErr != nil {
		t.Fatalf("fixture upstream connect: %v", probeErr)
	}
	_ = probe.Close()
	listed, err := s.Discover(t.Context(), request)
	if err != nil || len(listed.Tools) != 1 || calls.Load() != 0 {
		t.Fatalf("discovery=%+v err=%v calls=%d", listed, err, calls.Load())
	}
	request.OwnerUserID = "bob"
	bob, err := s.Prepare(t.Context(), request)
	if err != nil || bob.ConnectionID == p.ConnectionID {
		t.Fatal("users share binding", err)
	}
	if s.verify(bob.ConnectionID, p.Headers["Authorization"]) {
		t.Fatal("cross-user token accepted")
	}
	client := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: p.Headers}, Timeout: 10 * time.Second}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "acceptance", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: p.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
	if err != nil || result.IsError || calls.Load() != 1 {
		t.Fatalf("call=%v err=%v calls=%d", result, err, calls.Load())
	}
	if _, err = s.call(ctx, p.ConnectionID, "write", json.RawMessage(`{}`)); !errors.Is(err, ErrForbidden) {
		t.Fatal("write allowed", err)
	}
	policy := `{"connectionId":"` + p.ConnectionID + `","allowedTools":[],"enabled":true}`
	post(t, server.URL+"/v1/policy", policy, "Bearer "+s.config.ManagementToken, http.StatusOK)
	if _, err = s.call(ctx, p.ConnectionID, "read", json.RawMessage(`{}`)); !errors.Is(err, ErrForbidden) {
		t.Fatal("policy did not stop call", err)
	}
	if calls.Load() != 1 {
		t.Fatal("rejected call reached upstream")
	}
	if _, err = s.Prepare(ctx, binding()); err != nil {
		t.Fatal(err)
	}
	if tools, err := s.tools(ctx, p.ConnectionID); err != nil || len(tools) != 0 {
		t.Fatal("prepare restored disabled tool", err)
	}
}

func post(t *testing.T, address, body, authorization string, status int) []byte {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, address, strings.NewReader(body))
	req.Header.Set("Authorization", authorization)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != status {
		t.Fatalf("status=%d want=%d body=%s", res.StatusCode, status, raw)
	}
	return raw
}

func TestManagementBoundaryValidationAndLeaseExpiry(t *testing.T) {
	s, server, _ := fixture(t)
	post(t, server.URL+"/v1/bindings", `{}`, "", http.StatusForbidden)
	post(t, server.URL+"/v1/bindings", `{"unexpected":true}`, "Bearer "+s.config.ManagementToken, http.StatusBadRequest)
	post(t, server.URL+"/v1/bindings", `{} {}`, "Bearer "+s.config.ManagementToken, http.StatusBadRequest)
	post(t, server.URL+"/v1/bindings", `{}`, "Bearer "+s.config.ManagementToken, http.StatusBadRequest)
	q := binding()
	q.Source.URL = "http://169.254.169.254/mcp"
	if _, err := s.Prepare(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatal("metadata allowed", err)
	}
	p, err := s.Prepare(t.Context(), binding())
	if err != nil {
		t.Fatal(err)
	}
	s.config.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if s.verify(p.ConnectionID, p.Headers["Authorization"]) {
		t.Fatal("expired lease allowed")
	}
	for _, value := range []string{"", "Bearer invalid", "Bearer a.b.c", "Bearer " + p.ConnectionID + ".bad.signature"} {
		if s.verify(p.ConnectionID, value) {
			t.Fatal("invalid token accepted")
		}
	}
}

func TestOpenAPIExecutionThroughGateway(t *testing.T) {
	s, _, _ := fixture(t)
	called := 0
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		called++
		if r.URL.Path != "/v1/hello" || r.Header.Get("X-Api-Key") != "personal-secret" {
			t.Error("wrong HTTP mapping")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"hello":"world"}`))}, nil
	})}
	q := binding()
	q.Source.Type = "openapi"
	q.Source.URL = "http://api.test/v1"
	q.Source.AllowedTools = nil
	q.Source.Document = `{"openapi":"3.1.0","info":{"title":"test","version":"1"},"paths":{"/hello":{"get":{"operationId":"hello","responses":{"200":{"description":"ok"}}}}}}`
	listed, err := s.Discover(t.Context(), q)
	if err != nil || len(listed.Tools) != 1 {
		t.Fatalf("tools=%+v err=%v", listed, err)
	}
	result, err := s.callBinding(t.Context(), api.CallRequest{Binding: q, Name: "hello", Arguments: json.RawMessage(`{}`)})
	if err != nil || result.IsError || called != 1 {
		t.Fatalf("result=%+v err=%v called=%d", result, err, called)
	}
	prepared, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: prepared.Headers}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "openapi-acceptance", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: prepared.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	tools, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "hello" {
		t.Fatal("OpenAPI tool was not exposed over MCP", err)
	}
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "hello", Arguments: map[string]any{}})
	if err != nil || result.IsError || called != 2 {
		t.Fatalf("MCP-to-HTTP execution failed: result=%+v err=%v called=%d", result, err, called)
	}
}

func TestSourceValidation(t *testing.T) {
	s, _, _ := fixture(t)
	for _, change := range []func(*api.Source){
		func(v *api.Source) { v.Type = "unknown" }, func(v *api.Source) { v.Auth.Type = "unknown" },
		func(v *api.Source) { v.Auth.Type = "none"; v.Headers["Authorization"] = "secret" },
		func(v *api.Source) { v.Headers["Host"] = "api.test" }, func(v *api.Source) { v.Headers["bad\nname"] = "bad" },
		func(v *api.Source) { v.Document = "forbidden" },
		func(v *api.Source) { v.Type = "openapi"; v.Document = "unsupported" },
	} {
		q := binding()
		change(&q.Source)
		if _, err := s.Prepare(t.Context(), q); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid source accepted", err)
		}
	}
	for _, base := range []string{"bad", "https://user:pass@host", "ftp://example.test", "https://host#bad", "https://host/prefix"} {
		if validBaseURL(base) {
			t.Fatal("bad base allowed")
		}
	}
	q := binding()
	q.Source.Auth = api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientID: "client"}}
	q.Source.Headers = nil
	p, err := s.Prepare(t.Context(), q)
	if err != nil || p.AuthStatus != "authorization_required" {
		t.Fatal(p, err)
	}
	if _, err = s.tools(t.Context(), p.ConnectionID); !errors.Is(err, ErrAuthorization) {
		t.Fatal("unauthorized OAuth allowed", err)
	}
	q.Version = "discovered-oauth"
	q.Source.Auth.OAuth = nil
	if p, err = s.Prepare(t.Context(), q); err != nil || p.AuthStatus != "authorization_required" {
		t.Fatal("OAuth discovery defaults rejected", p, err)
	}
}
