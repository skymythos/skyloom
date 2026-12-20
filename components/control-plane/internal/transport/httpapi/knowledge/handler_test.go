package knowledgehttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

// This tracer test fixes the public HTTP seam before domain wiring exists:
// unknown routes must never fall through to the legacy JSON-RPC handler.
func TestKnowledgeHTTPAdapterRejectsUnknownOperation(t *testing.T) {
	t.Parallel()
	handler := New(Config{})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-base/unknown", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
	var envelope struct {
		Code string `json:"code"`
		Info string `json:"info"`
		Data any    `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if envelope.Code != "request.not_found" || envelope.Data == nil {
		t.Fatalf("unexpected envelope: %#v", envelope)
	}
}

func TestKnowledgeHTTPAdapterDispatchesDocumentIndexRetry(t *testing.T) {
	handler := New(Config{Knowledge: retryKnowledge{}})
	principal := iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", OrganizationID: "org-1", Role: iam.WorkspaceAdmin}}}
	recorder := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-document/retry-index", `{"knowledgeBaseId":"kb-1","documentId":"doc-1","expectedRevisionId":"revision-1"}`, principal)
	body := assertKnowledgeEnvelope(t, recorder, http.StatusAccepted, "ok")
	if body.Data.(map[string]any)["id"] != "revision-1" {
		t.Fatalf("retry response=%s", recorder.Body.String())
	}
}

func TestKnowledgePathsKeepRetryOutOfSPAFallback(t *testing.T) {
	handler := New(Config{Knowledge: retryKnowledge{}})
	mux := http.NewServeMux()
	for _, path := range handler.Paths() {
		mux.Handle(path, handler)
	}
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>app</html>"))
	}))
	post := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-document/retry-index", strings.NewReader(`{"knowledgeBaseId":"kb-1","documentId":"doc-1","expectedRevisionId":"revision-1"}`))
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", OrganizationID: "org-1", Role: iam.WorkspaceAdmin}}}))
	mux.ServeHTTP(post, request)
	if post.Code != http.StatusAccepted || strings.Contains(post.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("POST fell through status=%d type=%q body=%q", post.Code, post.Header().Get("Content-Type"), post.Body.String())
	}
	get := httptest.NewRecorder()
	mux.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-document/retry-index", nil))
	if get.Code != http.StatusMethodNotAllowed || strings.Contains(get.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET fell through status=%d type=%q body=%q", get.Code, get.Header().Get("Content-Type"), get.Body.String())
	}
}

func TestKnowledgeHTTPAdapterUsesStrictContractsAndRedactsDocumentPath(t *testing.T) {
	t.Parallel()
	handler := New(Config{Knowledge: fakeKnowledge{}})
	principal := iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", OrganizationID: "org-1", Role: iam.WorkspaceAdmin}}}

	t.Run("accessible list needs no resource identifier", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/list-accessible", "", principal)
		body := assertKnowledgeEnvelope(t, recorder, http.StatusOK, "ok")
		if body.Total == nil || *body.Total != 1 || len(body.Data.([]any)) != 1 {
			t.Fatalf("accessible list contract = %s", recorder.Body.String())
		}
		recorder = serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/list-accessible?knowledgeBaseId=unused", "", principal)
		assertKnowledgeEnvelope(t, recorder, http.StatusBadRequest, "request.invalid")
	})

	t.Run("accessible list rejects invalid pagination", func(t *testing.T) {
		for _, query := range []string{"page=0", "size=101", "workspaceId=workspace-1&page=0", "workspaceId=workspace-1&size=101"} {
			assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/list-accessible?"+query, "", principal), http.StatusBadRequest, "request.invalid")
		}
	})

	t.Run("workspace discovery forwards scope before pagination", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/list-accessible?workspaceId=workspace-1&page=2&size=1", "", principal)
		body := assertKnowledgeEnvelope(t, recorder, http.StatusOK, "ok")
		items := body.Data.([]any)
		if body.Total == nil || *body.Total != 3 || len(items) != 1 || items[0].(map[string]any)["id"] != "workspace-1-shared" {
			t.Fatalf("scoped discovery contract = %s", recorder.Body.String())
		}
		recorder = serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-base/list-accessible?workspaceId=workspace-other", "", principal)
		assertKnowledgeEnvelope(t, recorder, http.StatusForbidden, "knowledge.forbidden")
		for _, target := range []string{
			"/api/v1/knowledge-base/list-accessible?workspaceId=",
			"/api/v1/knowledge-base/list-accessible?workspaceId=workspace-1&workspaceId=workspace-2",
		} {
			assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodGet, target, "", principal), http.StatusBadRequest, "request.invalid")
		}
	})

	t.Run("resource lists keep their endpoint-specific identifiers", func(t *testing.T) {
		for _, target := range []string{
			"/api/v1/knowledge-base/list-workspace",
			"/api/v1/knowledge-folder/list",
			"/api/v1/knowledge-document/list",
		} {
			recorder := serveKnowledge(handler, http.MethodGet, target, "", principal)
			assertKnowledgeEnvelope(t, recorder, http.StatusBadRequest, "request.invalid")
		}
	})

	t.Run("list uses exact total and projects folder without persistence path", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-document/list?knowledgeBaseId=kb-1&page=1&size=1", "", principal)
		body := assertKnowledgeEnvelope(t, recorder, http.StatusOK, "ok")
		if body.Total == nil || *body.Total != 2 || strings.Contains(recorder.Body.String(), "private/a.md") {
			t.Fatalf("list contract = %s", recorder.Body.String())
		}
		items := body.Data.([]any)
		if len(items) != 1 || items[0].(map[string]any)["folderPath"] != "private" {
			t.Fatalf("list folder projection = %#v", items)
		}
		if _, exposed := items[0].(map[string]any)["path"]; exposed {
			t.Fatalf("list exposed persistence path field = %#v", items[0])
		}
	})

	t.Run("detail reuses the flat public document projection", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-document/get?knowledgeBaseId=kb-1&documentId=doc-1", "", principal)
		body := assertKnowledgeEnvelope(t, recorder, http.StatusOK, "ok")
		detail := body.Data.(map[string]any)
		if detail["id"] != "doc-1" || detail["folderPath"] != "private" || detail["content"] != "body" || detail["canManage"] != true {
			t.Fatalf("detail projection = %#v", detail)
		}
		if _, nested := detail["document"]; nested {
			t.Fatalf("detail nested the public document projection = %#v", detail)
		}
		if _, exposed := detail["path"]; exposed {
			t.Fatalf("detail exposed persistence path field = %#v", detail)
		}
	})

	t.Run("unknown query and unknown JSON field are rejected", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-document/get?knowledgeBaseId=kb-1&documentId=doc-1&path=leak", "", principal)
		assertKnowledgeEnvelope(t, recorder, http.StatusBadRequest, "request.invalid")
		recorder = serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-document/save-draft", `{"knowledgeBaseId":"kb-1","title":"Title","content":"body","expectedDraftRevision":0,"path":"forbidden"}`, principal)
		assertKnowledgeEnvelope(t, recorder, http.StatusBadRequest, "request.invalid")
	})

	t.Run("document creation resolves a stable destination folder identity", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-document/save-draft", `{"knowledgeBaseId":"kb-1","destinationFolderId":"folder-1","title":"Title","content":"body","expectedDraftRevision":0}`, principal)
		assertKnowledgeEnvelope(t, recorder, http.StatusCreated, "ok")
	})

	t.Run("content is the explicit binary exception while errors remain envelopes", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodGet, "/api/v1/knowledge-document/content?knowledgeBaseId=kb-1&documentId=asset-1", "", principal)
		if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "text/plain" || recorder.Body.String() != "asset" {
			t.Fatalf("binary content = status:%d headers:%v body:%q", recorder.Code, recorder.Header(), recorder.Body.String())
		}
	})

	t.Run("search uses page and size with an exact governed total", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-base/search", `{"query":"design","page":2,"size":1}`, principal)
		body := assertKnowledgeEnvelope(t, recorder, http.StatusOK, "ok")
		if body.Total == nil || *body.Total != 3 || len(body.Data.([]any)) != 1 {
			t.Fatalf("search contract = %s", recorder.Body.String())
		}
	})
	t.Run("search can be scoped to one authorized base", func(t *testing.T) {
		recorder := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-base/search", `{"knowledgeBaseId":"kb-1","query":"design","page":1,"size":20}`, principal)
		body := assertKnowledgeEnvelope(t, recorder, http.StatusOK, "ok")
		if body.Total == nil || *body.Total != 1 || len(body.Data.([]any)) != 1 {
			t.Fatalf("scoped search contract = %s", recorder.Body.String())
		}
	})
}

type knowledgeEnvelope struct {
	Code  string `json:"code"`
	Info  string `json:"info"`
	Data  any    `json:"data"`
	Total *int   `json:"total"`
}

type retryKnowledge struct{ fakeKnowledge }

func (retryKnowledge) RetryWorkspaceDocumentIndex(_ context.Context, _ domain.Principal, input domain.RetryDocumentIndexInput) (domain.DocumentRevision, error) {
	return domain.DocumentRevision{ID: input.ExpectedRevisionID}, nil
}

func serveKnowledge(handler http.Handler, method, target, body string, principal iam.Principal) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request = request.WithContext(iam.WithPrincipal(request.Context(), principal))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}
func assertKnowledgeEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) knowledgeEnvelope {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status=%d want=%d body=%s", recorder.Code, status, recorder.Body.String())
	}
	var value knowledgeEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if value.Code != code {
		t.Fatalf("code=%s want=%s body=%s", value.Code, code, recorder.Body.String())
	}
	return value
}

// fakeKnowledge is a system-boundary test double; its results are fixed
// literals so adapter tests verify only the observable HTTP contract.
type fakeKnowledge struct{}

func (fakeKnowledge) CreateKnowledgeBase(context.Context, domain.Principal, domain.CreateKnowledgeBaseRequest) (domain.KnowledgeBase, error) {
	return domain.KnowledgeBase{ID: "kb-created"}, nil
}
func (fakeKnowledge) ListWorkspace(context.Context, domain.Principal, string) ([]domain.KnowledgeBase, error) {
	return []domain.KnowledgeBase{{ID: "kb-1"}}, nil
}
func (fakeKnowledge) GetDetail(context.Context, domain.Principal, string) (domain.Detail, error) {
	return domain.Detail{KnowledgeBase: domain.KnowledgeBase{ID: "kb-1"}}, nil
}
func (fakeKnowledge) GetMetadata(context.Context, domain.Principal, string) (domain.Detail, error) {
	return domain.Detail{KnowledgeBase: domain.KnowledgeBase{ID: "kb-1"}}, nil
}
func (fakeKnowledge) ListAccessible(context.Context, domain.Principal) ([]domain.KnowledgeBase, error) {
	return []domain.KnowledgeBase{{ID: "kb-1"}}, nil
}
func (fakeKnowledge) ListAccessibleInWorkspace(_ context.Context, principal domain.Principal, workspaceID string) ([]domain.KnowledgeBase, error) {
	if workspaceID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, domain.ErrForbidden
	}
	return []domain.KnowledgeBase{{ID: workspaceID + "-owned"}, {ID: workspaceID + "-shared"}, {ID: workspaceID + "-public"}}, nil
}
func (fakeKnowledge) Search(context.Context, domain.Principal, string, int) ([]domain.SearchHit, error) {
	return []domain.SearchHit{{ChunkID: "chunk-a"}, {ChunkID: "chunk-b"}, {ChunkID: "chunk-c"}}, nil
}
func (fakeKnowledge) SearchInBase(_ context.Context, _ domain.Principal, knowledgeBaseID, _ string, _ int) ([]domain.SearchHit, error) {
	if knowledgeBaseID != "kb-1" {
		return nil, domain.ErrNotFound
	}
	return []domain.SearchHit{{KnowledgeBaseID: knowledgeBaseID, ChunkID: "chunk-a"}}, nil
}
func (fakeKnowledge) Archive(context.Context, domain.Principal, string) (domain.KnowledgeBase, error) {
	return domain.KnowledgeBase{ID: "kb-1"}, nil
}
func (fakeKnowledge) Purge(context.Context, domain.Principal, string) (domain.Tombstone, error) {
	return domain.Tombstone{KnowledgeBaseID: "kb-1"}, nil
}
func (fakeKnowledge) ListFolders(context.Context, domain.Principal, string) ([]domain.Folder, error) {
	return []domain.Folder{{ID: "folder-1", KnowledgeBaseID: "kb-1", Path: "private"}}, nil
}
func (fakeKnowledge) CreateFolder(context.Context, domain.Principal, domain.CreateFolderInput) (domain.Folder, error) {
	return domain.Folder{ID: "folder-1"}, nil
}
func (fakeKnowledge) MoveFolder(context.Context, domain.Principal, domain.MoveFolderInput) (domain.Folder, error) {
	return domain.Folder{ID: "folder-1"}, nil
}
func (fakeKnowledge) ArchiveFolder(context.Context, domain.Principal, domain.ArchiveFolderInput) error {
	return nil
}
func (fakeKnowledge) ListWorkspaceDocuments(context.Context, domain.Principal, string) ([]domain.DocumentSummary, error) {
	return []domain.DocumentSummary{{ID: "doc-1", KnowledgeBaseID: "kb-1", Path: "private/a.md", Title: "A"}, {ID: "asset-1", KnowledgeBaseID: "kb-1", Path: "private/b.txt", Title: "B"}}, nil
}
func (fakeKnowledge) ListWorkspaceDocumentsPage(_ context.Context, _ domain.Principal, _ string, page, size int) ([]domain.DocumentSummary, int, error) {
	values := []domain.DocumentSummary{{ID: "doc-1", KnowledgeBaseID: "kb-1", Path: "private/a.md", Title: "A"}, {ID: "asset-1", KnowledgeBaseID: "kb-1", Path: "private/b.txt", Title: "B"}}
	start := (page - 1) * size
	if start >= len(values) {
		return []domain.DocumentSummary{}, len(values), nil
	}
	return values[start:min(start+size, len(values))], len(values), nil
}
func (fakeKnowledge) GetWorkspaceDocument(context.Context, domain.Principal, string, string) (domain.DocumentDetail, error) {
	return domain.DocumentDetail{DocumentSummary: domain.DocumentSummary{ID: "doc-1", Path: "private/a.md", Title: "A"}, Content: "body", CanManage: true}, nil
}
func (fakeKnowledge) ListDocumentHistory(context.Context, domain.Principal, string, string) ([]domain.DocumentRevision, error) {
	return []domain.DocumentRevision{}, nil
}
func (fakeKnowledge) GetDocumentRevision(context.Context, domain.Principal, string, string, string) (domain.DocumentRevisionDetail, error) {
	return domain.DocumentRevisionDetail{}, nil
}
func (fakeKnowledge) SaveDocumentDraft(context.Context, domain.Principal, domain.SaveDocumentDraftInput) (domain.DocumentDetail, error) {
	return domain.DocumentDetail{DocumentSummary: domain.DocumentSummary{ID: "doc-new", Path: "private/new.md"}, CanManage: true}, nil
}
func (fakeKnowledge) MoveWorkspaceDocument(context.Context, domain.Principal, domain.MoveDocumentInput) (domain.DocumentDetail, error) {
	return domain.DocumentDetail{DocumentSummary: domain.DocumentSummary{ID: "doc-1", Path: "private/moved.md"}, CanManage: true}, nil
}
func (fakeKnowledge) ArchiveWorkspaceDocument(context.Context, domain.Principal, domain.ArchiveDocumentInput) error {
	return nil
}
func (fakeKnowledge) PublishWorkspaceDocument(context.Context, domain.Principal, domain.PublishDocumentInput) (domain.DocumentRevision, error) {
	return domain.DocumentRevision{ID: "rev-1"}, nil
}
func (fakeKnowledge) RestoreDocumentRevision(context.Context, domain.Principal, domain.RestoreDocumentInput) (domain.DocumentDetail, error) {
	return domain.DocumentDetail{}, nil
}
func (fakeKnowledge) CreateManualDocument(context.Context, domain.Principal, domain.CreateManualDocumentInput) (domain.BackendDocument, error) {
	return domain.BackendDocument{ID: "manual-1"}, nil
}
func (fakeKnowledge) GetManualDocument(context.Context, domain.Principal, string, string) (domain.ManualDocument, error) {
	return domain.ManualDocument{ID: "manual-1"}, nil
}
func (fakeKnowledge) UpdateManualDocument(context.Context, domain.Principal, domain.UpdateManualDocumentInput) (domain.BackendDocument, error) {
	return domain.BackendDocument{ID: "manual-1"}, nil
}
func (fakeKnowledge) UploadDocument(context.Context, domain.Principal, domain.UploadDocumentInput) (domain.BackendDocument, error) {
	return domain.BackendDocument{ID: "upload-1"}, nil
}
func (fakeKnowledge) GetAssetContent(context.Context, domain.Principal, string, string, string) (domain.AssetContent, error) {
	return domain.AssetContent{FileName: "asset.txt", ContentType: "text/plain", Content: []byte("asset")}, nil
}
func (fakeKnowledge) SaveGrant(context.Context, domain.Principal, domain.SaveGrantRequest) (domain.Grant, error) {
	return domain.Grant{ID: "grant-1"}, nil
}
func (fakeKnowledge) RevokeGrant(context.Context, domain.Principal, string, string) error { return nil }

func (fakeKnowledge) GetGraph(context.Context, domain.Principal, domain.GraphRequest) (domain.Graph, error) {
	return domain.Graph{Nodes: []domain.GraphNode{}, Edges: []domain.GraphEdge{}}, nil
}

func TestKnowledgeDocumentSaveHTTPContract(t *testing.T) {
	handler := New(Config{Knowledge: fakeKnowledge{}})
	principal := iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", OrganizationID: "org-1", Role: iam.WorkspaceAdmin}}}
	missing := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-document/save", `{"knowledgeBaseId":"kb-1","title":"Title","content":"body"}`, principal)
	assertKnowledgeEnvelope(t, missing, http.StatusBadRequest, "request.invalid")
	saved := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-document/save", `{"knowledgeBaseId":"kb-1","destinationFolderId":"folder-1","title":"Title","content":"body","expectedRevision":0}`, principal)
	assertKnowledgeEnvelope(t, saved, http.StatusCreated, "ok")
}
