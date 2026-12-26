package internalgateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPreviewResolveOnlyHandlerBlocksExchangeAndChecksToken(t *testing.T) {
	t.Parallel()
	const tok = "preview-resolve-token-32-bytes-min!!"
	called := false
	h, err := NewPreviewResolveOnlyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}), tok)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/secrets/exchange", nil))
	if rec.Code != http.StatusNotFound || called {
		t.Fatalf("expected 404 for secrets/exchange, got %d called=%v", rec.Code, called)
	}
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/internal/v1/preview/resolve?sandboxId=s1&port=3000", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauth.Code)
	}
	okReq := httptest.NewRequest(http.MethodGet, "/internal/v1/preview/resolve?sandboxId=s1&port=3000", nil)
	okReq.Header.Set("Authorization", "Bearer "+tok)
	okRec := httptest.NewRecorder()
	h.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK || !called {
		t.Fatalf("expected 200 with valid token, got %d called=%v", okRec.Code, called)
	}
}

func TestExcludePublicInternalMiddlewareBlocksExactAndNestedRoutes(t *testing.T) {
	t.Parallel()
	h := ExcludePublicInternalMiddleware(true, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, p := range []string{"/internal", "/internal/", "/internal/task-cli", "/internal/automation/authorize", "/internal/v1/local-connector/rpc", "/api/../internal/task-cli"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("path %q expected 404, got %d", p, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected public route 200, got %d", rec.Code)
	}
}
