package knowledge_test

import (
	"encoding/json"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDocumentDraftSourceDoesNotReachLightRAGUntilPublish(t *testing.T) {
	key := []byte(strings.Repeat("n", 32))
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		body, _ := io.ReadAll(request.Body)
		claims := verifyNamespaceAssertion(t, request, key, body)
		if request.Method != http.MethodPost || request.URL.Path != knowledge.LightRAGInternalPrefix+"/documents/doc-a/versions" {
			t.Fatalf("unexpected LightRAG request %s %s", request.Method, request.URL.Path)
		}
		if claims["namespace"] != "kb_550e8400e29b41d4a716446655440000" || claims["org_id"] != "org-a" {
			t.Fatalf("publish lost namespace boundary: %#v", claims)
		}
		var input struct {
			VersionID string `json:"version_id"`
			Title     string `json:"title"`
			Source    struct {
				ObjectKey   string `json:"object_key"`
				SHA256      string `json:"sha256"`
				ContentType string `json:"content_type"`
			} `json:"source"`
		}
		if err := json.Unmarshal(body, &input); err != nil {
			t.Fatal(err)
		}
		if input.VersionID != "revision-1" || input.Title != "Overview" || input.Source.ObjectKey == "" || input.Source.SHA256 == "" || input.Source.ContentType != "text/markdown" {
			t.Fatalf("unexpected publish payload %#v", input)
		}
		writer.Header().Set("Content-Type", "application/json")
		// Legacy data planes could return ready from the acceptance call without
		// a checked doc_status observation. The adapter must keep it non-ready.
		_ = json.NewEncoder(writer).Encode(map[string]any{"document_id": "doc-a", "version_id": "revision-1", "build_id": "build-a", "state": "ready"})
	}))
	defer server.Close()

	store := knowledge.NewMemorySourceObjectStore()
	backend, err := knowledge.NewLightRAGBackend(server.Client(), key, store)
	if err != nil {
		t.Fatal(err)
	}
	target := knowledge.BackendTarget{BaseURL: server.URL, APIKey: "machine-key", OrganizationID: "org-a", Namespace: "kb_550e8400e29b41d4a716446655440000", KnowledgeBaseID: "550e8400e29b41d4a716446655440000", Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "owner", WorkspaceID: "workspace-a"}

	source, err := backend.StoreDocumentSource(t.Context(), target, "doc-a", "draft-1", "architecture/overview.md", []byte("# draft"), "text/markdown")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("saving a draft must not call LightRAG, calls=%d", calls)
	}
	if !strings.HasPrefix(source.ObjectKey, "org/org-a/knowledge/doc-a/draft-1/") {
		t.Fatalf("draft source escaped organization/document boundary: %q", source.ObjectKey)
	}

	published, err := backend.PublishDocumentRevision(t.Context(), target, target.Namespace, "doc-a", "revision-1", "", "Overview", source)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || published.DocumentID != "doc-a" || published.VersionID != "revision-1" || published.Status != "indexing" {
		t.Fatalf("publish=%#v calls=%d", published, calls)
	}
}

func TestDocumentSourceReadFailsClosedAcrossOrganizationsAndOnTampering(t *testing.T) {
	key := []byte(strings.Repeat("n", 32))
	store := knowledge.NewMemorySourceObjectStore()
	backend, err := knowledge.NewLightRAGBackend(http.DefaultClient, key, store)
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.BackendTarget{OrganizationID: "org-a"}
	source, err := backend.StoreDocumentSource(t.Context(), owner, "doc-a", "draft-1", "diagram.svg", []byte("<svg/>"), "image/svg+xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = backend.ReadDocumentSource(t.Context(), knowledge.BackendTarget{OrganizationID: "org-b"}, source); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("cross-organization source read = %v, want ErrForbidden", err)
	}
	knowledge.SourceStoreValues(store)[source.ObjectKey] = []byte("tampered")
	if _, err = backend.ReadDocumentSource(t.Context(), owner, source); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("tampered source read = %v, want ErrConflict", err)
	}
}

func TestPublishDocumentRevisionCarriesPreviousReadyVersion(t *testing.T) {
	key := []byte(strings.Repeat("n", 32))
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		_ = verifyNamespaceAssertion(t, request, key, body)
		var input map[string]any
		if err := json.Unmarshal(body, &input); err != nil {
			t.Fatal(err)
		}
		if input["previousVersionID"] != "revision-1" {
			t.Fatalf("previous ready pointer missing from payload: %#v", input)
		}
		if _, exists := input["previous_version_id"]; exists {
			t.Fatalf("fork contract uses the Pydantic alias previousVersionID: %#v", input)
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"document_id": "doc-a", "version_id": "revision-2", "build_id": "build-2", "state": "queued"})
	}))
	defer server.Close()
	backend, err := knowledge.NewLightRAGBackend(server.Client(), key, knowledge.NewMemorySourceObjectStore())
	if err != nil {
		t.Fatal(err)
	}
	target := knowledge.BackendTarget{BaseURL: server.URL, APIKey: "machine-key", OrganizationID: "org-a", Namespace: "kb_550e8400e29b41d4a716446655440000", KnowledgeBaseID: "550e8400e29b41d4a716446655440000", Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "owner", WorkspaceID: "workspace-a"}
	source := knowledge.BackendSource{ObjectKey: "org/org-a/knowledge/doc-a/draft-2/source.md", SHA256: strings.Repeat("a", 64), ContentType: "text/markdown"}
	if _, err = backend.PublishDocumentRevision(t.Context(), target, target.Namespace, "doc-a", "revision-2", "revision-1", "Overview", source); err != nil {
		t.Fatal(err)
	}
}

func TestDocumentRevisionStatusUsesCheckedAtAndRedactsUpstreamFailure(t *testing.T) {
	key := []byte(strings.Repeat("n", 32))
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_ = verifyNamespaceAssertion(t, request, key, nil)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"document_id":"doc-a","version_id":"revision-1","build_id":"build-a","state":"failed","error":"provider https://secret.invalid key=do-not-leak","checked_at":"2026-09-11T01:02:03Z"}`))
	}))
	defer server.Close()
	backend, err := knowledge.NewLightRAGBackend(server.Client(), key, knowledge.NewMemorySourceObjectStore())
	if err != nil {
		t.Fatal(err)
	}
	target := knowledge.BackendTarget{BaseURL: server.URL, APIKey: "machine-key", OrganizationID: "org-a", Namespace: "kb_550e8400e29b41d4a716446655440000", KnowledgeBaseID: "550e8400e29b41d4a716446655440000", Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "owner", WorkspaceID: "workspace-a"}
	status, err := backend.GetDocumentRevisionStatus(t.Context(), target, "doc-a", "revision-1")
	if err != nil {
		t.Fatal(err)
	}
	wantCheckedAt := time.Date(2026, 9, 11, 1, 2, 3, 0, time.UTC)
	if status.Status != "failed" || status.Failure != "upstream_processing_failed" || status.CheckedAt == nil || !status.CheckedAt.Equal(wantCheckedAt) {
		t.Fatalf("unsafe or incomplete status=%#v", status)
	}
}
