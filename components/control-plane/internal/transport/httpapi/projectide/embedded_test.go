package projectide

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	access "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/projectide"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/coder/websocket"
)

func embeddedService(t *testing.T, h http.HandlerFunc) *Service {
	t.Helper()
	runtime := httptest.NewServer(h)
	t.Cleanup(runtime.Close)
	s, err := New(Config{ConsoleOrigin: "https://console.example.com", RevalidateRequest: func(context.Context, *http.Request) (iam.Principal, bool) { return owner(), true }, ResolveRuntime: func(context.Context, iam.Principal) (Runtime, error) {
		return Runtime{BaseURL: runtime.URL, Generation: 7}, nil
	}, Authorize: func(_ context.Context, p iam.Principal, w, c string) error {
		if p.SubjectID != "u1" || w != "w1" || (c != "c1" && c != "c2") {
			return errors.New("denied")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
func embeddedAPI(s *Service, method, suffix, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://console.example.com"+publicPath(scope{"w1", "c1"})+suffix, strings.NewReader(body))
	r.Header.Set("Origin", "https://console.example.com")
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(iam.WithPrincipal(r.Context(), owner()))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func issueEmbedded(t *testing.T, s *Service, port int, mode runnerv1.ProjectPreviewPathMode) access.View {
	t.Helper()
	body, _ := json.Marshal(runnerv1.ProjectPreviewRegistration{Port: port, PathMode: mode})
	w := embeddedAPI(s, "POST", "previews", string(body))
	if w.Code != 200 {
		t.Fatalf("registration: %d %s", w.Code, w.Body.String())
	}
	return data[access.View](t, w)
}
func embeddedRequest(s *Service, target string, p iam.Principal, headers http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "https://console.example.com"+target, nil)
	r.Header = headers
	if r.Header == nil {
		r.Header = make(http.Header)
	}
	if p.SubjectID != "" {
		r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	}
	w := httptest.NewRecorder()
	s.EmbeddedHandler().ServeHTTP(w, r)
	return w
}
func TestEmbeddedHTTPBoundaryAndCapability(t *testing.T) {
	var registration runnerv1.ProjectPreviewRegistration
	var requestURI string
	s := embeddedService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/status") {
			w.Write([]byte(`{"capabilities":["projectPreviewPathV1"]}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/previews") {
			if err := json.NewDecoder(r.Body).Decode(&registration); err != nil {
				t.Error(err)
			}
			w.Write([]byte(`{}`))
			return
		}
		requestURI = r.RequestURI
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Fusion-Forged") != "" || r.Header.Get("Origin") != "" {
			t.Error("credentials leaked")
		}
		if r.Header.Get("X-Forwarded-User") != "u1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
			t.Error("runtime identity missing")
		}
		w.Header().Set("Set-Cookie", "stolen=yes")
		w.Header().Set("Service-Worker-Allowed", "/")
		w.Header().Set("Content-Type", "text/javascript")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Write([]byte("export default 1"))
	})
	view := issueEmbedded(t, s, 5173, runnerv1.ProjectPreviewPreserveBase)
	if view.Mode != PreviewModeEmbedded || view.URL != embeddedBase(scope{"w1", "c1"}, 5173) || registration.BasePath != view.URL || registration.PathMode != runnerv1.ProjectPreviewPreserveBase {
		t.Fatalf("contract %v %+v", view, registration)
	}
	h := http.Header{"Cookie": {"session=secret"}, "Authorization": {"Bearer secret"}, "X-Fusion-Forged": {"forged"}, "Origin": {"https://console.example.com"}}
	w := embeddedRequest(s, view.URL+"%E4%B8%AD%20%E6%96%87.js?x=%2F&x=1", owner(), h)
	if w.Code != 200 || requestURI != internalPath(scope{"w1", "c1"})+"preview/5173/%E4%B8%AD%20%E6%96%87.js?x=%2F&x=1" {
		t.Fatalf("proxy %d %s %s", w.Code, requestURI, w.Body.String())
	}
	if w.Header().Get("Set-Cookie") != "" || w.Header().Get("Service-Worker-Allowed") != "" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal(w.Header())
	}
	for _, tc := range []struct {
		path   string
		p      iam.Principal
		h      http.Header
		status int
	}{
		{view.URL, iam.Principal{}, nil, 401}, {view.URL, iam.Principal{SubjectID: "u2", WorkspaceIDs: []string{"w1"}}, nil, 403},
		{strings.Replace(view.URL, "c1", "c2", 1), owner(), nil, 404},
		{view.URL + "%2e%2e/api", owner(), nil, 400}, {view.URL + "x%2fy", owner(), nil, 400}, {view.URL + "%252e%252e/api", owner(), nil, 400},
		{view.URL, owner(), http.Header{"Service-Worker": {"script"}}, 403}, {view.URL, owner(), http.Header{"Origin": {"https://evil.example.com"}}, 403},
	} {
		w := embeddedRequest(s, tc.path, tc.p, tc.h)
		if w.Code != tc.status {
			t.Errorf("%s: got %d want %d", tc.path, w.Code, tc.status)
		}
	}
	if w := embeddedAPI(s, "GET", "status", ""); data[map[string]any](t, w)["previewAvailable"] != true {
		t.Fatal(w.Body.String())
	}
	if w := embeddedAPI(s, "POST", "previews/"+view.ID+"/revoke", "{}"); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := embeddedRequest(s, view.URL, owner(), nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestEmbeddedOldRunnerAndOrigin(t *testing.T) {
	calls := 0
	s := embeddedService(t, func(w http.ResponseWriter, r *http.Request) { calls++; w.Write([]byte(`{"running":true}`)) })
	w := embeddedAPI(s, "POST", "previews", `{"port":5173}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "runtime_upgrade_required") || calls != 1 {
		t.Fatalf("%d %s calls=%d", w.Code, w.Body.String(), calls)
	}
	w = apiRequest(s, "POST", publicPath(scope{"w1", "c1"})+"previews", `{"port":5173}`)
	if w.Code != 403 {
		t.Fatal("missing mutation origin accepted")
	}
	w = embeddedAPI(s, "GET", "status", "")
	if data[map[string]any](t, w)["previewUnavailableReason"] != "runtime_upgrade_required" {
		t.Fatal(w.Body.String())
	}
}
func TestEmbeddedRedirectMapping(t *testing.T) {
	s := embeddedService(t, func(http.ResponseWriter, *http.Request) {})
	base := embeddedBase(scope{"w1", "c1"}, 5173)
	r := httptest.NewRequest("GET", "https://console.example.com"+base+"deep/route?old=1", nil)
	for _, tc := range []struct {
		mode           runnerv1.ProjectPreviewPathMode
		location, want string
		bad            bool
	}{
		{runnerv1.ProjectPreviewPreserveBase, "../asset?q=%2f", base + "asset?q=%2f", false},
		{runnerv1.ProjectPreviewPreserveBase, base + "login", base + "login", false},
		{runnerv1.ProjectPreviewPreserveBase, "/api", "", true},
		{runnerv1.ProjectPreviewStripBase, "/login?q=%2f", base + "login?q=%2f", false},
		{runnerv1.ProjectPreviewStripBase, "https://evil.example.com/", "", true},
		{runnerv1.ProjectPreviewStripBase, "https://console.example.com/api", base + "api", false},
		{runnerv1.ProjectPreviewPreserveBase, "../../../../api", "", true},
		{runnerv1.ProjectPreviewPreserveBase, base + "%2e%2e/api", "", true},
	} {
		got, err := s.embeddedLocation(r, access.Grant{View: access.View{BasePath: base, PathMode: tc.mode}}, tc.location)
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%s: got %q %v", tc.location, got, err)
		}
	}
}
func TestEmbeddedRequiresOriginAndSessionRevalidation(t *testing.T) {
	config := Config{ResolveRuntime: func(context.Context, iam.Principal) (Runtime, error) { return Runtime{}, nil }, Authorize: func(context.Context, iam.Principal, string, string) error { return nil }}
	if _, err := New(config); err == nil {
		t.Fatal("missing session revalidation accepted")
	}
	config.RevalidateRequest = func(context.Context, *http.Request) (iam.Principal, bool) { return owner(), true }
	s, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	config.ConsoleOrigin = "https://console.example.com/path"
	if _, err := New(config); err == nil {
		t.Fatal("invalid Console origin accepted")
	}
}
func TestEmbeddedWebSocketLifecycle(t *testing.T) {
	for _, reason := range []string{"revoke", "logout", "permission", "generation"} {
		t.Run(reason, func(t *testing.T) {
			var invalid atomic.Bool
			s := embeddedService(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/status") {
					w.Write([]byte(`{"capabilities":["projectPreviewPathV1"]}`))
					return
				}
				if strings.HasSuffix(r.URL.Path, "/previews") {
					w.Write([]byte(`{}`))
					return
				}
				if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Error("WS credentials leaked")
				}
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, Subprotocols: []string{"vite-hmr"}})
				if err != nil {
					return
				}
				defer conn.CloseNow()
				for {
					kind, msg, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					if conn.Write(r.Context(), kind, msg) != nil {
						return
					}
				}
			})
			s.revalidateInterval = 10 * time.Millisecond
			s.config.RevalidateRequest = func(context.Context, *http.Request) (iam.Principal, bool) {
				return owner(), !(reason == "logout" && invalid.Load())
			}
			originalAuthorize := s.config.Authorize
			s.config.Authorize = func(ctx context.Context, p iam.Principal, w, c string) error {
				if reason == "permission" && invalid.Load() {
					return errors.New("revoked")
				}
				return originalAuthorize(ctx, p, w, c)
			}
			originalResolve := s.config.ResolveRuntime
			s.config.ResolveRuntime = func(ctx context.Context, p iam.Principal) (Runtime, error) {
				rt, err := originalResolve(ctx, p)
				if reason == "generation" && invalid.Load() {
					rt.Generation++
				}
				return rt, err
			}
			view := issueEmbedded(t, s, 5173, runnerv1.ProjectPreviewPreserveBase)
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				s.EmbeddedHandler().ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), owner())))
			}))
			defer proxy.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			conn, _, err := websocket.Dial(ctx, proxy.URL+view.URL+"hmr?token=project-token", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://console.example.com"}, "Cookie": {"session=secret"}}, Subprotocols: []string{"vite-hmr"}})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if conn.Subprotocol() != "vite-hmr" {
				t.Fatal("lost subprotocol")
			}
			if err := conn.Write(ctx, websocket.MessageText, []byte("update")); err != nil {
				t.Fatal(err)
			}
			if _, msg, err := conn.Read(ctx); err != nil || string(msg) != "update" {
				t.Fatalf("echo %s %v", msg, err)
			}
			switch reason {
			case "revoke":
				s.registry.Revoke("u1", accessScope(scope{"w1", "c1"}), view.ID)
			default:
				invalid.Store(true)
			}
			if _, _, err := conn.Read(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("connection survived %s: %v", reason, err)
			}
		})
	}
}
func TestEmbeddedPathParser(t *testing.T) {
	for _, raw := range []string{"/__fusion_preview/workspaces/w%31/conversations/c1/ports/5173/", "/__fusion_preview/workspaces/w1/conversations/c1/ports/05173/", "/__fusion_preview/workspaces/w1/conversations/c1/ports/9090/"} {
		u, _ := url.Parse(raw)
		if _, _, _, _, ok := parseEmbedded(u); ok {
			t.Fatal(raw)
		}
	}
}
