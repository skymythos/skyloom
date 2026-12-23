package enterpriseconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCLIRequestsCurrentApplicationUserScopes(t *testing.T) {
	for _, provider := range []string{"lark", "feishu"} {
		t.Run(provider, func(t *testing.T) {
			var version atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
					assertScopeAppCredentials(t, r)
					_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tenant-token"}`))
					return
				}
				if r.URL.Path != "/open-apis/application/v6/applications/app-a" || r.Header.Get("Authorization") != "Bearer tenant-token" || r.URL.Query().Get("lang") != "zh_cn" {
					t.Error("incorrect application scope lookup")
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				user := "calendar:calendar.event:create"
				if version.Add(1) > 1 {
					user = "im:message.send_as_user"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"app": map[string]any{"scopes": []enterpriseconnector.LarkApplicationScope{
					{Scope: "tenant:tenant:readonly", TokenTypes: []string{"tenant"}},
					{Scope: user, TokenTypes: []string{"user"}},
					{Scope: user, TokenTypes: []string{"user", "tenant"}},
				}}}})
			}))
			defer server.Close()
			adapter := applicationScopeAdapter(t, provider, server.URL)
			request := applicationScopeRequest(enterpriseconnector.PurposeContentGrant)
			request.RedirectURI = adapter.RedirectURI(enterpriseconnector.PurposeContentGrant)
			for _, want := range []string{"calendar:calendar.event:create", "im:message.send_as_user"} {
				raw, err := adapter.AuthorizationURL(t.Context(), request)
				if err != nil {
					t.Fatal(err)
				}
				u, _ := url.Parse(raw)
				if got := strings.Fields(u.Query().Get("scope")); !slices.Equal(got, []string{"offline_access", want}) {
					t.Fatalf("requested scopes=%v", got)
				}
				if u.Query().Get("client_id") != "app-a" || u.Query().Get("state") != "state" || u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("redirect_uri") != "https://fusion.test/auth/enterprise/"+provider+"/callback" {
					t.Fatal("OAuth transaction binding changed")
				}
			}
		})
	}
}

func assertScopeAppCredentials(t *testing.T, r *http.Request) {
	t.Helper()
	var body map[string]string
	if json.NewDecoder(r.Body).Decode(&body) != nil || body["app_id"] != "app-a" || body["app_secret"] != "fixture-secret" || r.Method != http.MethodPost {
		t.Error("incorrect application credential request")
	}
}

func applicationScopeAdapter(t *testing.T, provider, origin string) *enterpriseconnector.LarkAdapter {
	t.Helper()
	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{ProviderID: provider, AppID: "app-a", AppSecret: "fixture-secret", APIBaseURL: origin, RedirectURL: "https://fusion.test/auth/enterprise/" + provider + "/callback", LoginScopes: []string{"contact:user.base:readonly"}, ContentScopes: []string{"docs:document.content:read"}, UseApplicationScopes: true})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func applicationScopeRequest(purpose enterpriseconnector.Purpose) enterpriseconnector.AuthorizationRequest {
	return enterpriseconnector.AuthorizationRequest{Purpose: purpose, State: "state", Nonce: "nonce", CodeChallenge: "challenge", RedirectURI: "https://fusion.test/auth/enterprise/lark/callback"}
}

func TestApplicationScopeLookupDoesNotAffectLoginOrDocumentOnlyGrant(t *testing.T) {
	adapter := applicationScopeAdapter(t, "lark", "http://127.0.0.1:1")
	for _, purpose := range []enterpriseconnector.Purpose{enterpriseconnector.PurposeLogin, enterpriseconnector.PurposeContentGrant} {
		enterpriseconnector.LarkConfigPtr(adapter).UseApplicationScopes = purpose == enterpriseconnector.PurposeLogin
		raw, err := adapter.AuthorizationURL(t.Context(), applicationScopeRequest(purpose))
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(raw)
		want := "contact:user.base:readonly"
		if purpose == enterpriseconnector.PurposeContentGrant {
			want = "docs:document.content:read"
		}
		if u.Query().Get("scope") != want {
			t.Fatalf("purpose=%s scopes=%s", purpose, u.Query().Get("scope"))
		}
	}
}

func TestApplicationScopeFailuresDoNotCreateAuthorization(t *testing.T) {
	cases := []struct {
		name, body string
		status     int
		want       error
	}{
		{"missing-permission", `{"code":99991672,"msg":"fixture-secret tenant-token"}`, 400, enterpriseconnector.ErrApplicationScopeMissing},
		{"provider-error", `{"code":1,"msg":"fixture-secret tenant-token"}`, 200, enterpriseconnector.ErrProviderUnavailable},
		{"missing-code", `{"data":{"app":{"scopes":[]}}}`, 200, enterpriseconnector.ErrProviderUnavailable},
		{"missing-app", `{"code":0,"data":{}}`, 200, enterpriseconnector.ErrProviderUnavailable},
		{"missing-classification", `{"code":0,"data":{"app":{"scopes":[{"scope":"docx:read"}]}}}`, 200, enterpriseconnector.ErrProviderUnavailable},
		{"malformed-scope", `{"code":0,"data":{"app":{"scopes":[{"scope":"docx:read other:read","token_types":["user"]}]}}}`, 200, enterpriseconnector.ErrProviderUnavailable},
		{"non-json", `<html>fixture-secret</html>`, 502, enterpriseconnector.ErrProviderUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tenant-token"}`))
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			adapter := applicationScopeAdapter(t, "lark", server.URL)
			s, repo, principal, _ := cliAuthorityFixture(t)
			s.SetNewIDForTest(enterpriseconnector.NewID)
			s.ClearProvidersForTest()
			s.StoreRuntimeForTest(enterpriseconnector.DefaultOrganizationID, "lark", enterpriseconnector.TestRuntimeConfig{Provider: adapter, ContentEnabled: true, Revision: 1})
			_, err := s.BeginContentGrant(t.Context(), principal, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "w1"})
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "fixture-secret") || strings.Contains(err.Error(), "tenant-token") {
				t.Fatalf("failure classification=%v", err)
			}
			if repo.AuthorizationsCount() != 0 {
				t.Fatal("failed scope lookup left an OAuth transaction")
			}
		})
	}
}

func TestApplicationScopeLookupRefusesRedirectAndHonorsCancellation(t *testing.T) {
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	adapter := applicationScopeAdapter(t, "lark", server.URL)
	if _, err := adapter.AuthorizationURL(t.Context(), applicationScopeRequest(enterpriseconnector.PurposeContentGrant)); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("redirect error=%v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := adapter.AuthorizationURL(ctx, applicationScopeRequest(enterpriseconnector.PurposeContentGrant)); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("cancellation error=%v", err)
	}
	if leaked.Load() != 0 {
		t.Fatal("redirect target received application credentials")
	}
}
