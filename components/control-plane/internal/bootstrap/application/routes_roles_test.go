package application

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoleIMRoutesDoNotRegisterRemovedShareOperations(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	called := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusNoContent)
	})
	registerRoleIMRoutes(mux, handler, handler, func(h http.Handler) http.Handler { return h })

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/role-im/share-targets"},
		{http.MethodPost, "/api/v1/role-im/shares"},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != http.StatusNotFound || called != 0 {
			t.Fatalf("removed %s %s returned %d and invoked a handler %d times", tc.method, tc.path, w.Code, called)
		}
	}

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/role-im/participations", nil))
	if w.Code != http.StatusNoContent || called != 1 {
		t.Fatalf("participation route returned %d and invoked a handler %d times", w.Code, called)
	}
}
