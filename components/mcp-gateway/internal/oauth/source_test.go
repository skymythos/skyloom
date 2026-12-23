package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestDelayedBeginCannotRestoreRotatedSource(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			if requests.Add(1) == 1 {
				close(entered)
				<-release
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/.well-known/oauth-protected-resource/mcp":
			_, _ = fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q]}`, server.URL+"/mcp", server.URL)
		case "/.well-known/oauth-authorization-server":
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q}`, server.URL, server.URL+"/authorize", server.URL+"/token")
		case "/token":
			_, secret, _ := r.BasicAuth()
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, secret+"-token")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m := New(newStore(), server.Client(), allowURL)
	oldSource := discoveredSource(server.URL)
	oldSource.Auth.OAuth.ClientID = "client"
	oldSource.Auth.OAuth.ClientSecret = "old"
	newSource := oldSource
	newConfig := *oldSource.Auth.OAuth
	newConfig.ClientSecret = "new"
	newSource.Auth.OAuth = &newConfig
	type result struct {
		begin api.OAuthBegin
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := m.Begin(context.Background(), "binding", oldSource, "https://fusion.example/oauth/callback", "/settings")
		done <- result{value, err}
	}()
	<-entered
	if err := m.Revoke(context.Background(), "binding"); err != nil {
		t.Fatal(err)
	}
	close(release)
	previous := <-done
	if previous.err != nil {
		t.Fatal(previous.err)
	}
	target, err := url.Parse(previous.begin.URL)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, m, target.Query().Get("state"), "old-code")
	if token, err := m.TokenForSource(context.Background(), "binding", newSource); !errors.Is(err, ErrAuthorizationRequired) || token != "" {
		t.Fatal(token, err)
	}
	if status, err := m.StatusForSource(context.Background(), "binding", newSource); err != nil || status != "authorization_required" {
		t.Fatal(status, err)
	}
	query := begin(t, m, "binding", newSource)
	finish(t, m, query.Get("state"), "new-code")
	if token, err := m.TokenForSource(context.Background(), "binding", newSource); err != nil || token != "new-token" {
		t.Fatal(token, err)
	}
	if status, err := m.StatusForSource(context.Background(), "binding", newSource); err != nil || status != "authorized" {
		t.Fatal(status, err)
	}
}

func TestSourceFingerprintAndLegacyGrant(t *testing.T) {
	source := sourceFor("https://upstream.example")
	original, err := sourceFingerprint(source)
	if err != nil {
		t.Fatal(err)
	}
	changed := source
	changed.Headers = map[string]string{"X-Static": "value"}
	changed.AllowedTools = []string{"one"}
	changed.Document = "ignored"
	fingerprint, err := sourceFingerprint(changed)
	if err != nil || fingerprint != original {
		t.Fatal("non-oauth policy changed fingerprint", err)
	}
	changed.URL += "/new"
	fingerprint, err = sourceFingerprint(changed)
	if err != nil || fingerprint == original {
		t.Fatal("URL change not detected", err)
	}
	m := New(newStore(), nil, allowURL)
	value := grant{Status: "authorized", AccessToken: "legacy"}
	if err = m.write(context.Background(), tokenKey("legacy"), value, 0); err != nil {
		t.Fatal(err)
	}
	if token, err := m.TokenForSource(context.Background(), "legacy", source); token != "" || !errors.Is(err, ErrAuthorizationRequired) {
		t.Fatal(token, err)
	}
	if status, err := m.StatusForSource(context.Background(), "legacy", source); err != nil || status != "authorization_required" {
		t.Fatal(status, err)
	}
	if status, err := m.StatusForSource(context.Background(), "missing", source); err != nil || status != "authorization_required" {
		t.Fatal(status, err)
	}
	if token, err := m.TokenForSource(context.Background(), "missing", source); token != "" || !errors.Is(err, ErrAuthorizationRequired) {
		t.Fatal(token, err)
	}
}

type readHookStore struct {
	*memoryStore
	reads       atomic.Int32
	beforeThird func()
}

func (s *readHookStore) Get(ctx context.Context, key string) (storage.Record, error) {
	if s.reads.Add(1) == 3 {
		s.beforeThird()
	}
	return s.memoryStore.Get(ctx, key)
}

func TestTokenForSourceRechecksGrantBeforeReturning(t *testing.T) {
	for _, scenario := range []string{"revoke", "change", "storage failure"} {
		t.Run(scenario, func(t *testing.T) {
			base := newStore()
			store := &readHookStore{memoryStore: base}
			m := New(store, nil, allowURL)
			source := sourceFor("https://upstream.example")
			fingerprint, err := sourceFingerprint(source)
			if err != nil {
				t.Fatal(err)
			}
			value := grant{Status: "authorized", Client: clientConfig{SourceFingerprint: fingerprint}, AccessToken: "token"}
			if err = m.write(context.Background(), tokenKey("id"), value, 0); err != nil {
				t.Fatal(err)
			}
			store.beforeThird = func() {
				switch scenario {
				case "revoke":
					value.Status = "revoked"
				case "change":
					value.Client.SourceFingerprint = "different"
				case "storage failure":
					base.failure = errors.New("storage unavailable")
					return
				}
				if err := m.write(context.Background(), tokenKey("id"), value, 1); err != nil {
					t.Error(err)
				}
			}
			token, err := m.TokenForSource(context.Background(), "id", source)
			if token != "" || err == nil {
				t.Fatal(token, err)
			}
			if scenario == "revoke" && !errors.Is(err, ErrRevoked) {
				t.Fatal(err)
			}
			if scenario == "change" && !errors.Is(err, ErrAuthorizationRequired) {
				t.Fatal(err)
			}
			if scenario == "storage failure" && (errors.Is(err, ErrAuthorizationRequired) || errors.Is(err, ErrRevoked)) {
				t.Fatal(err)
			}
		})
	}
}

func TestSourceAwareStorageFailureAndRevocation(t *testing.T) {
	store := newStore()
	m := New(store, nil, allowURL)
	source := sourceFor("https://upstream.example")
	if err := m.Revoke(context.Background(), "id"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.TokenForSource(context.Background(), "id", source); !errors.Is(err, ErrRevoked) {
		t.Fatal(err)
	}
	if status, err := m.StatusForSource(context.Background(), "id", source); err != nil || status != "revoked" {
		t.Fatal(status, err)
	}
	store.failure = errors.New("store down")
	if _, err := m.StatusForSource(context.Background(), "id", source); err == nil {
		t.Fatal("storage failure hidden")
	}
	if _, err := m.TokenForSource(context.Background(), "id", source); err == nil || errors.Is(err, ErrAuthorizationRequired) {
		t.Fatal(err)
	}
}
