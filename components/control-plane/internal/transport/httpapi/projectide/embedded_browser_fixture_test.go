package projectide

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// TestEmbeddedBrowserFixture 仅在本地显式启用，使用固定身份连接真实 Runner 与前端产物。
// 此夹具验证代理和浏览器协议，不代表生产身份或 Kubernetes 验收。
func TestEmbeddedBrowserFixture(t *testing.T) {
	address := os.Getenv("FUSION_TEST_PREVIEW_LISTEN")
	if address == "" {
		t.Skip("opt-in local browser fixture")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	if !listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		listener.Close()
		t.Fatal("fixture must bind loopback")
	}
	origin := "http://" + listener.Addr().String()
	authenticate := func(_ context.Context, r *http.Request) (iam.Principal, bool) {
		cookie, err := r.Cookie("preview_fixture")
		return owner(), err == nil && cookie.Value == "local-only"
	}
	service, err := New(Config{ConsoleOrigin: origin, RevalidateRequest: authenticate,
		ResolveRuntime: func(context.Context, iam.Principal) (Runtime, error) {
			return Runtime{BaseURL: os.Getenv("FUSION_TEST_RUNNER_URL"), Generation: 7}, nil
		},
		Authorize: func(_ context.Context, p iam.Principal, ws, conv string) error {
			if p.SubjectID != "u1" || ws != "w1" || conv != "c1" {
				return errors.New("denied")
			}
			return nil
		},
	})
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	auth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := authenticate(r.Context(), r)
			if !ok {
				http.Error(w, "unauthorized", 401)
				return
			}
			next.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), principal)))
		})
	}
	mux := http.NewServeMux()
	mux.Handle(Prefix, auth(service))
	mux.Handle(EmbeddedPrefix, auth(service.EmbeddedHandler()))
	mux.HandleFunc("/fixture-login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "preview_fixture", Value: "local-only", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/fixtures/embedded-preview.html", http.StatusSeeOther)
	})
	mux.Handle("/", http.FileServer(http.Dir(os.Getenv("FUSION_TEST_CONSOLE_DIST"))))
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	t.Cleanup(func() { server.Close() })
	go func() { _ = server.Serve(listener) }()
	t.Logf("embedded fixture ready: %s/fixture-login", origin)
	select {
	case <-t.Context().Done():
	case <-time.After(45 * time.Minute):
	}
}
