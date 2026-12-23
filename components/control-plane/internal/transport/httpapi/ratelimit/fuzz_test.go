package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func FuzzRateLimitMiddleware(f *testing.F) {
	f.Add("/api/v1/tasks", http.MethodGet, "10.0.0.1:8080", "203.0.113.5", "")
	f.Add("/healthz", http.MethodGet, "", "", "")
	f.Add("/api/ws", http.MethodGet, "127.0.0.1:9000", "", "websocket")
	f.Add("/api/v1/tasks", http.MethodOptions, "invalid-addr", " , ", "")

	f.Fuzz(func(t *testing.T, path, method, remoteAddr, xff, upgrade string) {
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodOptions, http.MethodDelete:
		default:
			method = http.MethodGet
		}
		if path == "" || path[0] != '/' {
			path = "/" + path
		}
		h := Middleware(Config{RatePerSec: 100, Burst: 10, MaxEntries: 16}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		req, err := http.NewRequest(method, "http://example.invalid/", nil)
		if err != nil {
			t.Fatalf("http.NewRequest failed: %v", err)
		}
		req.URL.Path = path
		req.RemoteAddr = remoteAddr
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		if upgrade != "" {
			req.Header.Set("Upgrade", upgrade)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("unexpected status %d", rec.Code)
		}
	})
}
