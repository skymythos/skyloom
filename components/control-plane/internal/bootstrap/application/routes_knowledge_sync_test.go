package application

import (
	"net/http"
	"net/http/httptest"
	"testing"

	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
)

func knowledgeSyncTestRoutes() []routeCase {
	return []routeCase{
		{http.MethodGet, "/api/v1/knowledge-sync/catalog"},
		{http.MethodGet, "/api/v1/knowledge-sync/list"},
		{http.MethodGet, "/api/v1/knowledge-sync/get"},
		{http.MethodGet, "/api/v1/knowledge-sync/runs"},
		{http.MethodGet, "/api/v1/knowledge-sync/sources"},
		{http.MethodPost, "/api/v1/knowledge-sync/resolve"},
		{http.MethodPost, "/api/v1/knowledge-sync/save"},
		{http.MethodPost, "/api/v1/knowledge-sync/control"},
		{http.MethodPost, "/api/v1/knowledge-sync/delete"},
		{http.MethodPost, "/api/v1/knowledge-sync/run"},
		{http.MethodPost, "/api/v1/knowledge-sync/import"},
		{http.MethodPost, "/api/v1/knowledge-sync/capability-save"},
	}
}

func TestKnowledgeSyncRoutesRequireServiceAndProtectEveryOperation(t *testing.T) {
	t.Parallel()
	empty := http.NewServeMux()
	appknowledge.RegisterSyncRoutes(empty, appknowledge.SyncHTTP{}, markWrapped)
	for _, route := range knowledgeSyncTestRoutes() {
		requireNotRegistered(t, empty, route.method, route.target)
	}
	mux := http.NewServeMux()
	appknowledge.RegisterSyncRoutes(mux, appknowledge.SyncHTTP{Service: &appknowledge.SyncService{}}, markWrapped)
	for _, route := range knowledgeSyncTestRoutes() {
		t.Run(route.method+route.target, func(t *testing.T) {
			response := serveRoute(mux, route.method, route.target)
			if response.Code != http.StatusUnauthorized || response.Header().Get("X-Wrapped") != "yes" {
				t.Fatalf("status=%d wrapped=%q body=%s", response.Code, response.Header().Get("X-Wrapped"), response.Body.String())
			}
		})
	}
}

func TestKnowledgeSyncCommandsCannotBeCalledAsQueries(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	appknowledge.RegisterSyncRoutes(mux, appknowledge.SyncHTTP{Service: &appknowledge.SyncService{}}, markWrapped)
	for _, route := range knowledgeSyncTestRoutes() {
		if route.method != http.MethodPost {
			continue
		}
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, route.target, nil))
		if response.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: status=%d", route.target, response.Code)
		}
	}
}
