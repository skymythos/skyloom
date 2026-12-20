package clibroker

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func fixtureConnection() agentbotv1.LarkCLIConnection {
	return agentbotv1.LarkCLIConnection{ID: "conn-a", Provider: "lark", AppID: "app-a", ExternalSubject: "ou_a", ExternalTenantID: "tenant-a", GrantedScopes: []string{"docx:document:readonly"}}
}

func TestLeaseBindsConnectionAndClosesAcrossTurns(t *testing.T) {
	var registry *Registry
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { registry.ServeHTTP(w, r) }))
	defer server.Close()
	registry, _ = New(server.URL)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	connections, closeLease, err := registry.Open(ctx, []agentbotv1.LarkCLIConnection{fixtureConnection()}, func(ctx context.Context, id string, w http.ResponseWriter, r *http.Request) {
		if id != "conn-a" || r.URL.Path != "/open-apis/docs/test" || r.URL.Query().Get("page") != "2" {
			t.Errorf("incorrect binding %s %s", id, r.URL)
		}
		_, _ = io.WriteString(w, "bound")
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(token string, want int) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, connections[0].URL+"/open-apis/docs/test?page=2", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != want {
			t.Fatalf("status %d want %d", resp.StatusCode, want)
		}
	}
	check("wrong-token", 401)
	check(connections[0].Token, 200)
	closeLease()
	closeLease()
	check(connections[0].Token, 401)
	next, closeNext, err := registry.Open(ctx, []agentbotv1.LarkCLIConnection{fixtureConnection()}, func(context.Context, string, http.ResponseWriter, *http.Request) {})
	if err != nil {
		t.Fatal(err)
	}
	defer closeNext()
	if next[0].URL == connections[0].URL || next[0].Token == connections[0].Token {
		t.Fatal("turn reused lease")
	}
	cancel()
	req := httptest.NewRequest("GET", next[0].URL+"/open-apis/docs/test", nil)
	req.Header.Set("Authorization", "Bearer "+next[0].Token)
	w := httptest.NewRecorder()
	registry.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatalf("cancelled lease status %d", w.Code)
	}
}

func TestCloseCancelsInFlightProxyRequest(t *testing.T) {
	r, _ := New("http://control-plane.test")
	started := make(chan struct{})
	done := make(chan struct{})
	connections, closeLease, err := r.Open(t.Context(), []agentbotv1.LarkCLIConnection{fixtureConnection()}, func(ctx context.Context, _ string, w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-ctx.Done()
		close(done)
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", connections[0].URL+"/open-apis/im/v1/messages", nil)
	request.Header.Set("Authorization", "Bearer "+connections[0].Token)
	go r.ServeHTTP(httptest.NewRecorder(), request)
	<-started
	closeLease()
	<-done
}

func TestInvalidConfigAndLeaseCannotRegister(t *testing.T) {
	for _, value := range []string{"ftp://host", "http://user:pass@host", "https://host?q=x", "https://host#fragment", ":"} {
		if _, err := New(value); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
	r, _ := New("https://control-plane.test")
	c := fixtureConnection()
	c.URL = "https://injected.test"
	if _, _, err := r.Open(t.Context(), []agentbotv1.LarkCLIConnection{c}, func(context.Context, string, http.ResponseWriter, *http.Request) {}); err == nil {
		t.Fatal("accepted supplied endpoint")
	}
	for _, path := range []string{"/", "/internal/v1/agent-cli/", "/internal/v1/agent-cli/missing", "/internal/v1/agent-cli/missing/open-apis/test"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 && w.Code != 401 {
			t.Errorf("path=%s status=%d", path, w.Code)
		}
	}
	if len(r.leases) != 0 {
		t.Fatal("invalid request allocated lease")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := r.Open(ctx, nil, nil); err == nil {
		t.Fatal("cancelled registration accepted")
	}
	if _, _, err := r.Open(t.Context(), []agentbotv1.LarkCLIConnection{fixtureConnection(), fixtureConnection()}, func(context.Context, string, http.ResponseWriter, *http.Request) {}); err == nil {
		t.Fatal("duplicate connection accepted")
	}
	if _, _, ok := requestPath(strings.Repeat("x", 100)); ok {
		t.Fatal("foreign path accepted")
	}
}
