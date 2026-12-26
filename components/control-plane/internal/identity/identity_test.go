package identity_test

import (
	"bytes"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStaticBearerMiddlewareInjectsConfiguredPrincipal(t *testing.T) {
	t.Parallel()

	authenticator, err := identity.NewStaticBearerAuthenticator(identity.StaticBearerConfig{
		AdminToken:         "admin-token",
		MemberToken:        "member-token",
		MemberWorkspaceIDs: []string{"platform-engineering"},
	})
	if err != nil {
		t.Fatal(err)
	}

	handler := authenticator.Middleware(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		principal, ok := identity.PrincipalFromContext(request.Context())
		if !ok {
			t.Fatal("principal is not present in request context")
		}
		if principal.SubjectID != "static-admin" || !principal.HasRole(identity.RolePlatformAdmin) || principal.HasRole(identity.RoleWorkspaceMember) {
			t.Fatalf("admin principal = %#v", principal)
		}
		writer.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer admin-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}

func TestBrowserLoginExchangesBearerForHTTPOnlySession(t *testing.T) {
	t.Parallel()
	authenticator, err := identity.NewStaticBearerAuthenticator(identity.StaticBearerConfig{AdminToken: "admin-token"})
	if err != nil {
		t.Fatal(err)
	}
	loginRequest := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"token":"admin-token"}`))
	loginResponse := httptest.NewRecorder()
	authenticator.LoginHandler().ServeHTTP(loginResponse, loginRequest)
	if loginResponse.Code != http.StatusNoContent || len(loginResponse.Result().Cookies()) != 1 {
		t.Fatalf("login status = %d, cookies = %#v", loginResponse.Code, loginResponse.Result().Cookies())
	}
	cookie := loginResponse.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Value == "admin-token" {
		t.Fatalf("browser session cookie = %#v", cookie)
	}
	called := false
	handler := authenticator.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		principal, ok := identity.PrincipalFromContext(request.Context())
		called = ok && principal.HasRole(identity.RolePlatformAdmin)
	}))
	authenticatedRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	authenticatedRequest.AddCookie(cookie)
	handler.ServeHTTP(httptest.NewRecorder(), authenticatedRequest)
	if !called {
		t.Fatal("browser session was not accepted by middleware")
	}

	logoutRequest := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	logoutRequest.AddCookie(cookie)
	logoutResponse := httptest.NewRecorder()
	authenticator.LogoutHandler().ServeHTTP(logoutResponse, logoutRequest)
	if logoutResponse.Code != http.StatusNoContent || logoutResponse.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("logout status = %d, cookies = %#v", logoutResponse.Code, logoutResponse.Result().Cookies())
	}
	called = false
	revokedRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	revokedRequest.AddCookie(cookie)
	revokedResponse := httptest.NewRecorder()
	handler.ServeHTTP(revokedResponse, revokedRequest)
	if called || revokedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d, called = %t", revokedResponse.Code, called)
	}
}

func TestBrowserLoginPrunesExpiredSessionsAndEnforcesBound(t *testing.T) {
	t.Parallel()
	authenticator, err := identity.NewStaticBearerAuthenticator(identity.StaticBearerConfig{AdminToken: "admin-token"})
	if err != nil {
		t.Fatal(err)
	}
	identity.SeedBrowserSessionsForTest(authenticator, time.Now())

	loginRequest := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"token":"admin-token"}`))
	loginResponse := httptest.NewRecorder()
	authenticator.LoginHandler().ServeHTTP(loginResponse, loginRequest)
	if loginResponse.Code != http.StatusNoContent {
		t.Fatalf("login status = %d", loginResponse.Code)
	}
	if count := identity.BrowserSessionCount(authenticator); count != identity.MaxBrowserSessions {
		t.Fatalf("session count = %d, want %d", count, identity.MaxBrowserSessions)
	}
	if identity.HasBrowserSession(authenticator, "expired") {
		t.Fatal("expired session was not pruned")
	}
}

func TestStaticBearerMiddlewareAcceptsMemberToken(t *testing.T) {
	t.Parallel()

	authenticator, err := identity.NewStaticBearerAuthenticator(identity.StaticBearerConfig{
		AdminToken:         "admin-token",
		MemberToken:        "member-token",
		MemberWorkspaceIDs: []string{"platform-engineering"},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := authenticator.Middleware(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		principal, ok := identity.PrincipalFromContext(request.Context())
		if !ok || principal.SubjectID != "static-member" || !principal.HasRole(identity.RoleWorkspaceMember) || principal.HasRole(identity.RolePlatformAdmin) || !principal.CanAccessWorkspace("platform-engineering") || principal.CanAccessWorkspace("payments") {
			t.Fatalf("member principal = %#v, exists = %t", principal, ok)
		}
		writer.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer member-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}

func TestStaticBearerMiddlewareRejectsUnauthenticatedRequests(t *testing.T) {
	t.Parallel()

	authenticator, err := identity.NewStaticBearerAuthenticator(identity.StaticBearerConfig{AdminToken: "admin-token"})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	handler := authenticator.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))

	for _, authorization := range []string{"", "Basic admin-token", "Bearer wrong-token", "Bearer"} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		if authorization != "" {
			request.Header.Set("Authorization", authorization)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("authorization %q: status = %d, want %d", authorization, response.Code, http.StatusUnauthorized)
		}
		if response.Header().Get("WWW-Authenticate") != `Bearer realm="fusion"` {
			t.Fatalf("authorization %q: WWW-Authenticate = %q", authorization, response.Header().Get("WWW-Authenticate"))
		}
	}
	if called {
		t.Fatal("next handler was called for an unauthenticated request")
	}
}

func TestStaticBearerMiddlewareUsesExplicitLocalDevAdminModeWhenTokensAreUnset(t *testing.T) {
	t.Parallel()

	authenticator, err := identity.NewStaticBearerAuthenticator(identity.StaticBearerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if authenticator.Mode() != identity.ModeLocalDevAdmin {
		t.Fatalf("mode = %q, want %q", authenticator.Mode(), identity.ModeLocalDevAdmin)
	}
	handler := authenticator.Middleware(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		principal, ok := identity.PrincipalFromContext(request.Context())
		if !ok || principal.SubjectID != "local-dev-admin" || !principal.HasRole(identity.RolePlatformAdmin) {
			t.Fatalf("local development principal = %#v, exists = %t", principal, ok)
		}
		writer.WriteHeader(http.StatusNoContent)
	}))

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}

func TestNewStaticBearerAuthenticatorRejectsAmbiguousTokens(t *testing.T) {
	t.Parallel()

	_, err := identity.NewStaticBearerAuthenticator(identity.StaticBearerConfig{AdminToken: "same-token", MemberToken: "same-token"})
	if err == nil {
		t.Fatal("NewStaticBearerAuthenticator() error = nil, want error for identical role tokens")
	}
}

func TestPrincipalContextRoundTrip(t *testing.T) {
	t.Parallel()

	want := identity.Principal{SubjectID: "user-123", Roles: []identity.Role{identity.RoleWorkspaceMember}}
	got, ok := identity.PrincipalFromContext(identity.WithPrincipal(t.Context(), want))
	if !ok || got.SubjectID != want.SubjectID || len(got.Roles) != 1 || got.Roles[0] != identity.RoleWorkspaceMember {
		t.Fatalf("principal = %#v, exists = %t", got, ok)
	}
}
