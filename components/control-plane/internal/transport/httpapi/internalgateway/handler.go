package internalgateway

import (
	"crypto/hmac"
	"net/http"
	"strings"
)

func NewPreviewResolveOnlyHandler(handler http.Handler, token string) (http.Handler, error) {
	trimmed := strings.TrimSpace(token)
	if len(trimmed) < 32 {
		return nil, http.ErrNotSupported
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/internal/v1/preview/resolve" {
			http.NotFound(w, r)
			return
		}
		if !hmac.Equal([]byte(strings.TrimSpace(r.Header.Get("Authorization"))), []byte("Bearer "+trimmed)) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}), nil
}

func ExcludePublicInternalMiddleware(exclude bool, next http.Handler) http.Handler {
	if !exclude || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleaned := cleanRequestPath(r.URL.Path)
		if cleaned == "/internal" || strings.HasPrefix(cleaned, "/internal/") {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func cleanRequestPath(raw string) string {
	if raw == "" {
		return "/"
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	parts := strings.Split(raw, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		switch p {
		case "", ".":
			continue
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, p)
		}
	}
	return "/" + strings.Join(out, "/")
}
