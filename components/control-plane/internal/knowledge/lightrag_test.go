package knowledge_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLightRAGBackendUsesOnlyScopedInternalContract(t *testing.T) {
	key := []byte(strings.Repeat("n", 32))
	seen := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen = append(seen, request.Method+" "+request.URL.Path)
		body, _ := io.ReadAll(request.Body)
		claims := verifyNamespaceAssertion(t, request, key, body)
		if request.Header.Get("X-API-Key") != "machine-key" || claims["org_id"] != "org-a" || claims["namespace"] != "kb_550e8400e29b41d4a716446655440000" || claims["knowledge_base_id"] != "550e8400e29b41d4a716446655440000" || claims["scope"] != "workspace" || claims["owner_id"] != "workspace-a" {
			t.Fatalf("unscoped request claims=%#v headers=%#v", claims, request.Header)
		}
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodPut && request.URL.Path == knowledge.LightRAGInternalPrefix+"/namespaces/kb_550e8400e29b41d4a716446655440000":
			_, _ = writer.Write([]byte(`{"namespace":"kb_550e8400e29b41d4a716446655440000","status":"ready"}`))
		case request.Method == http.MethodPost && strings.HasPrefix(request.URL.Path, knowledge.LightRAGInternalPrefix+"/documents/"):
			var input struct {
				VersionID string `json:"version_id"`
			}
			_ = json.Unmarshal(body, &input)
			documentID, _, _ := strings.Cut(strings.TrimPrefix(request.URL.Path, knowledge.LightRAGInternalPrefix+"/documents/"), "/")
			_ = json.NewEncoder(writer).Encode(map[string]any{"document_id": documentID, "version_id": input.VersionID, "build_id": "build-1", "state": "queued"})
		case request.Method == http.MethodPost && request.URL.Path == knowledge.LightRAGInternalPrefix+"/query":
			_, _ = writer.Write([]byte(`{"evidence":[{"document_id":"doc-1","version_id":"ver-1","chunk_id":"chunk-1","title":"Runbook","score":0.93,"content":"restart safely","metadata":{}}]}`))
		case request.Method == http.MethodGet && request.URL.Path == knowledge.LightRAGInternalPrefix+"/documents":
			_, _ = writer.Write([]byte(`{"items":[{"document_id":"doc-manual","version_id":"ver-1","title":"Runbook","state":"ready","source":{"object_key":"org/org-a/knowledge/doc-manual/ver-1/source.md","sha256":"ignored","content_type":"text/markdown"},"updated_at":"2026-08-28T00:00:00Z"},{"document_id":"doc-image","version_id":"ver-2","title":"Diagram","state":"ready","source":{"object_key":"org/org-a/knowledge/doc-image/ver-2/diagram.png","sha256":"ignored","content_type":"image/png"}}],"next_cursor":null}`))
		default:
			http.Error(writer, "unexpected", http.StatusNotFound)
		}
	}))
	defer server.Close()

	store := knowledge.NewMemorySourceObjectStore()
	backend, err := knowledge.NewLightRAGBackend(server.Client(), key, store)
	if err != nil {
		t.Fatal(err)
	}
	target := knowledge.BackendTarget{BaseURL: server.URL, APIKey: "machine-key", OrganizationID: "org-a", Namespace: "kb_550e8400e29b41d4a716446655440000", KnowledgeBaseID: "550e8400e29b41d4a716446655440000", Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "workspace-a", WorkspaceID: "workspace-a"}
	draft, err := backend.CreateDraft(t.Context(), target, knowledge.CreateDraftRequest{Namespace: target.Namespace, Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "workspace-a", WorkspaceID: "workspace-a", Name: "Runbooks"})
	if err != nil || draft.ID != target.Namespace {
		t.Fatalf("draft=%#v err=%v", draft, err)
	}
	document, err := backend.CreateManualDocument(t.Context(), target, draft.ID, knowledge.CreateManualDocumentRequest{Title: "Restart", Content: "restart safely"})
	if err != nil || document.ID == "" || document.ParseStatus != "queued" {
		t.Fatalf("document=%#v err=%v", document, err)
	}
	if len(knowledge.SourceStoreValues(store)) != 1 {
		t.Fatalf("manual source was not stored once: %#v", knowledge.SourceStoreValues(store))
	}
	hits, err := backend.Search(t.Context(), target, draft.ID, "how to restart", 5)
	if err != nil || len(hits) != 1 || hits[0].ChunkID != "chunk-1" || hits[0].Metadata["indexVersion"] != "ver-1" {
		t.Fatalf("hits=%#v err=%v", hits, err)
	}
	documents, err := backend.ListDocuments(t.Context(), target, draft.ID)
	if err != nil || len(documents) != 2 || documents[0].Type != "manual" || documents[0].Source != "manual" || documents[0].FileType != "manual" || documents[1].Type != "file" || documents[1].Source != "file" || documents[1].FileType != "image/png" {
		t.Fatalf("documents=%#v err=%v", documents, err)
	}
	for _, call := range seen {
		if !strings.Contains(call, knowledge.LightRAGInternalPrefix) {
			t.Fatalf("called unscoped native endpoint: %s", call)
		}
	}
}

func TestLightRAGReleaseTracksAsynchronousDocumentBuilds(t *testing.T) {
	key := []byte(strings.Repeat("n", 32))
	states := []string{"queued", "ready", "failed"}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		_ = verifyNamespaceAssertion(t, request, key, body)
		writer.Header().Set("Content-Type", "application/json")
		state := states[0]
		states = states[1:]
		// Extra fields verify the additive response contract does not break an
		// older control plane.
		_ = json.NewEncoder(writer).Encode(map[string]any{"items": []map[string]any{{"state": state, "version_id": "version-1"}}, "next_cursor": nil})
	}))
	defer server.Close()

	backend, err := knowledge.NewLightRAGBackend(server.Client(), key)
	if err != nil {
		t.Fatal(err)
	}
	namespace := "kb_550e8400e29b41d4a716446655440000"
	target := knowledge.BackendTarget{BaseURL: server.URL, APIKey: "machine-key", OrganizationID: "org-a", Namespace: namespace, KnowledgeBaseID: "550e8400e29b41d4a716446655440000", Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "workspace-a", WorkspaceID: "workspace-a"}
	operation, err := backend.StartRelease(t.Context(), target, namespace)
	if err != nil || operation.Status != knowledge.BackendOperationRunning {
		t.Fatalf("queued operation=%#v err=%v", operation, err)
	}
	operation, err = backend.GetReleaseOperation(t.Context(), target, operation.TaskID)
	if err != nil || operation.Status != knowledge.BackendOperationCompleted {
		t.Fatalf("ready operation=%#v err=%v", operation, err)
	}
	operation, err = backend.GetReleaseOperation(t.Context(), target, operation.TaskID)
	if err != nil || operation.Status != knowledge.BackendOperationFailed || operation.Failure == "" {
		t.Fatalf("failed operation=%#v err=%v", operation, err)
	}
}

func verifyNamespaceAssertion(t *testing.T, request *http.Request, key, body []byte) map[string]any {
	t.Helper()
	parts := strings.Split(request.Header.Get("X-Fusion-Namespace-Assertion"), ".")
	if len(parts) != 3 {
		t.Fatalf("invalid assertion %q", request.Header.Get("X-Fusion-Namespace-Assertion"))
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if !hmac.Equal(signature, mac.Sum(nil)) {
		t.Fatal("invalid assertion signature")
	}
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	claims := map[string]any{}
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	if claims["method"] != request.Method || claims["path"] != request.URL.Path || claims["body_sha256"] != hex.EncodeToString(digest[:]) {
		t.Fatalf("request binding mismatch claims=%#v method=%s path=%s", claims, request.Method, request.URL.RequestURI())
	}
	return claims
}
