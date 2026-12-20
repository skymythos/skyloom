package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSSEMessagesRequireMatchingBindingAndLease(t *testing.T) {
	s, _, calls := fixture(t)
	var clock atomic.Int64
	clock.Store(time.Now().Unix())
	s.config.Now = func() time.Time { return time.Unix(clock.Load(), 0) }
	alice, err := s.Prepare(t.Context(), binding())
	if err != nil {
		t.Fatal(err)
	}
	q := binding()
	q.OwnerUserID = "bob"
	bob, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	session, wire := connectSSE(t, alice)
	endpoint := wire.messageURL(t)
	requestSSE(t, http.MethodPost, endpoint.String(), bob.Headers["Authorization"], "application/json", `{}`, "", http.StatusForbidden)
	endpoint.Path = strings.Replace(endpoint.Path, alice.ConnectionID, bob.ConnectionID, 1)
	requestSSE(t, http.MethodPost, endpoint.String(), bob.Headers["Authorization"], "application/json", `{}`, "", http.StatusNotFound)
	endpoint = wire.messageURL(t)
	requestSSE(t, http.MethodPost, endpoint.String(), alice.Headers["Authorization"], "text/plain", `{}`, "", http.StatusUnsupportedMediaType)
	requestSSE(t, http.MethodPost, endpoint.String(), alice.Headers["Authorization"], "application/json", strings.Repeat("x", (2<<20)+1), "", http.StatusBadRequest)
	requestSSE(t, http.MethodPost, endpoint.String(), alice.Headers["Authorization"], "application/json", `{}`, "https://attacker.test", http.StatusForbidden)
	requestSSE(t, http.MethodGet, endpoint.String(), alice.Headers["Authorization"], "", "", "", http.StatusMethodNotAllowed)
	endpoint.RawQuery = "sessionid=unknown"
	requestSSE(t, http.MethodPost, endpoint.String(), alice.Headers["Authorization"], "application/json", `{}`, "", http.StatusNotFound)
	clock.Add(int64((25 * time.Hour).Seconds()))
	if _, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}}); err == nil || calls.Load() != 0 {
		t.Fatal("expired lease reached upstream", err)
	}
}

func TestSSEEntryRejectsInvalidRequests(t *testing.T) {
	s, _, _ := fixture(t)
	p, err := s.Prepare(t.Context(), binding())
	if err != nil {
		t.Fatal(err)
	}
	endpoint := strings.Replace(p.URL, "/mcp/", "/sse/", 1)
	requestSSE(t, http.MethodGet, endpoint, "", "", "", "", http.StatusForbidden)
	requestSSE(t, http.MethodPost, endpoint, p.Headers["Authorization"], "application/json", `{}`, "", http.StatusMethodNotAllowed)
	requestSSE(t, http.MethodGet, endpoint, p.Headers["Authorization"], "", "", "https://attacker.test", http.StatusForbidden)
	setSSEPolicy(t, s, p.ConnectionID, nil, false)
	requestSSE(t, http.MethodGet, endpoint, p.Headers["Authorization"], "", "", "", http.StatusForbidden)
}

func requestSSE(t *testing.T, method, endpoint, authorization, contentType, body, origin string, status int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", authorization)
	r.Header.Set("Content-Type", contentType)
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != status {
		raw, _ := io.ReadAll(response.Body)
		t.Fatalf("SSE status=%d want=%d: %s", response.StatusCode, status, raw)
	}
}

func TestSSERegistryBoundAndLifecycle(t *testing.T) {
	s, _, _ := fixture(t)
	p, err := s.Prepare(t.Context(), binding())
	if err != nil {
		t.Fatal(err)
	}
	g := newSSEGateway(s)
	for i := range maxSSESessions {
		if !g.reserve(string(rune(i)), sseBinding{}) {
			t.Fatal("session budget rejected early")
		}
	}
	mux := http.NewServeMux()
	done := make(chan struct{}, 2)
	mux.HandleFunc("/sse/{id}", func(w http.ResponseWriter, r *http.Request) { g.open(w, r); done <- struct{}{} })
	server := httptest.NewServer(mux)
	defer server.Close()
	endpoint := server.URL + "/sse/" + p.ConnectionID
	requestSSE(t, http.MethodGet, endpoint, p.Headers["Authorization"], "", "", "", http.StatusServiceUnavailable)
	<-done
	g.sessions = map[string]sseBinding{}
	g.lifetime = -time.Second
	response := openSSEStream(t, endpoint, p.Headers["Authorization"])
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("expired SSE session did not exit")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.sessions) != 0 {
		t.Fatal("expired session retained its route")
	}
}

func openSSEStream(t *testing.T, endpoint, authorization string) *http.Response {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	r.Header.Set("Authorization", authorization)
	r.Header.Set("Accept", "text/event-stream")
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestSSEDisconnectRemovesMessageRoute(t *testing.T) {
	s, _, _ := fixture(t)
	p, err := s.Prepare(t.Context(), binding())
	if err != nil {
		t.Fatal(err)
	}
	g := newSSEGateway(s)
	done := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/sse/{id}", func(w http.ResponseWriter, r *http.Request) { g.open(w, r); close(done) })
	mux.HandleFunc("/sse/{id}/{session}", g.message)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	p.URL = server.URL + "/mcp/" + p.ConnectionID
	session, wire := connectSSE(t, p)
	endpoint := wire.messageURL(t)
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("disconnected SSE session did not exit")
	}
	requestSSE(t, http.MethodPost, endpoint.String(), p.Headers["Authorization"], "application/json", `{}`, "", http.StatusNotFound)
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.sessions) != 0 {
		t.Fatal("disconnected session retained its route")
	}
}
