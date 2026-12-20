package projectide

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestPreviewFileProxyDoesNotRequirePortRegistration(t *testing.T) {
	var requestURI string
	s := embeddedService(t, func(w http.ResponseWriter, r *http.Request) {
		requestURI = r.RequestURI
		if r.Header.Get("X-Forwarded-User") != "u1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" || r.Header.Get("Cookie") != "" {
			t.Error("file runtime identity or cookie boundary")
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<img src="/logo.svg"><script>fetch('/data.json')</script>`)
	})
	base := EmbeddedPrefix + "workspaces/w1/conversations/c1/files/project/"
	w := embeddedRequest(s, base+"nested/index.html?x=%2f", owner(), http.Header{"Cookie": {"session=secret"}})
	if w.Code != 200 || requestURI != internalPath(scope{"w1", "c1"})+"files/project/nested/index.html?x=%2f" {
		t.Fatalf("status=%d request=%s body=%s", w.Code, requestURI, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), base+"logo.svg") || !strings.Contains(w.Body.String(), "window.fetch =") {
		t.Fatal("HTML was not adapted")
	}
	for _, tc := range []struct {
		method, target string
		p              iam.Principal
		status         int
	}{
		{"GET", base + "index.html", iam.Principal{}, 401},
		{"GET", base + "index.html", iam.Principal{SubjectID: "u2", WorkspaceIDs: []string{"w1"}}, 403},
		{"POST", base + "index.html", owner(), 405},
		{"GET", strings.Replace(base, "/project/", "/other/", 1), owner(), 400},
	} {
		r := httptest.NewRequest(tc.method, "https://console.example.com"+tc.target, nil)
		r = r.WithContext(iam.WithPrincipal(r.Context(), tc.p))
		response := httptest.NewRecorder()
		s.EmbeddedHandler().ServeHTTP(response, r)
		if response.Code != tc.status {
			t.Errorf("%s %s: %d != %d", tc.method, tc.target, response.Code, tc.status)
		}
	}
}

func TestPreviewHTTPBodyAndQueryStayInTheirConversation(t *testing.T) {
	s := embeddedService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/status") {
			_, _ = io.WriteString(w, `{"capabilities":["projectPreviewPathV1"]}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/previews") {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"uri": r.RequestURI, "method": r.Method, "body": string(body), "type": r.Header.Get("Content-Type")})
	})
	for _, conversation := range []string{"c1", "c2"} {
		sc := scope{"w1", conversation}
		view, err := s.registry.IssueEmbedded("u1", accessScope(sc), 7, 5173, embeddedBase(sc, 5173), runnerv1.ProjectPreviewStripBase, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "https://console.example.com"+view.URL+"api/echo?x=%2f&x=2", strings.NewReader(`{"hello":"world"}`))
		r.Header.Set("Origin", "https://console.example.com")
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(iam.WithPrincipal(r.Context(), owner()))
		w := httptest.NewRecorder()
		s.EmbeddedHandler().ServeHTTP(w, r)
		var got map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%d %s: %v", w.Code, w.Body.String(), err)
		}
		if got["uri"] != internalPath(sc)+"preview/5173/api/echo?x=%2f&x=2" || got["body"] != `{"hello":"world"}` || got["method"] != "POST" || got["type"] != "application/json" {
			t.Fatal(got)
		}
		if view.Mode != "embedded-trusted" || view.Port != 5173 {
			t.Fatal(view)
		}
	}
}

func TestPreviewFileProxyPreservesRange(t *testing.T) {
	s := embeddedService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=4-10" || r.Header.Get("If-Range") != "known-version" {
			t.Error("range request headers lost")
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Range", "bytes 4-10/16")
		w.Header().Set("Content-Length", "7")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "4567890")
	})
	w := embeddedRequest(s, EmbeddedPrefix+"workspaces/w1/conversations/c1/files/project/index.html", owner(), http.Header{"Range": {"bytes=4-10"}, "If-Range": {"known-version"}})
	if w.Code != http.StatusPartialContent || w.Body.String() != "4567890" || w.Header().Get("Content-Range") != "bytes 4-10/16" || w.Header().Get("Content-Length") != "7" {
		t.Fatalf("partial response changed: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
}
