package enterpriseconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func refreshTestAdapter(t *testing.T, serverURL string, client *http.Client) *enterpriseconnector.LarkAdapter {
	t.Helper()
	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{
		AppID: "app", AppSecret: "secret", APIBaseURL: serverURL, HTTPClient: client,
		RedirectURL: "https://fusion.test/login",
	})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func expectRefreshFailure(t *testing.T, err error, retry bool, code int) {
	t.Helper()
	var failure *enterpriseconnector.LarkRefreshFailure
	if !errors.As(err, &failure) || failure.RetryForTest() != retry || failure.CodeForTest() != code {
		t.Fatalf("failure = (%v, %#v), want retry=%t code=%d", err, failure, retry, code)
	}
	if strings.Contains(failure.Error(), "secret") || strings.Contains(failure.Error(), "refresh-old") || strings.Contains(failure.Error(), "provider message") {
		t.Fatalf("refresh failure leaked sensitive response: %q", failure.Error())
	}
}

func TestLarkRefreshRotatesTokenAndPreservesResponseScope(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/open-apis/authen/v2/oauth/token" || r.Method != http.MethodPost ||
			r.Header.Get("Content-Type") != "application/json; charset=utf-8" {
			t.Errorf("request = %s %s %q", r.Method, r.URL, r.Header.Get("Content-Type"))
		}
		var input map[string]any
		if json.NewDecoder(r.Body).Decode(&input) != nil || input["grant_type"] != "refresh_token" ||
			input["refresh_token"] != "refresh-old" || input["client_id"] != "app" ||
			input["client_secret"] != "secret" || input["scope"] != nil {
			t.Errorf("unexpected refresh request: %#v", input)
		}
		_, _ = io.WriteString(w, `{"code":0,"access_token":"access-new","refresh_token":"refresh-new","expires_in":120,"refresh_token_expires_in":600,"token_type":"Bearer","scope":"search:message offline_access","tenant_key":"tenant-a","open_id":"ou-a"}`)
	}))
	defer server.Close()
	start := time.Now()
	grant, err := refreshTestAdapter(t, server.URL+"/ignored", nil).RefreshContentGrant(t.Context(), "refresh-old")
	if err != nil || calls.Load() != 1 || grant.AccessToken != "access-new" || grant.RefreshToken != "refresh-new" ||
		grant.TenantID != "tenant-a" || grant.Subject != "ou-a" || len(grant.Scopes) != 2 ||
		grant.ExpiresAt == nil || grant.RefreshTokenExpiresAt == nil ||
		grant.ExpiresAt.Before(start.Add(119*time.Second)) || grant.RefreshTokenExpiresAt.Before(start.Add(599*time.Second)) {
		t.Fatalf("grant=%#v calls=%d err=%v", grant, calls.Load(), err)
	}
}

func TestLarkRefreshScopePresence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, fragment string
		wantNil        bool
		wantCount      int
		wantFailure    bool
	}{
		{"omitted", "", true, 0, false},
		{"empty string", `,"scope":""`, false, 0, false},
		{"empty array", `,"scope":[]`, false, 0, false},
		{"array", `,"scope":["search:message","offline_access"]`, false, 2, false},
		{"invalid object", `,"scope":{}`, false, 0, true},
		{"invalid null", `,"scope":null`, false, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"code":0,"access_token":"access-new","refresh_token":"refresh-new","expires_in":120`+tt.fragment+`}`)
			}))
			defer server.Close()
			grant, err := refreshTestAdapter(t, server.URL, nil).RefreshContentGrant(t.Context(), "refresh-old")
			if tt.wantFailure {
				expectRefreshFailure(t, err, false, 0)
				return
			}
			if err != nil || (grant.Scopes == nil) != tt.wantNil || len(grant.Scopes) != tt.wantCount || grant.RefreshTokenExpiresAt != nil {
				t.Fatalf("grant=%#v err=%v", grant, err)
			}
		})
	}
}

func TestLarkRefreshClassifiesProviderResponses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
		body   string
		retry  bool
		code   int
	}{
		{"invalid token", 400, `{"code":20026,"error_description":"provider message"}`, false, 20026},
		{"expired token", 400, `{"code":20037}`, false, 20037},
		{"revoked token", 400, `{"code":20064}`, false, 20064},
		{"used token", 400, `{"code":20073}`, false, 20073},
		{"server code", 500, `{"code":20050}`, true, 20050},
		{"rate code", 429, `{"code":99991400}`, true, 99991400},
		{"other explicit code", 400, `{"code":20074}`, true, 20074},
		{"plain 429", 429, `rate limited`, false, 0},
		{"plain 503", 503, `temporarily unavailable`, false, 0},
		{"missing refresh token", 200, `{"code":0,"access_token":"access-new","expires_in":120}`, false, 0},
		{"unchanged refresh token", 200, `{"code":0,"access_token":"access-new","refresh_token":"refresh-old","expires_in":120}`, false, 0},
		{"missing access TTL", 200, `{"code":0,"access_token":"access-new","refresh_token":"refresh-new"}`, false, 0},
		{"zero access TTL", 200, `{"code":0,"access_token":"access-new","refresh_token":"refresh-new","expires_in":0}`, false, 0},
		{"negative refresh TTL", 200, `{"code":0,"access_token":"access-new","refresh_token":"refresh-new","expires_in":120,"refresh_token_expires_in":-1}`, false, 0},
		{"overflow access TTL", 200, `{"code":0,"access_token":"access-new","refresh_token":"refresh-new","expires_in":9223372036854775807}`, false, 0},
		{"unsupported token type", 200, `{"code":0,"access_token":"access-new","refresh_token":"refresh-new","expires_in":120,"token_type":"DPoP"}`, false, 0},
		{"invalid JSON", 200, `{`, false, 0},
		{"oversized body", 200, strings.Repeat("x", enterpriseconnector.LarkRefreshResponseLimit+1), false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()
			_, err := refreshTestAdapter(t, server.URL, nil).RefreshContentGrant(t.Context(), "refresh-old")
			expectRefreshFailure(t, err, tt.retry, tt.code)
		})
	}
}

func TestLarkRefreshDoesNotFollowRedirect(t *testing.T) {
	t.Parallel()
	var redirected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirected" {
			redirected.Store(true)
			return
		}
		http.Redirect(w, r, "/redirected", http.StatusFound)
	}))
	defer server.Close()
	_, err := refreshTestAdapter(t, server.URL, nil).RefreshContentGrant(t.Context(), "refresh-old")
	expectRefreshFailure(t, err, false, 0)
	if redirected.Load() {
		t.Fatal("refresh followed a redirect")
	}
}

type refreshRoundTripFunc func(*http.Request) (*http.Response, error)

func (f refreshRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLarkRefreshCanceledBeforeDoRetainsRefreshToken(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	client := &http.Client{Transport: refreshRoundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, context.Canceled
	})}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := refreshTestAdapter(t, "https://open.feishu.cn", client).RefreshContentGrant(ctx, "refresh-old")
	expectRefreshFailure(t, err, true, 0)
	if calls.Load() != 0 {
		t.Fatalf("canceled request reached RoundTripper: %d", calls.Load())
	}
}

func TestLarkRefreshCanceledInsideDoWithoutTraceIsUnknown(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	client := &http.Client{Transport: refreshRoundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, context.Canceled
	})}
	_, err := refreshTestAdapter(t, "https://open.feishu.cn", client).RefreshContentGrant(t.Context(), "refresh-old")
	expectRefreshFailure(t, err, false, 0)
	if calls.Load() != 1 {
		t.Fatalf("expected one uncertain RoundTripper call, got %d", calls.Load())
	}
}

func TestLarkRefreshSeparatesPreAndPostWriteFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		write bool
		retry bool
	}{
		{"dial failed before writing", false, true},
		{"request written before cancellation", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			client := &http.Client{Transport: refreshRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				if tt.write {
					httptrace.ContextClientTrace(r.Context()).WroteHeaders()
					httptrace.ContextClientTrace(r.Context()).WroteRequest(httptrace.WroteRequestInfo{})
					return nil, context.Canceled
				}
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
			})}
			_, err := refreshTestAdapter(t, "https://open.feishu.cn", client).RefreshContentGrant(t.Context(), "refresh-old")
			expectRefreshFailure(t, err, tt.retry, 0)
		})
	}
}

func TestLarkInitialExchangeKeepsRefreshExpiry(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"code":0,"access_token":"access","refresh_token":"refresh","expires_in":120,"refresh_token_expires_in":600,"tenant_key":"tenant-a"}`)
	}))
	defer server.Close()
	start := time.Now()
	grant, err := refreshTestAdapter(t, server.URL, nil).ExchangeContentGrant(t.Context(), "code", "verifier")
	if err != nil || grant.RefreshTokenExpiresAt == nil || grant.RefreshTokenExpiresAt.Before(start.Add(599*time.Second)) {
		t.Fatalf("grant=%#v err=%v", grant, err)
	}
}
