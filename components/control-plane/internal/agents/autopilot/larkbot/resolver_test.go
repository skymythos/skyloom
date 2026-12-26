package larkbot

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type stubRoundTrip func(*http.Request) (*http.Response, error)

func (f stubRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResolverCachingAndScopeFallback(t *testing.T) {
	now := time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC)
	var tokenCalls, scopeCalls atomic.Int32
	scopeCode := 0
	var rev uint64 = 1

	resolver := NewResolver(func(_ context.Context, workspaceID, agentID, connectionID string) (Connection, map[string]string, error) {
		return Connection{
			ID:            connectionID,
			WorkspaceID:   workspaceID,
			AgentID:       agentID,
			Provider:      "feishu",
			AppID:         "cli_bot_1",
			ExternalScope: "cli_bot_1",
			Revision:      rev,
		}, map[string]string{"appId": "cli_bot_1", "appSecret": "sec_1"}, nil
	})
	resolver.Now = func() time.Time { return now }
	resolver.Transport = stubRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			tokenCalls.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"code":0,"tenant_access_token":"tat-live-1","expire":7200}`)),
			}, nil
		case "/open-apis/application/v6/applications/cli_bot_1":
			scopeCalls.Add(1)
			if scopeCode == scopeDeniedCode {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":99991672}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"code":0,"data":{"app":{"scopes":[{"scope":"im:message:send_as_bot","token_types":["tenant"]},{"scope":"docx:document:readonly","token_types":["user"]}]}}}`)),
			}, nil
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
			return nil, nil
		}
	})

	grant, err := resolver.ResolveAgentLarkBotGrant(t.Context(), "ws-1", "ma-1", "aim-1", true)
	if err != nil {
		t.Fatalf("ResolveAgentLarkBotGrant error = %v", err)
	}
	if grant.TenantAccessToken != "tat-live-1" || !grant.ScopesIntrospected || len(grant.AppTenantScopes) != 1 || grant.AppTenantScopes[0] != "im:message:send_as_bot" {
		t.Fatalf("unexpected grant: %+v", grant)
	}
	if discover, err := resolver.ResolveAgentLarkBotGrant(t.Context(), "ws-1", "ma-1", "aim-1", false); err != nil || discover.TenantAccessToken != "" {
		t.Fatalf("unexpected discover grant: %+v err=%v", discover, err)
	}
	if tokenCalls.Load() != 1 || scopeCalls.Load() != 1 {
		t.Fatalf("expected cached token & scope, got token=%d scope=%d", tokenCalls.Load(), scopeCalls.Load())
	}

	scopeCode = scopeDeniedCode
	rev = 2
	fallback, err := resolver.ResolveAgentLarkBotGrant(t.Context(), "ws-1", "ma-1", "aim-1", true)
	if err != nil || fallback.ScopesIntrospected || fallback.TenantAccessToken != "tat-live-1" {
		t.Fatalf("expected graceful scope fallback, got grant=%+v err=%v", fallback, err)
	}
}
