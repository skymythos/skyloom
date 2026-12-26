package projectide

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func owner() iam.Principal {
	return iam.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}, Roles: []iam.Role{iam.RoleWorkspaceMember}}
}
func newTestService(t *testing.T, handler http.HandlerFunc) (*Service, *httptest.Server) {
	t.Helper()
	runtime := httptest.NewServer(handler)
	t.Cleanup(runtime.Close)
	s, e := New(Config{ConsoleOrigin: "https://console.example.com", RevalidateRequest: func(context.Context, *http.Request) (iam.Principal, bool) { return owner(), true }, ResolveRuntime: func(context.Context, iam.Principal) (Runtime, error) {
		return Runtime{BaseURL: runtime.URL, Generation: 7}, nil
	}, Authorize: func(_ context.Context, p iam.Principal, ws, conv string) error {
		if p.SubjectID != "u1" || ws != "w1" || conv != "c1" {
			return errors.New("denied")
		}
		return nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	return s, runtime
}
func apiRequest(s *Service, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://console.example.com"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(iam.WithPrincipal(r.Context(), owner()))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func data[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v struct {
		Data T `json:"data"`
	}
	if json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("bad json: %s", w.Body.String())
	}
	return v.Data
}
func TestAuthorizedRuntimeBoundary(t *testing.T) {
	calls := 0
	s, _ := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("X-Forwarded-User") != "u1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
			t.Error("trusted identity missing")
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("browser credentials forwarded")
		}
		if r.URL.Path != internalPath(scope{"w1", "c1"})+"status" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"running":false,"generation":7,"capabilities":["projectPreviewPathV1"]}`))
	})
	w := apiRequest(s, "GET", publicPath(scope{"w1", "c1"})+"status", "")
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if data[map[string]any](t, w)["previewAvailable"] != true {
		t.Fatal("preview config absent")
	}
	for _, path := range []string{publicPath(scope{"w1", "other"}) + "status", publicPath(scope{"w2", "c1"}) + "status", Prefix + "workspaces/w1/conversations/c1/../status"} {
		w = apiRequest(s, "GET", path, "")
		if w.Code == 200 {
			t.Fatal("accepted invalid scope")
		}
	}
	r := httptest.NewRequest("POST", "https://console.example.com"+publicPath(scope{"w1", "c1"})+"open", strings.NewReader(`{}`))
	r.Header.Set("Origin", "https://evil.example.net")
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(iam.WithPrincipal(r.Context(), owner()))
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	if calls != 1 {
		t.Fatalf("unexpected upstream calls %d", calls)
	}
}
func TestEditorProxyPreservesWebSocketOriginAndDropsForgedScope(t *testing.T) {
	s, _ := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-User") != "u1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unsafe headers")
		}
		if r.Header.Get("Origin") != "https://console.example.com" || r.Host != "console.example.com" {
			t.Error("origin/host changed")
		}
		w.Write([]byte("editor"))
	})
	r := httptest.NewRequest("GET", "https://console.example.com"+publicPath(scope{"w1", "c1"})+"editor/static/app.js", nil)
	r.Header.Set("X-Forwarded-User", "attacker")
	r.Header.Set("X-Fusion-Runtime-Generation", "999")
	r.Header.Set("Origin", "https://console.example.com")
	r.Header.Set("Authorization", "Bearer secret")
	r.Header.Set("Cookie", "fusion_session=secret")
	r = r.WithContext(iam.WithPrincipal(r.Context(), owner()))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "editor" {
		t.Fatal(w.Code, w.Body.String())
	}
}
