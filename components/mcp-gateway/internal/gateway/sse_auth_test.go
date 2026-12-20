package gateway

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/oauth"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSSEOAuthRevocationAndNoAuth(t *testing.T) {
	for _, authType := range []string{"none", "oauth"} {
		t.Run(authType, func(t *testing.T) {
			s, _, _ := fixture(t)
			var calls atomic.Int32
			s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/token" {
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"upstream-access","token_type":"Bearer"}`))}, nil
				}
				want := ""
				if authType == "oauth" {
					want = "Bearer upstream-access"
				}
				if r.URL.Path != "/hello" || r.Header.Get("Authorization") != want {
					t.Error("SSE forwarded the wrong upstream authorization")
				}
				calls.Add(1)
				return &http.Response{StatusCode: 204, Header: http.Header{}, Body: http.NoBody}, nil
			})}
			s.oauth = oauth.New(s.config.Store, s.config.Client, s.checkURL)
			q := binding()
			q.Source.Type, q.Source.URL, q.Source.AllowedTools, q.Source.Headers = "openapi", "http://api.test", nil, nil
			q.Source.Document = `{"openapi":"3.1.0","info":{"title":"test","version":"1"},"paths":{"/hello":{"get":{"operationId":"hello","responses":{"204":{"description":"ok"}}}}}}`
			q.Source.Auth = api.Authentication{Type: authType}
			if authType == "oauth" {
				q.Source.Auth.OAuth = &api.OAuthConfig{ClientID: "client", AuthorizationURL: "https://auth.test/authorize", TokenURL: "https://auth.test/token"}
			}
			p, err := s.Prepare(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			if authType == "oauth" {
				authorizeSSEFixture(t, s, p.ConnectionID)
			}
			session, _ := connectSSE(t, p)
			assertSSETools(t, session, "hello")
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "hello", Arguments: map[string]any{}})
			if err != nil || result.IsError || calls.Load() != 1 {
				t.Fatal("SSE authorized execution failed", result, err)
			}
			if authType == "oauth" {
				assertSSERevoked(t, s, p.ConnectionID, session, &calls)
			}
		})
	}
}

func authorizeSSEFixture(t *testing.T, s *Service, id string) {
	t.Helper()
	begin, err := s.beginOAuth(t.Context(), api.OAuthBeginRequest{ConnectionID: id, CallbackURL: "https://console.test/callback", ReturnTo: "/marketplace"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(begin.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.oauth.Finish(t.Context(), api.OAuthCallback{State: target.Query().Get("state"), Code: "fixture-code"}); err != nil {
		t.Fatal(err)
	}
}

func assertSSERevoked(t *testing.T, s *Service, id string, session *mcp.ClientSession, calls *atomic.Int32) {
	t.Helper()
	if _, err := s.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := session.ListTools(t.Context(), nil); err == nil {
		t.Fatal("SSE kept its catalog after OAuth revocation")
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "hello", Arguments: map[string]any{}})
	if err != nil || !result.IsError || calls.Load() != 1 {
		t.Fatal("SSE bypassed OAuth revocation", result, err)
	}
}
