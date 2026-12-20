package sandboxsubscription

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type qwenFixture struct {
	sync.Mutex
	stage, plan, model, link string
	starts                   int
	loggedIn                 bool
	expired                  bool
	remoteRevokeFailed       bool
}

func (f *qwenFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	if r.Header.Get("Authorization") != "Bearer fixture-daemon" {
		http.Error(w, "no bearer", http.StatusUnauthorized)
		return
	}
	var data any
	switch r.Method + " " + r.URL.Path {
	case "POST /auth/subscription/flows":
		f.starts++
		f.stage = "waiting"
		data = qwenFlow{ID: "flow-id", Status: "waiting"}
	case "GET /auth/subscription/flows/flow-id":
		if f.stage == "" {
			http.NotFound(w, r)
			return
		}
		data = qwenFlow{ID: "flow-id", Status: f.stage, AuthorizationURL: f.link}
	case "GET /auth/subscription":
		data = map[string]any{"enabled": true, "signedIn": f.loggedIn}
	case "POST /auth/subscription/userinfo":
		if f.expired {
			w.WriteHeader(502)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "invalid_grant", "errorStage": "refresh"})
			return
		}
		data = map[string]string{"sub": "private-owner", "member_type": f.plan}
	case "POST /auth/subscription/model":
		data = map[string]string{"modelId": f.model}
	case "POST /auth/subscription/revoke":
		f.loggedIn = false
		f.stage = ""
		f.expired = false
		if f.remoteRevokeFailed {
			f.remoteRevokeFailed = false
			w.WriteHeader(502)
			return
		}
		w.WriteHeader(204)
		return
	default:
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(data)
}

func fixtureQwen(t *testing.T, root string, server *httptest.Server) *Qwen {
	t.Helper()
	q := NewQwen(t.Context(), root)
	q.available = func() bool { return true }
	q.launch = func(_ context.Context, _ string) (*qwenDaemon, error) {
		address := server.Listener.Addr().String()
		client := server.Client()
		client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", address)
		}}
		_, portText, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			return nil, err
		}
		return &qwenDaemon{client: client, port: port, bearer: "fixture-daemon"}, nil
	}
	t.Cleanup(q.Close)
	return q
}

func TestQwenSubscriptionLifecycle(t *testing.T) {
	f := &qwenFixture{plan: "Plus", model: "qwen-eligible", link: "https://chat.qwen.ai/authorize?user_code=A-123&client=cli&entry=qwen_code&paywallScene=cli"}
	server := httptest.NewServer(f)
	defer server.Close()
	root := t.TempDir()
	q := fixtureQwen(t, root, server)
	ctx := t.Context()
	if s, e := q.Status(ctx, "owner"); e != nil || s.State != "signed_out" {
		t.Fatalf("initial: %#v %v", s, e)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			s, e := q.Start(ctx, "owner")
			if e != nil || s.State != "pending" || s.UserCode != "A-123" {
				t.Errorf("start: %#v %v", s, e)
			}
		})
	}
	wg.Wait()
	f.Lock()
	starts := f.starts
	f.stage = "ready"
	f.loggedIn = true
	f.Unlock()
	if starts != 1 {
		t.Fatalf("%d login flows", starts)
	}
	s, e := q.Status(ctx, "owner")
	if e != nil || s.State != "connected" || s.Validate() != nil || len(s.Models) != 1 {
		t.Fatalf("connected: %#v %v", s, e)
	}
	env, e := q.Environment(ctx, "owner", s.Revision, "qwen-eligible")
	if e != nil || len(env) != 1 || !strings.HasPrefix(env[0], "QWEN_HOME="+root) {
		t.Fatalf("bad profile: %v %v", env, e)
	}
	if _, e = q.Environment(ctx, "another", s.Revision, "qwen-eligible"); e == nil {
		t.Fatal("cross-owner access")
	}
	if _, e = q.Environment(ctx, "owner", s.Revision, "not-authorized"); e == nil {
		t.Fatal("unknown model")
	}
	q.Close()
	q = fixtureQwen(t, root, server)
	if restored, e := q.Status(ctx, "owner"); e != nil || restored.Revision != s.Revision {
		t.Fatalf("restart: %#v %v", restored, e)
	}
	if out, e := q.Logout(ctx, "owner"); e != nil || out.State != "signed_out" {
		t.Fatalf("logout: %#v %v", out, e)
	}
	if _, e = q.Environment(ctx, "owner", s.Revision, "qwen-eligible"); e == nil {
		t.Fatal("revoked profile")
	}
	if _, e = q.Start(ctx, "owner"); e != nil {
		t.Fatal(e)
	}
	f.Lock()
	f.stage = "ready"
	f.loggedIn = true
	f.Unlock()
	next, e := q.Status(ctx, "owner")
	if e != nil || next.State != "connected" || next.Revision == s.Revision {
		t.Fatalf("reconnected: %#v %v", next, e)
	}
	f.Lock()
	f.plan = "Free"
	f.Unlock()
	if denied, e := q.Status(ctx, "owner"); e != nil || denied.State != "failed" || len(denied.Models) != 0 {
		t.Fatalf("unsubscribed user: %#v %v", denied, e)
	}
}

func TestQwenSubscriptionUntrustedOutput(t *testing.T) {
	f := &qwenFixture{link: "https://attacker.invalid/authorize?user_code=1"}
	server := httptest.NewServer(f)
	defer server.Close()
	q := fixtureQwen(t, t.TempDir(), server)
	if s, e := q.Start(t.Context(), "owner"); e == nil || s.AuthorizationURL != "" {
		t.Fatalf("unsafe link: %#v %v", s, e)
	}
	if err := decodeQwenJSON(strings.NewReader(strings.Repeat(" ", (32<<10)+1)), &struct{}{}); err == nil {
		t.Fatal("oversized daemon response")
	}
}

func TestQwenOfficialDaemonSignedOut(t *testing.T) {
	binary := os.Getenv("FUSION_TEST_QWEN_SUBSCRIPTION_CLI")
	if binary != "/usr/local/bin/qwen" {
		t.Skip("requires official pinned Qwen Code installation")
	}
	d, err := startQwenDaemon(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if err = d.waitReady(t.Context()); err != nil {
		t.Fatal(err)
	}
	var cap struct{ Enabled, SignedIn bool }
	if err = d.request(t.Context(), "GET", "/auth/subscription", &cap); err != nil || !cap.Enabled || cap.SignedIn {
		t.Fatalf("fresh official profile: %+v %v", cap, err)
	}
}

func TestQwenMissingBinary(t *testing.T) {
	q := NewQwen(t.Context(), t.TempDir())
	defer q.Close()
	q.available = func() bool { return false }
	if s, e := q.Status(t.Context(), "owner"); e != nil || s.State != "unavailable" {
		t.Fatalf("missing CLI: %#v %v", s, e)
	}
}

func TestQwenExpiredLoginCanRecover(t *testing.T) {
	f := &qwenFixture{plan: "pro", model: "qwen-eligible", link: "https://chat.qwen.ai/authorize?user_code=A-123&client=cli&entry=qwen_code&paywallScene=cli"}
	server := httptest.NewServer(f)
	defer server.Close()
	q := fixtureQwen(t, t.TempDir(), server)
	ctx := t.Context()
	if _, err := q.Start(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	f.Lock()
	f.stage = "ready"
	f.loggedIn = true
	f.expired = true
	f.Unlock()
	if s, err := q.Status(ctx, "owner"); err != nil || s.State != "signed_out" {
		t.Fatalf("expired: %#v %v", s, err)
	}
	if s, err := q.Start(ctx, "owner"); err != nil || s.State != "pending" {
		t.Fatalf("recover: %#v %v", s, err)
	}
	f.Lock()
	f.remoteRevokeFailed = true
	f.Unlock()
	if s, err := q.Logout(ctx, "owner"); err == nil || s.State == "connected" {
		t.Fatalf("remote revoke: %#v %v", s, err)
	}
	if s, err := q.Start(ctx, "owner"); err != nil || s.State != "pending" {
		t.Fatalf("recover failed revoke: %#v %v", s, err)
	}
}

func TestQwenHTTPClientPinsLoopbackAndRejectsRedirect(t *testing.T) {
	var gotHost string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		http.Redirect(w, r, "http://example.invalid/", http.StatusFound)
	}))
	defer server.Close()
	_, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	client := qwenHTTPClient(port)
	defer client.CloseIdleConnections()
	d := &qwenDaemon{client: client, port: port, bearer: "fixture-daemon"}
	if err := d.request(t.Context(), http.MethodGet, "/auth/subscription", nil); !isQwenHTTPStatus(err, http.StatusFound) {
		t.Fatalf("redirect must not be followed: %v", err)
	}
	if gotHost != net.JoinHostPort("127.0.0.1", portText) {
		t.Fatalf("unexpected Host: %q", gotHost)
	}
}

func TestQwenDaemonStartupHonorsRequestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan struct{})
	if _, err := waitQwenDaemon(ctx, t.TempDir(), os.Getpid(), done); err == nil {
		t.Fatal("cancelled startup must return an error")
	}
}

func TestQwenTerminalCommandUsesAccountOrFallbackIsolatedProfile(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "qwen")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := &qwenFixture{plan: "Plus", model: "qwen-eligible", link: "https://chat.qwen.ai/authorize?user_code=A-123&client=cli&entry=qwen_code&paywallScene=cli"}
	server := httptest.NewServer(f)
	defer server.Close()
	root := t.TempDir()
	q := fixtureQwen(t, root, server)
	q.binary = binary

	cmd, err := q.Terminal("owner").Command()
	if err != nil || !cmd.IsolatedEnvironment || cmd.Path != binary || cmd.Dir != "/workspace" {
		t.Fatalf("signed-out terminal command = %#v, %v", cmd, err)
	}
	if cmd.Env[0] != "HOME="+root+"/qwen-code/home" || cmd.Env[1] != "QWEN_HOME="+root+"/qwen-code/config" {
		t.Fatalf("unexpected fallback terminal env = %v", cmd.Env)
	}
	if _, err := q.Start(t.Context(), "owner"); err != nil {
		t.Fatal(err)
	}
	cmd, err = q.Terminal("owner").Command()
	if err != nil || !strings.HasPrefix(cmd.Env[1], "QWEN_HOME="+root+"/qwen-subscriptions/") || !strings.HasSuffix(cmd.Env[1], "/qwen") {
		t.Fatalf("connected terminal env = %v, %v", cmd.Env, err)
	}
}
