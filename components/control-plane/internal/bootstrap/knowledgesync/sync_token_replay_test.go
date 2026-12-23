package knowledgesync

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	httpidempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
)

func TestKnowledgeSyncOpenApiKeyReplayRechecksCreatorAndRevocation(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	task := f.save(t, f.apiRequest())
	issued := issueSyncKey(t, f, task.ID, 1)
	h := SyncHTTP{Service: f.service}
	mux := http.NewServeMux()
	noSession := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unauthenticated", http.StatusUnauthorized)
		})
	}
	RegisterSyncRoutes(mux, h, noSession, h.ImportMiddleware(noSession, idempotencytest.NewMemoryStore()))
	bodyBytes, _ := json.Marshal(knowledgeSyncImportRequest{WorkspaceID: task.WorkspaceID, TaskID: task.ID, ExternalDocumentID: "doc", Title: "Doc", Content: "body"})
	body := string(bodyBytes)
	if response := tokenTestRequest(t, mux, issued.Token, body, "replay"); response.Code != http.StatusOK {
		t.Fatalf("first=%d body=%s", response.Code, response.Body.String())
	}
	if err := f.identities.SetUserStatus(t.Context(), f.platform, f.owner.SubjectID, iam.UserSuspended); err != nil {
		t.Fatal(err)
	}
	if response := tokenTestRequest(t, mux, issued.Token, body, "replay"); response.Code != http.StatusForbidden || response.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("disabled replay=%d", response.Code)
	}
	if err := f.identities.SetUserStatus(t.Context(), f.platform, f.owner.SubjectID, iam.UserActive); err != nil {
		t.Fatal(err)
	}
	if _, err := f.openApiKeys.Revoke(t.Context(), f.owner, task.WorkspaceID, issued.Key.ID, issued.Key.Revision); err != nil {
		t.Fatal(err)
	}
	if response := tokenTestRequest(t, mux, issued.Token, body, "replay"); response.Code != http.StatusUnauthorized || response.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("revoked replay=%d", response.Code)
	}
}

func TestOpenApiKeyCreateDoesNotReplayPlaintextSecret(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	task := f.save(t, f.apiRequest())
	mux := http.NewServeMux()
	handler := openapikeyhttp.Handler{Service: *f.openApiKeys}
	store := idempotencytest.NewMemoryStore()
	auth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), f.owner)))
		})
	}
	handleAll(mux, handler.Paths(), auth(httpidempotency.Middleware(store, handler)))
	payload, _ := json.Marshal(map[string]any{
		"workspaceId":   task.WorkspaceID,
		"name":          "No Replay Secret",
		"expiresInDays": 30,
		"grants": []map[string]any{{
			"scope":        "knowledge:sync:import",
			"resourceType": "knowledge_sync_task",
			"resourceIds":  []string{task.ID},
		}},
	})
	call := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/openapi-keys/create", strings.NewReader(string(payload)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "same")
		result := httptest.NewRecorder()
		mux.ServeHTTP(result, req)
		return result
	}
	first := call()
	if first.Code != http.StatusCreated {
		t.Fatalf("create=%d body=%s", first.Code, first.Body.String())
	}
	second := call()
	if second.Code != http.StatusCreated || second.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("repeat=%d replayed=%q", second.Code, second.Header().Get("Idempotency-Replayed"))
	}
}
