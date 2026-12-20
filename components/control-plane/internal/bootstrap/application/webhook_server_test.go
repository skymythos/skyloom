package application

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebhookHandlerOnlyExposesEventCallbacks(t *testing.T) {
	t.Parallel()
	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := newWebhookHandler(app)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"POST", "/hooks/connectors/w/github", http.StatusNoContent},
		{"POST", "/hooks/cowork/w/flow", http.StatusNoContent},
		{"POST", "/api/v1/autopilot/im/connections/a/events", http.StatusNoContent},
		{"GET", "/api/v1/autopilot/im/connections/a/events", http.StatusMethodNotAllowed},
		{"GET", "/hooks/connectors/github", http.StatusMethodNotAllowed},
		{"POST", "/%68ooks/connectors/github", http.StatusNoContent},
		{"POST", "/api/v1/autopilot/im/connections/a%2Fb/events", http.StatusNoContent},
		{"POST", "/api/v1/role-im/connections/a/events", http.StatusNotFound},
		{"POST", "/auth/im-bots/lark/a/callback", http.StatusNotFound},
		{"GET", "/api/v1/auth/me", http.StatusNotFound},
		{"GET", "/auth/enterprise/lark/callback", http.StatusNotFound},
		{"GET", "/", http.StatusNotFound},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status {
			t.Errorf("%s %s: got %d, want %d", tc.method, tc.path, w.Code, tc.status)
		}
	}
}

func TestBusinessHandlerRejectsWebhookPaths(t *testing.T) {
	t.Parallel()
	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := excludeWebhookPaths(app)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"POST", "/hooks/connectors/github", http.StatusNotFound},
		{"GET", "/hooks/cowork/source", http.StatusNotFound},
		{"POST", "/hooks/connectors", http.StatusNotFound},
		{"POST", "/%68ooks/connectors/github", http.StatusNotFound},
		{"POST", "/x/../hooks/cowork/source", http.StatusNotFound},
		{"POST", "/api/v1/autopilot/im/connections/a/events", http.StatusNotFound},
		{"GET", "/api/v1/autopilot/im/connections/a%2Fb/events", http.StatusNotFound},
		{"GET", "/api/v1/auth/me", http.StatusNoContent},
		{"GET", "/auth/enterprise/lark/callback", http.StatusNoContent},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status {
			t.Errorf("%s %s: got %d, want %d", tc.method, tc.path, w.Code, tc.status)
		}
	}
}

func TestWebhookListenAddress(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ configured, want string }{
		{"", "127.0.0.1:8081"},
		{"   ", "127.0.0.1:8081"},
		{" 0.0.0.0:9000 ", "0.0.0.0:9000"},
	} {
		if got := (Options{WebhookAddress: tc.configured}).WebhookListenAddress(); got != tc.want {
			t.Errorf("address %q: got %q, want %q", tc.configured, got, tc.want)
		}
	}
}

func TestWebhookServerListenFailureAndCleanup(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupied.Close() }()
	life := newLifecycle()
	if err = startWebhookServer(life, func() {}, newConsoleServer(occupied.Addr().String(), http.NotFoundHandler(), false)); err == nil {
		t.Fatal("occupied port accepted")
	}
	life.Close()
	life = newLifecycle()
	server := newConsoleServer("127.0.0.1:0", http.NotFoundHandler(), false)
	if err = startWebhookServer(life, func() {}, server); err != nil {
		t.Fatal(err)
	}
	life.Close()
}
