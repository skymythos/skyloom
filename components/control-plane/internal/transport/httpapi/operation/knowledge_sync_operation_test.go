package operation

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// 新接口不仅增加数量，还必须各自映射稳定的操作 ID，不能错用其他 method 的遥测身份。
func TestKnowledgeSyncOperationsHaveStableMethodSpecificTelemetry(t *testing.T) {
	for _, test := range []struct{ method, endpoint, operationID string }{
		{http.MethodGet, "catalog", "knowledgeSyncCatalog"},
		{http.MethodGet, "list", "knowledgeSyncList"},
		{http.MethodGet, "get", "knowledgeSyncGet"},
		{http.MethodGet, "runs", "knowledgeSyncRuns"},
		{http.MethodGet, "sources", "knowledgeSyncSources"},
		{http.MethodPost, "resolve", "knowledgeSyncResolve"},
		{http.MethodPost, "save", "knowledgeSyncSave"},
		{http.MethodPost, "control", "knowledgeSyncControl"},
		{http.MethodPost, "delete", "knowledgeSyncDelete"},
		{http.MethodPost, "run", "knowledgeSyncRun"},
		{http.MethodPost, "import", "knowledgeSyncImport"},
		{http.MethodPost, "capability-save", "knowledgeSyncCapabilitySave"},
	} {
		t.Run(test.endpoint, func(t *testing.T) {
			path := "/api/v1/knowledge-sync/" + test.endpoint
			if got := Lookup(test.method, path); got != test.operationID {
				t.Fatalf("Lookup(%s, %s) = %q, want %q", test.method, path, got, test.operationID)
			}
			wrongMethod := http.MethodGet
			if test.method == http.MethodGet {
				wrongMethod = http.MethodPost
			}
			if got := Lookup(wrongMethod, path); got != "" {
				t.Fatalf("incorrect method acquired operation identity: %s", got)
			}
			response := httptest.NewRecorder()
			Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})).ServeHTTP(response, httptest.NewRequest(test.method, path+"?workspaceId=workspace", nil))
			if response.Code != http.StatusNoContent || response.Header().Get("X-Operation-ID") != test.operationID {
				t.Fatalf("operation telemetry: %d %v", response.Code, response.Header())
			}
		})
	}
}

func TestOpenApiKeyOperationsHaveStableMethodSpecificTelemetry(t *testing.T) {
	for _, test := range []struct{ method, endpoint, operationID string }{
		{http.MethodGet, "scope-catalog", "openApiKeyScopeCatalog"},
		{http.MethodGet, "list", "openApiKeyList"},
		{http.MethodGet, "get", "openApiKeyGet"},
		{http.MethodGet, "events", "openApiKeyEvents"},
		{http.MethodPost, "create", "openApiKeyCreate"},
		{http.MethodPost, "update", "openApiKeyUpdate"},
		{http.MethodPost, "renew", "openApiKeyRenew"},
		{http.MethodPost, "rotate", "openApiKeyRotate"},
		{http.MethodPost, "revoke", "openApiKeyRevoke"},
		{http.MethodPost, "rebind-owner", "openApiKeyRebindOwner"},
	} {
		t.Run(test.endpoint, func(t *testing.T) {
			path := "/api/v1/openapi-keys/" + test.endpoint
			if got := Lookup(test.method, path); got != test.operationID {
				t.Fatalf("Lookup(%s, %s) = %q, want %q", test.method, path, got, test.operationID)
			}
			wrongMethod := http.MethodGet
			if test.method == http.MethodGet {
				wrongMethod = http.MethodPost
			}
			if got := Lookup(wrongMethod, path); got != "" {
				t.Fatalf("incorrect method acquired operation identity: %s", got)
			}
			response := httptest.NewRecorder()
			Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})).ServeHTTP(response, httptest.NewRequest(test.method, path+"?workspaceId=workspace", nil))
			if response.Code != http.StatusNoContent || response.Header().Get("X-Operation-ID") != test.operationID {
				t.Fatalf("operation telemetry: %d %v", response.Code, response.Header())
			}
		})
	}
}
