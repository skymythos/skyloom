package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/oauth"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestScopedLeaseHTTPAndIsolation(t *testing.T) {
	s, _, calls := fixture(t)
	base := binding()
	base.Source.AllowedTools = nil

	unscoped, err := s.Prepare(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}

	readOnlyReq := base
	readOnlyReq.ScopedAllowedTools = []string{"read"}
	readOnlyPrep, err := s.Prepare(t.Context(), readOnlyReq)
	if err != nil {
		t.Fatal(err)
	}
	if readOnlyPrep.ConnectionID != unscoped.ConnectionID {
		t.Fatalf("scoped lease mutated connectionId: %q != %q", readOnlyPrep.ConnectionID, unscoped.ConnectionID)
	}

	emptyReq := base
	emptyReq.ScopedAllowedTools = []string{}
	emptyPrep, err := s.Prepare(t.Context(), emptyReq)
	if err != nil {
		t.Fatal(err)
	}

	// 验证持久化连接未被 ScopedAllowedTools 污染。
	stored, _, err := s.load(t.Context(), unscoped.ConnectionID)
	if err != nil || stored.Binding.ScopedAllowedTools != nil {
		t.Fatalf("shared binding polluted: %+v err=%v", stored.Binding.ScopedAllowedTools, err)
	}

	// 无收窄租约仍能看到并调用全部工具。
	uClient := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: unscoped.Headers}, Timeout: 10 * time.Second}
	uSess, err := mcp.NewClient(&mcp.Implementation{Name: "unscoped", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: unscoped.URL, HTTPClient: uClient, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = uSess.Close() }()
	uList, err := uSess.ListTools(t.Context(), nil)
	if err != nil || len(uList.Tools) != 2 {
		t.Fatalf("unscoped tools=%+v err=%v", uList, err)
	}

	// 只读租约仅暴露 read，先成功调用 read，再验证调用 write 被拒。
	rClient := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: readOnlyPrep.Headers}, Timeout: 10 * time.Second}
	rSess, err := mcp.NewClient(&mcp.Implementation{Name: "scoped-read", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: readOnlyPrep.URL, HTTPClient: rClient, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rSess.Close() }()
	rList, err := rSess.ListTools(t.Context(), nil)
	if err != nil || len(rList.Tools) != 1 || rList.Tools[0].Name != "read" {
		t.Fatalf("readOnly tools=%+v err=%v", rList, err)
	}
	res, err := rSess.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
	if err != nil || res.IsError || calls.Load() != 1 {
		t.Fatalf("scoped read call failed: %+v %v calls=%d", res, err, calls.Load())
	}
	res, err = rSess.CallTool(t.Context(), &mcp.CallToolParams{Name: "write", Arguments: map[string]any{}})
	if err == nil && !res.IsError {
		t.Fatal("scoped lease executed disallowed tool")
	}
	if calls.Load() != 1 {
		t.Fatalf("disallowed tool reached upstream: calls=%d", calls.Load())
	}

	// 空切片租约禁用全部工具。
	eClient := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: emptyPrep.Headers}, Timeout: 10 * time.Second}
	eSess, err := mcp.NewClient(&mcp.Implementation{Name: "scoped-empty", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: emptyPrep.URL, HTTPClient: eClient, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eSess.Close() }()
	eList, err := eSess.ListTools(t.Context(), nil)
	if err != nil || len(eList.Tools) != 0 {
		t.Fatalf("empty scope exposed tools=%+v err=%v", eList, err)
	}

	// 篡改签名与无效白名单被拒绝。
	if _, ok := s.verifyLease(readOnlyPrep.ConnectionID, readOnlyPrep.Headers["Authorization"]+"tamper"); ok {
		t.Fatal("tampered v2 lease accepted")
	}
	bad := base
	bad.ScopedAllowedTools = []string{"bad name"}
	if _, err := s.Prepare(t.Context(), bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid scoped tools accepted: %v", err)
	}
}

func TestScopedDenyLeaseFiltersDiscoveryAndExecution(t *testing.T) {
	s, _, calls := fixture(t)
	request := binding()
	request.Source.AllowedTools = nil
	request.ScopedDeniedTools = []string{"write"}
	prepared, err := s.Prepare(t.Context(), request)
	if err != nil || !strings.HasPrefix(prepared.Headers["Authorization"], "Bearer v3.") {
		t.Fatalf("restricted binding: %v", err)
	}
	record, _, err := s.load(t.Context(), prepared.ConnectionID)
	if err != nil || record.Binding.ScopedDeniedTools != nil {
		t.Fatalf("restriction leaked into shared connection: %v", err)
	}
	client := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: prepared.Headers}}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "scoped-deny"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: prepared.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	discovered, err := session.ListTools(t.Context(), nil)
	if err != nil || len(discovered.Tools) != 1 || discovered.Tools[0].Name != "read" {
		t.Fatalf("discovery = %#v, %v", discovered, err)
	}
	for _, name := range []string{"read", "write"} {
		response, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if (err == nil && !response.IsError) != (name == "read") {
			t.Fatalf("%s result = %#v, %v", name, response, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls = %d", calls.Load())
	}
	if _, err := s.callBinding(t.Context(), api.CallRequest{Binding: request, Name: "write", Arguments: json.RawMessage("{}")}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("internal scoped call = %v", err)
	}
}

func TestScopedLeaseSSEScopeAndMessageIsolation(t *testing.T) {
	s, _, calls := fixture(t)
	base := binding()
	base.Source.AllowedTools = nil

	unscoped, err := s.Prepare(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	scopedReq := base
	scopedReq.ScopedDeniedTools = []string{"read"}
	scopedPrep, err := s.Prepare(t.Context(), scopedReq)
	if err != nil {
		t.Fatal(err)
	}

	sess, wire := connectSSE(t, scopedPrep)
	assertSSETools(t, sess, "write")

	// 不同范围的 token 不能向已建立的 SSE 会话发消息。
	endpoint := wire.messageURL(t)
	requestSSE(t, http.MethodPost, endpoint.String(), unscoped.Headers["Authorization"], "application/json", `{}`, "", http.StatusForbidden)

	res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
	if (err == nil && !res.IsError) || calls.Load() != 0 {
		t.Fatalf("SSE executed out-of-scope tool: %+v %v calls=%d", res, err, calls.Load())
	}
	res, err = sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "write", Arguments: map[string]any{}})
	if err != nil || res.IsError || calls.Load() != 1 {
		t.Fatalf("SSE failed in-scope tool: %+v %v calls=%d", res, err, calls.Load())
	}
}

func TestScopedLeaseReusesOAuthGrantAndCallBinding(t *testing.T) {
	s, _, _ := fixture(t)
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/token" {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"tok","token_type":"Bearer"}`))}, nil
		}
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})}
	s.oauth = oauth.New(s.config.Store, s.config.Client, s.checkURL)
	q := binding()
	q.Source = api.Source{Type: "openapi", URL: "http://api.test", Document: previewDocument, Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientID: "client", AuthorizationURL: "https://auth.test/authorize", TokenURL: "https://auth.test/token"}}}

	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	authorizeSSEFixture(t, s, p.ConnectionID)

	scoped := q
	scoped.ScopedAllowedTools = []string{}
	pScoped, err := s.Prepare(t.Context(), scoped)
	if err != nil {
		t.Fatal(err)
	}
	if pScoped.AuthStatus != "authorized" {
		t.Fatalf("scoped lease lost OAuth status: %q", pScoped.AuthStatus)
	}
	if _, err := s.callBinding(context.Background(), api.CallRequest{Binding: scoped, Name: "hello", Arguments: json.RawMessage(`{}`)}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("callBinding bypassed empty scoped lease: %v", err)
	}
}
