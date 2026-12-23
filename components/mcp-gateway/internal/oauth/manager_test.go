package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type memoryStore struct {
	mu      sync.Mutex
	records map[string]storage.Record
	failure error
}

func newStore() *memoryStore { return &memoryStore{records: map[string]storage.Record{}} }
func (s *memoryStore) Get(_ context.Context, key string) (storage.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		return storage.Record{}, s.failure
	}
	record, ok := s.records[key]
	if !ok {
		return record, storage.ErrNotFound
	}
	return record, nil
}
func (s *memoryStore) Put(_ context.Context, key string, value json.RawMessage, version uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		return s.failure
	}
	record := s.records[key]
	if record.Version != version {
		return storage.ErrConflict
	}
	s.records[key] = storage.Record{Version: version + 1, Value: append(json.RawMessage(nil), value...)}
	return nil
}
func allowURL(string) error { return nil }
func sourceFor(server string) api.Source {
	return api.Source{Type: "remote_mcp", URL: server + "/mcp", Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientID: "client", AuthorizationURL: server + "/authorize", TokenURL: server + "/token", Scopes: []string{"read"}}}}
}
func begin(t *testing.T, m *Manager, id string, source api.Source) url.Values {
	t.Helper()
	result, err := m.Begin(context.Background(), id, source, "https://fusion.example/oauth/callback", "/settings")
	if err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(result.URL)
	if err != nil {
		t.Fatal(err)
	}
	return target.Query()
}
func finish(t *testing.T, m *Manager, state, code string) {
	t.Helper()
	result, err := m.Finish(context.Background(), api.OAuthCallback{State: state, Code: code})
	if err != nil || result.ReturnTo != "/settings" {
		t.Fatalf("finish=%+v err=%v", result, err)
	}
}

func TestPKCEResourceAndIsolation(t *testing.T) {
	store := newStore()
	var queries sync.Map
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		code := r.Form.Get("code")
		expected, _ := queries.Load(code)
		challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if expected != base64.RawURLEncoding.EncodeToString(challenge[:]) {
			t.Error("PKCE mismatch")
		}
		if r.Form.Get("resource") == "" || r.Form.Get("redirect_uri") != "https://fusion.example/oauth/callback" {
			t.Error("missing binding")
		}
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600,"refresh_token":"refresh"}`, code)
	}))
	defer server.Close()
	m := New(store, server.Client(), allowURL)
	source := sourceFor(server.URL)
	for _, id := range []string{"user-a", "user-b"} {
		query := begin(t, m, id, source)
		queries.Store(id, query.Get("code_challenge"))
		if query.Get("resource") != source.URL || query.Get("code_challenge_method") != "S256" {
			t.Fatal(query)
		}
		finish(t, m, query.Get("state"), id)
		_, err := m.Finish(context.Background(), api.OAuthCallback{State: query.Get("state"), Code: id})
		if !errors.Is(err, ErrInvalidState) {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"user-a", "user-b"} {
		value, err := m.Token(context.Background(), id)
		if err != nil || value != id {
			t.Fatalf("%s %s %v", id, value, err)
		}
		status, err := m.Status(context.Background(), id)
		if err != nil || status != "authorized" {
			t.Fatal(status, err)
		}
	}
}

func TestStateExpiryDenialAndRevoke(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected exchange") }))
	defer server.Close()
	m := New(newStore(), server.Client(), allowURL)
	source := sourceFor(server.URL)
	query := begin(t, m, "expired", source)
	now := m.now()
	m.now = func() time.Time { return now.Add(11 * time.Minute) }
	_, err := m.Finish(context.Background(), api.OAuthCallback{State: query.Get("state"), Code: "code"})
	if !errors.Is(err, ErrInvalidState) {
		t.Fatal(err)
	}
	query = begin(t, m, "denied", source)
	_, err = m.Finish(context.Background(), api.OAuthCallback{State: query.Get("state"), Error: "access_denied"})
	if !errors.Is(err, ErrAuthorizationRequired) {
		t.Fatal(err)
	}
	query = begin(t, m, "revoked", source)
	if err = m.Revoke(context.Background(), "revoked"); err != nil {
		t.Fatal(err)
	}
	_, err = m.Finish(context.Background(), api.OAuthCallback{State: query.Get("state"), Code: "code"})
	if !errors.Is(err, ErrRevoked) {
		t.Fatal(err)
	}
	status, err := m.Status(context.Background(), "revoked")
	if err != nil || status != "revoked" {
		t.Fatal(status, err)
	}
	_, err = m.Token(context.Background(), "revoked")
	if !errors.Is(err, ErrRevoked) {
		t.Fatal(err)
	}
}

func seedExpired(t *testing.T, m *Manager, id, endpoint string) {
	t.Helper()
	value := grant{Status: "authorized", Client: clientConfig{ClientID: "client", TokenURL: endpoint, AuthMethod: "none"}, AccessToken: "old", RefreshToken: "refresh", ExpiresAt: m.now().Add(-time.Minute)}
	if err := m.write(context.Background(), tokenKey(id), value, 0); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshAcrossManagers(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("refresh_token") != "refresh" {
			t.Error("refresh missing")
		}
		_, _ = fmt.Fprint(w, `{"access_token":"new","token_type":"bearer","expires_in":3600}`)
	}))
	defer server.Close()
	store := newStore()
	first := New(store, server.Client(), allowURL)
	second := New(store, server.Client(), allowURL)
	seedExpired(t, first, "one", server.URL)
	var group sync.WaitGroup
	for _, m := range []*Manager{first, second, first, second} {
		group.Add(1)
		go func(m *Manager) {
			defer group.Done()
			token, err := m.Token(context.Background(), "one")
			if err != nil || token != "new" {
				t.Error(token, err)
			}
		}(m)
	}
	group.Wait()
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
	value, _, err := first.readGrant(context.Background(), "one")
	if err != nil || value.RefreshToken != "refresh" {
		t.Fatal(value, err)
	}
}

func TestRevokeDuringRefresh(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = fmt.Fprint(w, `{"access_token":"new","token_type":"Bearer","expires_in":3600}`)
	}))
	defer server.Close()
	m := New(newStore(), server.Client(), allowURL)
	seedExpired(t, m, "one", server.URL)
	result := make(chan error, 1)
	go func() { _, err := m.Token(context.Background(), "one"); result <- err }()
	<-entered
	if err := m.Revoke(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; !errors.Is(err, ErrRevoked) {
		t.Fatal(err)
	}
	status, err := m.Status(context.Background(), "one")
	if err != nil || status != "revoked" {
		t.Fatal(status, err)
	}
}

func TestInvalidGrantAndServerFailure(t *testing.T) {
	for _, reply := range []string{`{"error":"invalid_grant"}`, `{"error":"temporarily_unavailable"}`} {
		t.Run(reply, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(400); _, _ = fmt.Fprint(w, reply) }))
			defer server.Close()
			m := New(newStore(), server.Client(), allowURL)
			seedExpired(t, m, "one", server.URL)
			_, err := m.Token(context.Background(), "one")
			if err == nil {
				t.Fatal("expected error")
			}
			status, statusErr := m.Status(context.Background(), "one")
			if statusErr != nil {
				t.Fatal(statusErr)
			}
			if reply == `{"error":"invalid_grant"}` {
				if !errors.Is(err, ErrAuthorizationRequired) || status != "authorization_required" {
					t.Fatal(status, err)
				}
			} else if errors.Is(err, ErrAuthorizationRequired) || status != "authorized" {
				t.Fatal(status, err)
			}
		})
	}
}

func TestInputAndStorageFailures(t *testing.T) {
	store := newStore()
	m := New(store, nil, allowURL)
	source := sourceFor("https://upstream.example")
	for _, target := range []string{"//evil.example", "https://evil.example", "/\\evil", "/bad\n"} {
		if _, err := m.Begin(context.Background(), "id", source, "https://fusion.example/cb", target); err == nil {
			t.Fatal(target)
		}
	}
	if _, err := m.Begin(context.Background(), "id", source, "http://evil.example/cb", "/"); err == nil {
		t.Fatal("insecure callback")
	}
	status, err := m.Status(context.Background(), "missing")
	if err != nil || status != "authorization_required" {
		t.Fatal(status, err)
	}
	_, err = m.Token(context.Background(), "missing")
	if !errors.Is(err, ErrAuthorizationRequired) {
		t.Fatal(err)
	}
	store.failure = errors.New("storage down")
	if _, err = m.Status(context.Background(), "id"); err == nil {
		t.Fatal("storage failure hidden")
	}
	if _, err = m.Token(context.Background(), "id"); err == nil {
		t.Fatal("storage failure hidden")
	}
	if err = m.Revoke(context.Background(), "id"); err == nil {
		t.Fatal("storage failure hidden")
	}
}
