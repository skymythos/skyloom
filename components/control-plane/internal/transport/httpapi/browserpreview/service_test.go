package browserpreview

import (
	"context"
	"encoding/json"
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func principal() iam.Principal {
	return iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}
}

type fixture struct {
	replayed   atomic.Bool
	session    atomic.Value
	s          *Service
	status     atomic.Int32
	active     atomic.Bool
	revoked    atomic.Bool
	generation atomic.Uint64
	seen       chan *http.Request
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{seen: make(chan *http.Request, 20)}
	f.session.Store("session-one")
	f.status.Store(200)
	f.active.Store(true)
	f.generation.Store(7)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Forwarded-User") != "owner" || r.Header.Get("X-Fusion-Runtime-Generation") == "" {
			t.Error("credential boundary")
		}
		if strings.Contains(r.URL.Path, "/view/") {
			f.seen <- r.Clone(context.WithoutCancel(r.Context()))
			if r.Header.Get("Origin") != "" {
				t.Error("origin leaked")
			}
			if r.Header.Get("Upgrade") != "" {
				c, e := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, Subprotocols: []string{"binary"}})
				if e != nil {
					return
				}
				defer func() { _ = c.CloseNow() }()
				echoWebSocket(r.Context(), c)
				return
			}
			w.Header().Set("Set-Cookie", "secret=yes")
			_, _ = w.Write([]byte("view"))
			return
		}
		if r.URL.Path == runtimePrefix+"control" {
			var cmd runnerv1.BrowserPreviewCommand
			if json.NewDecoder(r.Body).Decode(&cmd) != nil {
				t.Error("command lost")
			}
			if cmd.Action == "stop" && !f.replayed.Load() {
				f.active.Store(false)
			}
		}
		w.WriteHeader(int(f.status.Load()))
		state, session := "stopped", ""
		if f.active.Load() {
			state, session = "running", f.session.Load().(string)
		}
		_ = json.NewEncoder(w).Encode(runnerv1.BrowserPreviewStatus{State: state, SessionID: session, Revision: 2})
	}))
	t.Cleanup(upstream.Close)
	s, e := New(Config{ResolveRuntime: func(_ context.Context, p iam.Principal, id string) (Runtime, error) {
		if p.SubjectID != "owner" || id != "environment" || f.revoked.Load() {
			return Runtime{}, errors.New("forbidden")
		}
		return Runtime{BaseURL: upstream.URL, Generation: f.generation.Load()}, nil
	}, AuthorizeFile: func(_ context.Context, p iam.Principal, w, c string) error {
		if w != "workspace" || c != "conversation" {
			return errors.New("forbidden")
		}
		return nil
	}, RevalidateRequest: func(context.Context, *http.Request) (iam.Principal, bool) { return principal(), !f.revoked.Load() }})
	if e != nil {
		t.Fatal(e)
	}
	f.s = s
	s.revalidateInterval = 10 * time.Millisecond
	t.Cleanup(s.Close)
	return f
}
func request(f *fixture, method, suffix, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://console.test"+Prefix+"environment/"+suffix, strings.NewReader(body))
	r.Header.Set("Origin", "http://console.test")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "secret=value")
	r.Header.Set("Authorization", "Bearer browser-secret")
	r = r.WithContext(iam.WithPrincipal(r.Context(), principal()))
	w := httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	return w
}
func TestStatusControlAndFixedView(t *testing.T) {
	f := newFixture(t)
	w := request(f, "GET", "status", "")
	if w.Code != 200 || (!strings.Contains(w.Body.String(), "/view/7/session-one/vnc.html") || !strings.Contains(w.Body.String(), `"generation":7`)) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	w = request(f, "GET", "view/7/session-one/core/rfb.js", "")
	if w.Code != 200 || w.Body.String() != "view" || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if r := <-f.seen; r.URL.Path != runtimePrefix+"view/session-one/core/rfb.js" {
		t.Fatal(r.URL.Path)
	}
	w = request(f, "POST", "control", `{"action":"stop","operationId":"stop-one","expectedRevision":2,"generation":7}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), "viewUrl") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if request(f, "GET", "view/7/session-one/vnc.html", "").Code != 410 {
		t.Fatal("closed view accepted")
	}
}
func TestRejectInvalidAndForeignRequests(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		suffix, body string
		want         int
	}{
		{"control", `{"action":"start","operationId":"start-one","expectedRevision":2,"generation":7,"target":"http://evil"}`, 400},
		{"control", `{"action":"file","operationId":"file-one","expectedRevision":2,"generation":7,"workspaceId":"other","conversationId":"conversation","scope":"project","path":"index.html"}`, 403},
		{"control", `{"action":"file","operationId":"file-one","expectedRevision":2,"generation":7,"workspaceId":"workspace","conversationId":"other","scope":"project","path":"index.html"}`, 403},
		{"view/6/session-one/vnc.html", "", 409}, {"view/7/unknown/vnc.html", "", 410}, {"view/7/session-one/../status", "", 400}, {"view/7/session-one/%2e%2e/status", "", 400},
	} {
		method := "GET"
		if tc.suffix == "control" {
			method = "POST"
		}
		w := request(f, method, tc.suffix, tc.body)
		if w.Code != tc.want {
			t.Errorf("%s got %d %s", tc.suffix, w.Code, w.Body.String())
		}
	}
	for _, origin := range []string{"http://evil.test", "http://console.test/path", ""} {
		r := httptest.NewRequest("POST", "http://console.test"+Prefix+"environment/control", strings.NewReader(`{}`))
		r.Header.Set("Origin", origin)
		r = r.WithContext(iam.WithPrincipal(r.Context(), principal()))
		w := httptest.NewRecorder()
		f.s.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("origin %s accepted: %d", origin, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "http://console.test"+Prefix+"environment/status", nil)
	w := httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "other"}))
	w = httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
}
func TestOldRuntimeAndConflict(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct{ upstream, want int }{{404, 503}, {409, 409}, {500, 502}, {403, 403}, {400, 400}} {
		f.status.Store(int32(tc.upstream))
		w := request(f, "GET", "status", "")
		if w.Code != tc.want {
			t.Fatalf("%d got %d", tc.upstream, w.Code)
		}
	}
}
func TestConfiguredPublicOriginProtectsTLSOffloadedControls(t *testing.T) {
	for _, tc := range []struct {
		name, origin, configured string
		unavailable              bool
		want                     int
	}{
		{"public HTTPS through internal HTTP", "https://console.example.test", "https://console.example.test", false, http.StatusOK},
		{"internal Host is not public origin", "http://internal-console:8080", "https://console.example.test", false, http.StatusForbidden},
		{"origin configuration unavailable", "https://console.example.test", "", true, http.StatusForbidden},
		{"origin configuration contains path", "https://console.example.test", "https://console.example.test/untrusted", false, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.s.config.ResolveConsoleOrigin = func(context.Context) (string, error) {
				if tc.unavailable {
					return "", errors.New("configuration unavailable")
				}
				return tc.configured, nil
			}
			r := httptest.NewRequest(http.MethodPost, "http://internal-console:8080"+Prefix+"environment/control", strings.NewReader(`{"action":"start","operationId":"tls-start","expectedRevision":2,"generation":7}`))
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Content-Type", "application/json")
			r = r.WithContext(iam.WithPrincipal(r.Context(), principal()))
			w := httptest.NewRecorder()
			f.s.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("TLS-offloaded request: got %d want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}
func TestWebSocketRevocation(t *testing.T) {
	for _, reason := range []string{"stop", "logout", "generation", "close"} {
		t.Run(reason, func(t *testing.T) {
			f := newFixture(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				f.s.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), principal())))
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			c, res, err := websocket.Dial(ctx, server.URL+Prefix+"environment/view/7/session-one/websockify", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {server.URL}, "Cookie": {"secret=value"}, "Authorization": {"Bearer browser"}}, Subprotocols: []string{"binary"}})
			if err != nil {
				t.Fatal(err)
			}
			if res != nil && res.Body != nil {
				_ = res.Body.Close()
			}
			defer func() { _ = c.CloseNow() }()
			if err = c.Write(ctx, websocket.MessageBinary, []byte("frame")); err != nil {
				t.Fatal(err)
			}
			if _, data, e := c.Read(ctx); e != nil || string(data) != "frame" {
				t.Fatalf("echo %s %v", data, e)
			}
			switch reason {
			case "stop":
				if request(f, "POST", "control", `{"action":"stop","operationId":"stop-one","expectedRevision":2,"generation":7}`).Code != 200 {
					t.Fatal("stop failed")
				}
			case "logout":
				f.revoked.Store(true)
			case "generation":
				f.generation.Store(8)
			case "close":
				f.s.Close()
			}
			if _, _, err = c.Read(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("connection survived %s: %v", reason, err)
			}
		})
	}
}

func echoWebSocket(ctx context.Context, c *websocket.Conn) {
	for {
		kind, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		if c.Write(ctx, kind, data) != nil {
			return
		}
	}
}

func TestReplayedStopPreservesNewSession(t *testing.T) {
	f := newFixture(t)
	f.session.Store("new-session")
	f.replayed.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.s.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), principal())))
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, res, err := websocket.Dial(ctx, server.URL+Prefix+"environment/view/7/new-session/websockify", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {server.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	if res != nil && res.Body != nil {
		_ = res.Body.Close()
	}
	defer func() { _ = c.CloseNow() }()
	if request(f, "POST", "control", `{"action":"stop","operationId":"old-stop","expectedRevision":2,"generation":7,"sessionId":"session-one"}`).Code != 200 {
		t.Fatal("replayed stop failed")
	}
	if err = c.Write(ctx, websocket.MessageBinary, []byte("new-frame")); err != nil {
		t.Fatal(err)
	}
	if _, data, e := c.Read(ctx); e != nil || string(data) != "new-frame" {
		t.Fatalf("new session interrupted %s %v", data, e)
	}
}
func TestControlRejectsStaleGenerationAndStartBinding(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"action":"start","operationId":"start","expectedRevision":2,"generation":6}`, 409},
		{`{"action":"start","operationId":"start","expectedRevision":2}`, 400},
		{`{"action":"start","operationId":"start","expectedRevision":2,"generation":7,"workspaceId":"workspace","conversationId":"foreign"}`, 403},
		{`{"action":"start","operationId":"start","expectedRevision":2,"generation":7,"workspaceId":"workspace","conversationId":"conversation"}`, 200},
	} {
		if w := request(f, "POST", "control", tc.body); w.Code != tc.want {
			t.Fatalf("got %d want %d %s", w.Code, tc.want, w.Body.String())
		}
	}
}
