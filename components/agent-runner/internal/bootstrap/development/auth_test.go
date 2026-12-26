package development

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequireDaemonBearerAllowsHealthzAndBlocksUnauthenticated(t *testing.T) {
	t.Parallel()
	token := strings.Repeat("a", 64)
	called := 0
	h := requireDaemonBearer(token, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))
	hz := httptest.NewRecorder()
	h.ServeHTTP(hz, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if hz.Code != http.StatusOK || called != 1 {
		t.Fatalf("healthz expected 200, got %d called=%d", hz.Code, called)
	}
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil))
	if unauth.Code != http.StatusUnauthorized || called != 1 {
		t.Fatalf("expected 401 without bearer, got %d called=%d", unauth.Code, called)
	}
	bad := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
	badReq.Header.Set("Authorization", "Bearer "+strings.Repeat("b", 64))
	h.ServeHTTP(bad, badReq)
	if bad.Code != http.StatusUnauthorized || called != 1 {
		t.Fatalf("expected 401 with wrong bearer, got %d called=%d", bad.Code, called)
	}
	okRec := httptest.NewRecorder()
	okReq := httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
	okReq.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK || called != 2 {
		t.Fatalf("expected 200 with valid bearer, got %d called=%d", okRec.Code, called)
	}
}
