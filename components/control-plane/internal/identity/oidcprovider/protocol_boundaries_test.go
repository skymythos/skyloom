package oidcprovider

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestProtocolRequiresFreshSessionForPromptLogin(t *testing.T) {
	f := newFixture(t)
	f.login(t)
	resume := f.authorization(t, url.Values{"prompt": {"login"}})
	response := f.get(t, resume)
	loginURL, _ := url.Parse(response.Header.Get("Location"))
	if loginURL.Path != "/login" {
		t.Fatalf("existing session satisfied prompt login: %s", loginURL)
	}
	f.login(t)
	callback := f.get(t, resume).Header.Get("Location")
	response = f.get(t, callback)
	redirect, _ := url.Parse(response.Header.Get("Location"))
	if redirect.Query().Get("code") == "" {
		t.Fatalf("fresh password login failed: %s", redirect)
	}
	maxAge := f.authorization(t, url.Values{"prompt": {"none"}, "max_age": {"0"}})
	rejected, _ := url.Parse(maxAge)
	if rejected.Query().Get("error") != "login_required" {
		t.Fatal("max_age=0 reused stale session")
	}
}

func TestProtocolRejectsRedirectAndExpiredTransactions(t *testing.T) {
	f := newFixture(t)
	target := f.config.Issuer + "/authorize?" + url.Values{"client_id": {"maas"}, "redirect_uri": {"https://attacker.example/callback"}, "response_type": {"code"}, "scope": {"openid"}}.Encode()
	response := f.get(t, target)
	if response.StatusCode < 400 || response.Header.Get("Location") != "" {
		t.Fatal("unregistered redirect was used")
	}
	resume := f.authorization(t, nil)
	parsed, _ := url.Parse(resume)
	if _, err := f.pool.Exec(t.Context(), `UPDATE oidc_provider_requests SET expires_at=now()-interval '1 second' WHERE id=$1`, parsed.Query().Get("id")); err != nil {
		t.Fatal(err)
	}
	if result := f.get(t, resume); result.StatusCode != http.StatusBadRequest {
		t.Fatal("expired authorization resumed")
	}
	if result := f.get(t, "/oidc/resume?id=../invalid"); result.StatusCode != http.StatusBadRequest {
		t.Fatal("invalid transaction accepted")
	}
	if _, err := New(t.Context(), f.config, f.pool, f.identities, []byte(strings.Repeat("x", 32))); err == nil {
		t.Fatal("changed root key silently replaced persisted signer")
	}
}

func TestProviderRequestBoundsAndSecureCookie(t *testing.T) {
	f := newFixture(t)
	req, _ := http.NewRequest(http.MethodPut, f.config.Issuer+"/authorize", nil)
	response, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatal("unexpected method accepted")
	}
	response, err = f.client.Get(f.config.Issuer + "/authorize?" + strings.Repeat("x", 17<<10))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusRequestURITooLong {
		t.Fatal("unbounded query accepted")
	}
	f.authorization(t, nil)
	issuer, _ := url.Parse(f.config.Issuer)
	if len(f.client.Jar.Cookies(issuer)) == 0 {
		t.Fatal("browser binding cookie absent")
	}
}
