package knowledge_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"github.com/google/uuid"
)

// 有回执但控制面丢失 build ID 时先 GET；只有版本不存在才首次 POST。
func TestRetryMissingBuildIDReconcilesLightRAGVersion(t *testing.T) {
	for _, present := range []bool{true, false} {
		t.Run(map[bool]string{true: "accepted response lost", false: "never accepted"}[present], func(t *testing.T) {
			key := []byte(strings.Repeat("n", 32))
			posts, gets := 0, 0
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					if r.URL.Path != knowledge.LightRAGInternalPrefix+"/documents/doc-a/versions/revision-b/build" {
						t.Errorf("unexpected status path: %s", r.URL.Path)
					}
					gets++
					if !present {
						http.Error(w, "not found", http.StatusNotFound)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{"document_id": "doc-a", "version_id": "revision-b", "build_id": "build-b", "state": "ready", "checked_at": "2026-09-11T01:02:03Z"})
					return
				}
				if r.Method == http.MethodPost {
					if r.URL.Path != knowledge.LightRAGInternalPrefix+"/documents/doc-a/versions" {
						t.Errorf("unexpected publish path: %s", r.URL.Path)
					}
					posts++
					if present {
						http.Error(w, "previous ready version does not exist", http.StatusConflict)
						return
					}
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
						return
					}
					if body["version_id"] != "revision-b" || body["previousVersionID"] != "revision-a" {
						t.Errorf("unexpected version payload: %#v", body)
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{"document_id": "doc-a", "version_id": "revision-b", "build_id": "build-b", "state": "queued"})
					return
				}
				t.Errorf("unexpected method %s", r.Method)
			})
			server := httptest.NewServer(handler)
			defer server.Close()
			backend, err := knowledge.NewLightRAGBackend(server.Client(), key, knowledge.NewMemorySourceObjectStore())
			if err != nil {
				t.Fatal(err)
			}
			repo := knowledgetest.NewMemoryRepository()
			service, err := knowledge.New(knowledge.Config{Repository: repo, Backend: backend, Cipher: testCipher{}})
			if err != nil {
				t.Fatal(err)
			}
			owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
			if _, err = service.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: server.URL, APIKey: "runtime"}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			base := knowledge.KnowledgeBase{ID: uuid.NewString(), OrganizationID: "org-a", OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "test", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: "owner", CreatedAt: now, UpdatedAt: now}
			base.DraftBackendKBID = knowledge.KnowledgeNamespace(base.ID)
			if err = repo.CreateKnowledgeBase(t.Context(), base); err != nil {
				t.Fatal(err)
			}
			source := knowledge.BackendSource{ObjectKey: "org/org-a/knowledge/doc-a/source.md", SHA256: strings.Repeat("a", 64), ContentType: "text/markdown"}
			doc := knowledge.Document{ID: "doc-a", KnowledgeBaseID: base.ID, Path: "doc.md", Title: "doc", Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceManual, ContentType: source.ContentType, DraftSource: source, CreatedBy: "owner", CreatedAt: now, UpdatedBy: "owner", UpdatedAt: now}
			first := knowledge.DocumentRevision{ID: "revision-a", DocumentID: doc.ID, Path: doc.Path, Title: doc.Title, Kind: doc.Kind, ContentType: doc.ContentType, Source: source, Status: "queued", PublishedBy: "owner", CreatedAt: now}
			if err = repo.SaveDocumentVersion(t.Context(), doc, &first, 0, true); err != nil {
				t.Fatal(err)
			}
			first.Status = "ready"
			if err = repo.PromoteDocumentRevision(t.Context(), first, first.ID); err != nil {
				t.Fatal(err)
			}
			second := first
			second.ID, second.Status = "revision-b", "failed"
			if err = repo.SaveDocumentVersion(t.Context(), doc, &second, 1, false); err != nil {
				t.Fatal(err)
			}
			result, err := service.RetryWorkspaceDocumentIndex(t.Context(), owner, knowledge.RetryDocumentIndexInput{KnowledgeBaseID: base.ID, DocumentID: doc.ID, ExpectedRevisionID: second.ID})
			if err != nil || result.ID != second.ID || result.BackendBuildID != "build-b" || gets != 1 || posts != map[bool]int{true: 0, false: 1}[present] {
				t.Fatalf("result=%+v gets=%d posts=%d err=%v", result, gets, posts, err)
			}
			stored, err := repo.GetDocument(t.Context(), doc.ID)
			if err != nil {
				t.Fatal(err)
			}
			if present && (stored.PublishedRevisionID != second.ID || stored.PendingPublishedRevisionID != "") {
				t.Fatalf("accepted version not promoted: %+v", stored)
			}
			if !present && stored.PendingPublishedRevisionID != second.ID {
				t.Fatalf("new build not pending: %+v", stored)
			}
		})
	}
}

func TestLightRAGMissingBuildStatusIsNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "not found", http.StatusNotFound) }))
	defer server.Close()
	backend, err := knowledge.NewLightRAGBackend(server.Client(), []byte(strings.Repeat("n", 32)), knowledge.NewMemorySourceObjectStore())
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	target := knowledge.BackendTarget{BaseURL: server.URL, APIKey: "key", OrganizationID: "org", Namespace: knowledge.KnowledgeNamespace(id), KnowledgeBaseID: knowledge.CanonicalKnowledgeBaseID(id), Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "workspace", WorkspaceID: "workspace"}
	if _, err = backend.GetDocumentRevisionStatus(t.Context(), target, "doc", "revision"); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("status err=%v", err)
	}
}

// 查询结果不确定或 ready 缺乏 checked_at 时不得再次提交或宣称可检索。
func TestRetryMissingBuildIDDoesNotPublishOnUnverifiedStatus(t *testing.T) {
	for _, failure := range []string{"unavailable", "unchecked ready"} {
		t.Run(failure, func(t *testing.T) {
			posts := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts++
					http.Error(w, "unexpected", http.StatusConflict)
					return
				}
				if failure == "unavailable" {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"document_id": "doc", "version_id": "revision", "build_id": "build", "state": "ready"})
			}))
			defer server.Close()
			backend, err := knowledge.NewLightRAGBackend(server.Client(), []byte(strings.Repeat("n", 32)), knowledge.NewMemorySourceObjectStore())
			if err != nil {
				t.Fatal(err)
			}
			id := uuid.NewString()
			target := knowledge.BackendTarget{BaseURL: server.URL, APIKey: "key", OrganizationID: "org", Namespace: knowledge.KnowledgeNamespace(id), KnowledgeBaseID: knowledge.CanonicalKnowledgeBaseID(id), Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "workspace", WorkspaceID: "workspace"}
			_, err = knowledge.RetrySavedDocumentIndexForTest(t.Context(), &knowledge.Service{}, target, backend, knowledge.KnowledgeBase{}, knowledge.Document{ID: "doc"}, knowledge.DocumentRevision{ID: "revision"})
			if !errors.Is(err, knowledge.ErrBackendUnavailable) || posts != 0 {
				t.Fatalf("err=%v posts=%d", err, posts)
			}
		})
	}
}
