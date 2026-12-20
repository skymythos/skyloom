package oidcprovider

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// TestProtocolSurvivesRestart 验证真实 HTTP、Postgres 持久事务和签名，不以路由字符串断言代替协议。
func TestProtocolSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	resume := f.authorization(t, nil)
	loginRedirect := f.get(t, resume)
	loginURL, _ := url.Parse(loginRedirect.Header.Get("Location"))
	if loginURL.Path != "/login" || !strings.HasPrefix(loginURL.Query().Get("next"), "/oidc/resume?id=") {
		t.Fatalf("unsafe login restore: %s", loginURL)
	}
	oldKey := providerKey{storage: f.provider.storage}.ID()
	restarted, err := New(t.Context(), f.config, f.pool, f.identities, f.key)
	if err != nil {
		t.Fatal(err)
	}
	f.provider = restarted
	if providerKeyID := (providerKey{storage: restarted.storage}).ID(); providerKeyID != oldKey {
		t.Fatal("signing key changed across restart")
	}
	f.login(t)
	callback := f.get(t, resume).Header.Get("Location")
	result := f.get(t, callback)
	location, _ := url.Parse(result.Header.Get("Location"))
	if location.Query().Get("state") != "rp-state" {
		t.Fatal("RP state lost")
	}
	response, tokens := f.exchange(t, location.Query().Get("code"), strings.Repeat("v", 43))
	if response.StatusCode != 200 {
		t.Fatalf("exchange: %v", tokens)
	}
	claims := f.verifiedClaims(t, tokens)
	if claims["sub"] != f.user.ID || claims["nonce"] != "rp-nonce" || claims["platform_role"] != "admin" || claims["email"] != f.user.Email {
		t.Fatalf("wrong identity claims: %v", claims)
	}
	verifyUserInfo(t, f, tokens["access_token"].(string))
}

func verifyUserInfo(t *testing.T, f *fixture, accessToken string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, f.config.Issuer+"/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+accessToken)
	info, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = info.Body.Close() }()
	var profile map[string]any
	_ = json.NewDecoder(info.Body).Decode(&profile)
	if info.StatusCode != 200 || profile["sub"] != f.user.ID {
		t.Fatalf("userinfo: HTTP %d %v", info.StatusCode, profile)
	}
}

func TestProtocolRejectsUnsafeAuthorization(t *testing.T) {
	f := newFixture(t)
	none := f.authorization(t, url.Values{"prompt": {"none"}})
	parsed, _ := url.Parse(none)
	if parsed.Query().Get("error") != "login_required" {
		t.Fatalf("prompt none: %s", none)
	}
	for _, change := range []url.Values{{"code_challenge_method": {"plain"}}, {"nonce": {""}}, {"state": {""}}, {"prompt": {"consent"}}, {"prompt": {"select_account"}}} {
		redirect := f.authorization(t, change)
		parsed, _ := url.Parse(redirect)
		if parsed.Query().Get("error") == "" {
			t.Fatalf("unsafe authorization accepted: %v", change)
		}
	}
	redirect := f.authorization(t, nil)
	stolen := &http.Client{Transport: f.client.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := stolen.Get(f.server.URL + redirect)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != 400 {
		t.Fatalf("different browser resumed transaction: HTTP %d", response.StatusCode)
	}
}

func TestProtocolCodeOneUseAndCurrentAuthority(t *testing.T) {
	f := newFixture(t)
	f.login(t)
	code := f.code(t)
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			response, _ := f.exchange(t, code, strings.Repeat("v", 43))
			if response.StatusCode == 200 {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("concurrent code redemption successes: %d", successes.Load())
	}
	badCode := f.code(t)
	if response, _ := f.exchange(t, badCode, strings.Repeat("x", 43)); response.StatusCode == 200 {
		t.Fatal("wrong PKCE accepted")
	}
	if response, _ := f.exchange(t, badCode, strings.Repeat("v", 43)); response.StatusCode == 200 {
		t.Fatal("consumed code restored")
	}
}

func TestProtocolCurrentAuthority(t *testing.T) {
	f := newFixture(t)
	f.login(t)
	code := f.code(t)
	if err := f.repository.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: f.user.ID, Role: identity.PlatformRoleMember}); err != nil {
		t.Fatal(err)
	}
	response, tokens := f.exchange(t, code, strings.Repeat("v", 43))
	if response.StatusCode != 200 {
		t.Fatalf("demoted member rejected: %v", tokens)
	}
	claims := f.verifiedClaims(t, tokens)
	if claims["platform_role"] != "member" {
		t.Fatal("stale admin authority signed")
	}
	code = f.code(t)
	user, err := f.repository.FindUserByID(t.Context(), f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	revision := user.Revision
	user.Status = identity.UserSuspended
	if _, err = f.repository.SaveUser(t.Context(), user, revision); err != nil {
		t.Fatal(err)
	}
	if response, _ := f.exchange(t, code, strings.Repeat("v", 43)); response.StatusCode == 200 {
		t.Fatal("suspended account received tokens")
	}
}
