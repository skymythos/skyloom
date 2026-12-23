package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type projectHTTPStub struct {
	*chatFilesStub
	requests []api.Request
	project  *api.Project
	err      error
}

func (s *projectHTTPStub) ProjectOperation(_ context.Context, p iam.Principal, q api.Request) (json.RawMessage, error) {
	if p.SubjectID != "user-1" {
		return nil, workspaceagent.ErrForbidden
	}
	s.requests = append(s.requests, q)
	if s.err != nil {
		return nil, s.err
	}
	if q.Operation == "project.get" && s.project != nil {
		raw, _ := json.Marshal(s.project)
		return raw, nil
	}
	if q.Operation == "project.memory.page" {
		return json.RawMessage(`{"items":[],"nextCursor":""}`), nil
	}
	if q.Operation == "project.list" {
		return json.RawMessage(`[]`), nil
	}
	return q.Value, nil
}

// 通过真实路由验证 owner 不来自请求体、创建幂等身份和跨空间请求在转发前被拒绝。
func TestChatProjectHTTPScopesCreationAndRejectsUnauthorizedWorkspace(t *testing.T) {
	stub := &projectHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	call := func(path, body, key string) *httptest.ResponseRecorder {
		r := authenticatedRequest(http.MethodPost, path, []byte(body))
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	body := `{"workspaceId":"w","name":"项目 A","instructions":"复用共享目录"}`
	for range 2 {
		w := call("/api/v1/chat/projects/create", body, "same-create")
		if w.Code != 200 {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
	}
	if len(stub.requests) != 2 || stub.requests[0].ProjectID != stub.requests[1].ProjectID {
		t.Fatal("创建重试改变身份")
	}
	var project api.Project
	_ = json.Unmarshal(stub.requests[0].Value, &project)
	if project.UserID != "user-1" || project.WorkspaceID != "w" || project.ID == "" || project.Kind != "project" || project.RootPath != "" {
		t.Fatalf("错误归属 %#v", project)
	}
	for _, test := range []struct {
		body, key string
		status    int
	}{
		{`{"workspaceId":"other","name":"x"}`, "k", http.StatusForbidden},
		{body, "", http.StatusBadRequest},
		{`{"workspaceId":"w","name":"x","userId":"victim"}`, "k", http.StatusBadRequest},
		{`{"workspaceId":"w","name":"x","rootPath":"/tmp/forged"}`, "k", http.StatusBadRequest},
	} {
		w := call("/api/v1/chat/projects/create", test.body, test.key)
		if w.Code != test.status {
			t.Fatalf("拒绝=%d %s", w.Code, w.Body.String())
		}
	}
	if len(stub.requests) != 2 {
		t.Fatal("未授权请求被转发")
	}
}

func TestChatProjectHTTPPreservesCASAndCursorPage(t *testing.T) {
	stub := &projectHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	r := authenticatedRequest(http.MethodGet, "/api/v1/chat/projects/memories?workspaceId=w&projectId=p&query=release&size=1&cursor=00000000-0000-0000-0000-000000000020", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var envelope struct {
		Data struct {
			Items      []json.RawMessage
			NextCursor *string
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &envelope) != nil || envelope.Data.Items == nil || envelope.Data.NextCursor == nil {
		t.Fatalf("list %s", w.Body.String())
	}
	var pageQuery projectmemory.PageQuery
	if json.Unmarshal(stub.requests[0].Value, &pageQuery) != nil || stub.requests[0].ProjectID != "p" || stub.requests[0].Operation != "project.memory.page" || pageQuery.Size != 1 || pageQuery.Query != "release" || pageQuery.Cursor != "00000000-0000-0000-0000-000000000020" {
		t.Fatal("管理查询没有完整转发范围和分页条件")
	}
	stub.err = workspaceagent.ErrConflict
	r = authenticatedRequest(http.MethodPost, "/api/v1/chat/projects/memory/upsert", []byte(`{"workspaceId":"w","projectId":"p","id":"m","title":"决定","content":"保留来源","expectedRevision":7}`))
	r.Header.Set("Idempotency-Key", "edit")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 409 || stub.requests[1].ExpectedRevision != 7 {
		t.Fatalf("CAS %d %s", w.Code, w.Body.String())
	}
}

func TestProjectIDTraversesPrepareAndSendHTTP(t *testing.T) {
	stub := &chatFilesStub{}
	handler := New(Services{Chat: stub})
	for _, path := range []string{"conversation-prepare", "send"} {
		r := authenticatedRequest(http.MethodPost, "/api/v1/chat/"+path, []byte(`{"workspaceId":"w","projectId":"p","text":"实现"}`))
		if path == "conversation-prepare" {
			r = authenticatedRequest(http.MethodPost, "/api/v1/chat/"+path, []byte(`{"workspaceId":"w","projectId":"p"}`))
		}
		r.Header.Set("Idempotency-Key", path)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 && w.Code != 202 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if stub.prepareRequest.ProjectID != "p" || stub.submitRequest.ProjectID != "p" {
		t.Fatal("ProjectID 未透传")
	}
}

func TestChatProjectHTTPLocalDirectoriesSemantics(t *testing.T) {
	stub := &projectHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	send := func(path, body, key string) *httptest.ResponseRecorder {
		r := authenticatedRequest(http.MethodPost, path, []byte(body))
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	w := send("/api/v1/chat/projects/create", `{"workspaceId":"w","name":"L","localDirectories":[{"id":"d1","path":"/Users/a/repo","label":"repo"}]}`, "lc-c")
	if w.Code != http.StatusOK {
		t.Fatalf("create failed: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(string(stub.requests[0].Value), `"localDirectories"`) {
		t.Fatalf("create missing localDirectories: %s", stub.requests[0].Value)
	}

	w = send("/api/v1/chat/projects/update", `{"workspaceId":"w","projectId":"p","name":"L2","expectedRevision":1}`, "lc-u-omit")
	if w.Code != http.StatusOK {
		t.Fatalf("update omit failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(string(stub.requests[1].Value), `"localDirectories"`) {
		t.Fatalf("update omit must not emit localDirectories: %s", stub.requests[1].Value)
	}

	w = send("/api/v1/chat/projects/update", `{"workspaceId":"w","projectId":"p","name":"L2","expectedRevision":2,"localDirectories":[]}`, "lc-u-clear")
	if w.Code != http.StatusOK {
		t.Fatalf("update clear failed: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(string(stub.requests[2].Value), `"localDirectories":[]`) {
		t.Fatalf("update clear must emit empty localDirectories array: %s", stub.requests[2].Value)
	}
}

type stubProjectMemoryHistoryService struct {
	historyPage projectmemory.HistoryPage
	restored    api.ProjectMemory
	err         error
	lastScope   projectmemory.Scope
	lastID      string
	lastSize    int
	lastRev     uint64
	lastExp     uint64
	lastKey     string
}

func (s *stubProjectMemoryHistoryService) HistoryProjectMemory(_ context.Context, scope projectmemory.Scope, id, _ string, size int) (projectmemory.HistoryPage, error) {
	s.lastScope, s.lastID, s.lastSize = scope, id, size
	if s.err != nil {
		return projectmemory.HistoryPage{}, s.err
	}
	return s.historyPage, nil
}

func (s *stubProjectMemoryHistoryService) RestoreProjectMemory(_ context.Context, scope projectmemory.Scope, id string, revision, expectedRevision uint64, key string) (api.ProjectMemory, error) {
	s.lastScope, s.lastID, s.lastRev, s.lastExp, s.lastKey = scope, id, revision, expectedRevision, key
	if s.err != nil {
		return api.ProjectMemory{}, s.err
	}
	return s.restored, nil
}

func TestChatProjectMemoryHistoryAndRestoreHTTP(t *testing.T) {
	stub := &projectHTTPStub{
		chatFilesStub: &chatFilesStub{},
		project:       &api.Project{ID: "p", WorkspaceID: "w", UserID: "user-1"},
	}
	historySvc := &stubProjectMemoryHistoryService{
		historyPage: projectmemory.HistoryPage{
			Items:      []projectmemory.HistoryEntry{{ID: "v1", Revision: 1, Title: "标题", Content: "初版", Event: "ADD"}},
			NextCursor: "",
		},
		restored: api.ProjectMemory{ID: "m1", ProjectID: "p", Title: "标题", Content: "初版", Revision: 3},
	}
	handler := New(Services{Chat: stub, ProjectMemoryHistory: historySvc})

	// Reject out-of-range size (> 32).
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, authenticatedRequest(http.MethodGet, "/api/v1/chat/projects/memory/history?workspaceId=w&projectId=p&memoryId=m1&size=33", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for size=33, got %d %s", w.Code, w.Body.String())
	}

	// History succeeds with project ownership verified.
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, authenticatedRequest(http.MethodGet, "/api/v1/chat/projects/memory/history?workspaceId=w&projectId=p&memoryId=m1&size=10", nil))
	if w.Code != http.StatusOK || historySvc.lastScope.UserID != "user-1" || historySvc.lastScope.ProjectID != "p" || historySvc.lastID != "m1" || historySvc.lastSize != 10 {
		t.Fatalf("history = %d %s (svc=%+v)", w.Code, w.Body.String(), historySvc)
	}

	// Restore succeeds when project is active and returns 409 on conflict.
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/projects/memory/restore", []byte(`{"workspaceId":"w","projectId":"p","id":"m1","revision":1,"expectedRevision":2}`))
	r.Header.Set("Idempotency-Key", "restore-k1")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK || historySvc.lastRev != 1 || historySvc.lastExp != 2 || historySvc.lastKey != "restore-k1" {
		t.Fatalf("restore = %d %s (svc=%+v)", w.Code, w.Body.String(), historySvc)
	}

	historySvc.err = projectmemory.ErrConflict
	r = authenticatedRequest(http.MethodPost, "/api/v1/chat/projects/memory/restore", []byte(`{"workspaceId":"w","projectId":"p","id":"m1","revision":1,"expectedRevision":2}`))
	r.Header.Set("Idempotency-Key", "restore-k2")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on restore conflict, got %d %s", w.Code, w.Body.String())
	}

	// Archived project rejects restore while still allowing read-only history.
	historySvc.err = nil
	stub.project.Archived = true
	r = authenticatedRequest(http.MethodPost, "/api/v1/chat/projects/memory/restore", []byte(`{"workspaceId":"w","projectId":"p","id":"m1","revision":1,"expectedRevision":2}`))
	r.Header.Set("Idempotency-Key", "restore-arch")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on archived project restore, got %d %s", w.Code, w.Body.String())
	}
}
