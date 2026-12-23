package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/oauth"
	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type oauthReuseProbe struct {
	tokens  atomic.Int32
	refresh atomic.Int32
	calls   atomic.Int32
	onToken func(*http.Request)
}

func oauthReuseFixture(t *testing.T) (*Service, api.BindingRequest, *oauthReuseProbe) {
	t.Helper()
	s, _, _ := fixture(t)
	probe := &oauthReuseProbe{}
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{}`
		if r.URL.Path == "/token" {
			probe.tokens.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if r.Form.Get("grant_type") == "refresh_token" {
				probe.refresh.Add(1)
			}
			if probe.onToken != nil {
				probe.onToken(r)
			}
			expires := 3600
			if r.Form.Get("code") == "expiring" {
				expires = 1
			}
			raw, _ := json.Marshal(map[string]any{"access_token": "upstream-access", "refresh_token": "upstream-refresh", "token_type": "Bearer", "expires_in": expires})
			body = string(raw)
		} else {
			probe.calls.Add(1)
			if r.Header.Get("Authorization") != "Bearer upstream-access" {
				t.Error("upstream lost selected authorization")
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	s.oauth = oauth.New(s.config.Store, s.config.Client, s.checkURL)
	q := binding()
	q.Source = api.Source{Type: "openapi", URL: "http://api.test", Document: helloDocument, Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientID: "client", ClientSecret: "secret", AuthorizationURL: "https://auth.test/authorize", TokenURL: "https://auth.test/token", Scopes: []string{"read"}}}}
	return s, q, probe
}

func prepareOAuthVersion(t *testing.T, s *Service, q api.BindingRequest) api.Prepared {
	t.Helper()
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func beginOAuthReuse(t *testing.T, s *Service, id string) string {
	t.Helper()
	value, err := s.beginOAuth(t.Context(), api.OAuthBeginRequest{ConnectionID: id, CallbackURL: "https://console.test/callback", ReturnTo: "/marketplace"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(value.URL)
	if err != nil {
		t.Fatal(err)
	}
	return target.Query().Get("state")
}

func authorizeOAuthReuse(t *testing.T, s *Service, id, code string) {
	t.Helper()
	state := beginOAuthReuse(t, s, id)
	if _, err := s.oauth.Finish(t.Context(), api.OAuthCallback{State: state, Code: code}); err != nil {
		t.Fatal(err)
	}
}

// 版本升级可以复用授权，但地址、租约、发布范围和实时管理员策略各自冻结。
func TestOAuthReusesAcrossVersionsWithoutSharingToolPermissions(t *testing.T) {
	s, q, probe := oauthReuseFixture(t)
	first := prepareOAuthVersion(t, s, q)
	authorizeOAuthReuse(t, s, first.ConnectionID, "first")
	q.Version, q.Source.AllowedTools = "2.0.0", []string{"hello"}
	second := prepareOAuthVersion(t, s, q)
	if second.AuthStatus != "authorized" || first.ConnectionID == second.ConnectionID || s.verify(second.ConnectionID, first.Headers["Authorization"]) {
		t.Fatal("OAuth reuse changed the version binding or crossed the lease boundary")
	}
	if _, err := s.policy(t.Context(), api.PolicyRequest{ConnectionID: first.ConnectionID, Enabled: true, AllowedTools: []string{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.call(t.Context(), first.ConnectionID, "hello", json.RawMessage(`{}`)); !errors.Is(err, ErrForbidden) {
		t.Fatal("OAuth reuse widened the first version's policy", err)
	}
	if _, err := s.call(t.Context(), second.ConnectionID, "hello", json.RawMessage(`{}`)); err != nil {
		t.Fatal("compatible version could not use the existing grant", err)
	}
	if _, err := s.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.ConnectionID, second.ConnectionID} {
		c, _, err := s.load(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.headers(t.Context(), id, c.Binding); !errors.Is(err, ErrAuthorization) {
			t.Fatal("other version bypassed shared revocation", err)
		}
	}
	q.Version = "3.0.0"
	if p := prepareOAuthVersion(t, s, q); p.AuthStatus != "revoked" {
		t.Fatal("new version restored a revoked grant")
	}
	if probe.tokens.Load() != 1 || probe.calls.Load() != 1 {
		t.Fatal("reuse reauthorized or a denied call reached upstream")
	}
}

func TestOAuthVersionReuseKeepsIdentityAndConfigurationIsolation(t *testing.T) {
	for _, field := range []string{"user", "workspace", "environment", "asset", "purpose", "resource", "client", "secret", "scopes", "authorization endpoint", "token endpoint"} {
		t.Run(field, func(t *testing.T) {
			s, q, probe := oauthReuseFixture(t)
			first := prepareOAuthVersion(t, s, q)
			authorizeOAuthReuse(t, s, first.ConnectionID, "first")
			q.Version = "2.0.0"
			switch field {
			case "user":
				q.OwnerUserID = "bob"
			case "workspace":
				q.WorkspaceID = "other"
			case "environment":
				q.EnvironmentID = "other"
			case "asset":
				q.AssetID = "other"
			case "purpose":
				q.Purpose = "other"
			case "resource":
				q.Source.URL = "http://other.test"
			case "client":
				q.Source.Auth.OAuth.ClientID = "other"
			case "secret":
				q.Source.Auth.OAuth.ClientSecret = "other"
			case "scopes":
				q.Source.Auth.OAuth.Scopes = []string{"write"}
			case "authorization endpoint":
				q.Source.Auth.OAuth.AuthorizationURL = "https://other.test/authorize"
			case "token endpoint":
				q.Source.Auth.OAuth.TokenURL = "https://other.test/token"
			}
			second := prepareOAuthVersion(t, s, q)
			if second.AuthStatus != "authorization_required" {
				t.Fatal("incompatible binding reused OAuth authorization", second.AuthStatus)
			}
			if _, err := s.call(t.Context(), second.ConnectionID, "hello", json.RawMessage(`{}`)); !errors.Is(err, ErrAuthorization) || probe.calls.Load() != 0 {
				t.Fatal("unrelated OAuth grant reached upstream", err)
			}
		})
	}
}

func TestOAuthRevocationBlocksOtherVersionCallbackAndAllowsExplicitReauthorization(t *testing.T) {
	s, q, _ := oauthReuseFixture(t)
	first := prepareOAuthVersion(t, s, q)
	state := beginOAuthReuse(t, s, first.ConnectionID)
	q.Version = "2.0.0"
	second := prepareOAuthVersion(t, s, q)
	if _, err := s.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.oauth.Finish(t.Context(), api.OAuthCallback{State: state, Code: "late"}); !errors.Is(err, oauth.ErrRevoked) {
		t.Fatal("other version's callback resurrected a revoked grant", err)
	}
	authorizeOAuthReuse(t, s, second.ConnectionID, "reauthorized")
	q.Version = "1.0.0"
	if p := prepareOAuthVersion(t, s, q); p.AuthStatus != "authorized" {
		t.Fatal("explicit reauthorization did not reach compatible versions")
	}
}

func TestOAuthRefreshIsSharedAcrossVersions(t *testing.T) {
	s, q, probe := oauthReuseFixture(t)
	first := prepareOAuthVersion(t, s, q)
	authorizeOAuthReuse(t, s, first.ConnectionID, "expiring")
	q.Version = "2.0.0"
	second := prepareOAuthVersion(t, s, q)
	finished := make(chan error, 2)
	for _, id := range []string{first.ConnectionID, second.ConnectionID} {
		go func() { _, err := s.call(t.Context(), id, "hello", json.RawMessage(`{}`)); finished <- err }()
	}
	for range 2 {
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	}
	if probe.refresh.Load() != 1 || probe.calls.Load() != 2 {
		t.Fatal("compatible versions refreshed the same grant more than once")
	}
}

// 撤权发生在上游已收到 code/refresh 后；任何兼容版本都不能用迟到写入复活授权。
func TestOAuthOtherVersionRevocationWinsInflightExchange(t *testing.T) {
	for _, phase := range []string{"code", "refresh"} {
		t.Run(phase, func(t *testing.T) {
			s, q, probe := oauthReuseFixture(t)
			entered, release := make(chan struct{}), make(chan struct{})
			probe.onToken = func(r *http.Request) {
				if r.Form.Get("code") == "late" || r.Form.Get("grant_type") == "refresh_token" {
					close(entered)
					<-release
				}
			}
			first := prepareOAuthVersion(t, s, q)
			var state string
			if phase == "code" {
				state = beginOAuthReuse(t, s, first.ConnectionID)
			} else {
				authorizeOAuthReuse(t, s, first.ConnectionID, "expiring")
			}
			q.Version = "2.0.0"
			second := prepareOAuthVersion(t, s, q)
			done := make(chan error, 1)
			go func() {
				if phase == "code" {
					_, err := s.oauth.Finish(t.Context(), api.OAuthCallback{State: state, Code: "late"})
					done <- err
				} else {
					_, err := s.call(t.Context(), first.ConnectionID, "hello", json.RawMessage(`{}`))
					done <- err
				}
			}()
			<-entered
			_, err := s.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID})
			close(release)
			if err != nil {
				t.Fatal(err)
			}
			if err = <-done; !errors.Is(err, oauth.ErrRevoked) && !errors.Is(err, ErrAuthorization) {
				t.Fatal("late exchange survived another version's revocation", err)
			}
			if p := prepareOAuthVersion(t, s, q); p.AuthStatus != "revoked" || probe.calls.Load() != 0 {
				t.Fatal("revoked grant reached upstream")
			}
		})
	}
}

func TestOAuthClientRotationRevokesCompatibleVersionsAndRejectsStaleProjection(t *testing.T) {
	for _, field := range []string{"CLIENT_SECRET", "CLIENT_ID"} {
		t.Run(field, func(t *testing.T) {
			s, q, _ := oauthReuseFixture(t)
			q.CredentialRevisions = map[string]uint64{"artifact." + field: 1}
			first := prepareOAuthVersion(t, s, q)
			authorizeOAuthReuse(t, s, first.ConnectionID, "first")
			q.Version = "2.0.0"
			second := prepareOAuthVersion(t, s, q)
			state := beginOAuthReuse(t, s, first.ConnectionID)
			stale := q
			config := *q.Source.Auth.OAuth
			if field == "CLIENT_ID" {
				config.ClientID = "rotated"
			} else {
				config.ClientSecret = "rotated"
			}
			q.Source.Auth.OAuth = &config
			q.CredentialRevisions = map[string]uint64{"artifact." + field: 2}
			rotated := prepareOAuthVersion(t, s, q)
			if rotated.ConnectionID != second.ConnectionID || rotated.AuthStatus == "authorized" {
				t.Fatal("rotation reused the old grant or changed the version address")
			}
			if _, err := s.oauth.Finish(t.Context(), api.OAuthCallback{State: state, Code: "late"}); !errors.Is(err, oauth.ErrRevoked) {
				t.Fatal("old callback survived rotation from another version", err)
			}
			authorizeOAuthReuse(t, s, rotated.ConnectionID, "rotated")
			if _, err := s.Prepare(t.Context(), stale); !errors.Is(err, storage.ErrConflict) {
				t.Fatal("old credential projection replaced the rotated grant", err)
			}
			old, _, err := s.load(t.Context(), first.ConnectionID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.headers(t.Context(), first.ConnectionID, old.Binding); !errors.Is(err, ErrAuthorization) {
				t.Fatal("rotation left the other version's old grant usable", err)
			}
			if p := prepareOAuthVersion(t, s, q); p.AuthStatus != "authorized" {
				t.Fatal("rejected old projection revoked the new grant")
			}
		})
	}
}

type oauthSharedGrantFailureStore struct {
	storage.Store
	failure error
}

func (s oauthSharedGrantFailureStore) Get(ctx context.Context, key string) (storage.Record, error) {
	if strings.HasPrefix(key, "oauth:token:shared:") {
		return storage.Record{}, s.failure
	}
	return s.Store.Get(ctx, key)
}

func TestOAuthSharedGrantFailureCannotFallBackToVersionGrant(t *testing.T) {
	s, q, probe := oauthReuseFixture(t)
	p := prepareOAuthVersion(t, s, q)
	authorizeOAuthReuse(t, s, p.ConnectionID, "first")
	failure := errors.New("shared authorization unavailable")
	store := oauthSharedGrantFailureStore{Store: s.config.Store, failure: failure}
	s.config.Store = store
	s.oauth = oauth.New(store, s.config.Client, s.checkURL)
	operations := []func() error{
		func() error { _, err := s.authStatus(t.Context(), p.ConnectionID, q); return err },
		func() error {
			_, err := s.call(t.Context(), p.ConnectionID, "hello", json.RawMessage(`{}`))
			return err
		},
		func() error {
			_, err := s.beginOAuth(t.Context(), api.OAuthBeginRequest{ConnectionID: p.ConnectionID})
			return err
		},
		func() error {
			_, err := s.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: p.ConnectionID})
			return err
		},
		func() error {
			config := *q.Source.Auth.OAuth
			config.ClientSecret = "rotated"
			q.Source.Auth.OAuth = &config
			_, err := s.Prepare(t.Context(), q)
			return err
		},
	}
	for _, operation := range operations {
		if err := operation(); !errors.Is(err, failure) {
			t.Fatal("shared grant failure became authorization success or user reauthorization", err)
		}
	}
	if probe.calls.Load() != 0 || probe.tokens.Load() != 1 {
		t.Fatal("unavailable shared authorization reached upstream")
	}
}

func TestOAuthRotatedConfigurationCannotShareAnotherConfigurationsGrantRecord(t *testing.T) {
	s, original, _ := oauthReuseFixture(t)
	first := prepareOAuthVersion(t, s, original)
	authorizeOAuthReuse(t, s, first.ConnectionID, "original")
	oldVersion := original
	oldVersion.Version = "2.0.0"
	second := prepareOAuthVersion(t, s, oldVersion)
	rotated := original
	config := *original.Source.Auth.OAuth
	config.ClientSecret = "new-configuration"
	rotated.Source.Auth.OAuth = &config
	changed := prepareOAuthVersion(t, s, rotated)
	authorizeOAuthReuse(t, s, changed.ConnectionID, "rotated")
	authorizeOAuthReuse(t, s, second.ConnectionID, "explicit-old-configuration")
	if status := prepareOAuthVersion(t, s, rotated).AuthStatus; status != "authorized" {
		t.Fatal("authorizing the old configuration overwrote the rotated configuration", status)
	}
	if _, err := s.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID}); err != nil {
		t.Fatal(err)
	}
	if status := prepareOAuthVersion(t, s, rotated).AuthStatus; status != "authorized" {
		t.Fatal("revoking the old configuration revoked a different OAuth configuration", status)
	}
}
