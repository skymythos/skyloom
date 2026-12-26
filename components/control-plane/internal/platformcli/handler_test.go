package platformcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

type fakePrincipalResolver struct {
	byID map[string]iam.Principal
	err  error
}

func (f fakePrincipalResolver) ResolveActivePrincipal(_ context.Context, subjectID string) (iam.Principal, error) {
	if f.err != nil {
		return iam.Principal{}, f.err
	}
	p, ok := f.byID[subjectID]
	if !ok {
		return iam.Principal{}, iam.ErrForbidden
	}
	return p, nil
}

type fakeCipher struct{}

func (fakeCipher) Version() string { return "v1" }
func (fakeCipher) Wrap(_ context.Context, raw, _ []byte) (string, error) {
	return "enc:" + string(raw), nil
}
func (fakeCipher) Unwrap(_ context.Context, _, sealed string, _ []byte) ([]byte, error) {
	return []byte(strings.TrimPrefix(sealed, "enc:")), nil
}

type fakeKnowledgeBackend struct {
	sources map[string][]byte
	hits    []knowledge.BackendSearchHit
}

func newFakeKnowledgeBackend() *fakeKnowledgeBackend {
	return &fakeKnowledgeBackend{sources: map[string][]byte{}}
}

func (f *fakeKnowledgeBackend) CreateDraft(_ context.Context, target knowledge.BackendTarget, _ knowledge.CreateDraftRequest) (knowledge.BackendKnowledgeBase, error) {
	return knowledge.BackendKnowledgeBase{ID: "kb-" + target.KnowledgeBaseID}, nil
}
func (f *fakeKnowledgeBackend) CreateManualDocument(_ context.Context, _ knowledge.BackendTarget, _ string, _ knowledge.CreateManualDocumentRequest) (knowledge.BackendDocument, error) {
	return knowledge.BackendDocument{}, nil
}
func (f *fakeKnowledgeBackend) UpdateManualDocument(_ context.Context, _ knowledge.BackendTarget, _ string, _ knowledge.CreateManualDocumentRequest) (knowledge.BackendDocument, error) {
	return knowledge.BackendDocument{}, nil
}
func (f *fakeKnowledgeBackend) ReadDocumentContent(context.Context, knowledge.BackendTarget, string) (string, error) {
	return "", nil
}
func (f *fakeKnowledgeBackend) ListDocuments(context.Context, knowledge.BackendTarget, string) ([]knowledge.BackendDocument, error) {
	return nil, nil
}
func (f *fakeKnowledgeBackend) UploadDocument(context.Context, knowledge.BackendTarget, string, knowledge.UploadDocumentRequest) (knowledge.BackendDocument, error) {
	return knowledge.BackendDocument{}, nil
}
func (f *fakeKnowledgeBackend) StartRelease(context.Context, knowledge.BackendTarget, string) (knowledge.BackendReleaseOperation, error) {
	return knowledge.BackendReleaseOperation{}, nil
}
func (f *fakeKnowledgeBackend) GetReleaseOperation(context.Context, knowledge.BackendTarget, string) (knowledge.BackendReleaseOperation, error) {
	return knowledge.BackendReleaseOperation{}, nil
}
func (f *fakeKnowledgeBackend) DeleteKnowledgeBase(context.Context, knowledge.BackendTarget, string) error {
	return nil
}
func (f *fakeKnowledgeBackend) Search(context.Context, knowledge.BackendTarget, string, string, int) ([]knowledge.BackendSearchHit, error) {
	return slices.Clone(f.hits), nil
}
func (f *fakeKnowledgeBackend) StoreDocumentSource(_ context.Context, target knowledge.BackendTarget, documentID, sourceID, name string, content []byte, contentType string) (knowledge.BackendSource, error) {
	key := "org/" + target.OrganizationID + "/knowledge/" + documentID + "/" + sourceID + "/" + name
	f.sources[key] = append([]byte(nil), content...)
	sum := sha256.Sum256(content)
	return knowledge.BackendSource{ObjectKey: key, SHA256: hex.EncodeToString(sum[:]), ContentType: contentType}, nil
}
func (f *fakeKnowledgeBackend) ReadDocumentSource(_ context.Context, _ knowledge.BackendTarget, source knowledge.BackendSource) ([]byte, error) {
	return append([]byte(nil), f.sources[source.ObjectKey]...), nil
}
func (f *fakeKnowledgeBackend) PublishDocumentRevision(_ context.Context, _ knowledge.BackendTarget, _, docID, revID, _, _ string, _ knowledge.BackendSource) (knowledge.BackendPublishedRevision, error) {
	return knowledge.BackendPublishedRevision{DocumentID: docID, VersionID: revID, Status: "ready"}, nil
}
func (f *fakeKnowledgeBackend) GetDocumentRevisionStatus(_ context.Context, _ knowledge.BackendTarget, docID, revID string) (knowledge.BackendPublishedRevision, error) {
	return knowledge.BackendPublishedRevision{DocumentID: docID, VersionID: revID, Status: "ready"}, nil
}
func (f *fakeKnowledgeBackend) DeleteDocumentRevision(context.Context, knowledge.BackendTarget, string, string) error {
	return nil
}

type fakeProjectResolver struct {
	lastMachine string
	lastSet     bool
}

func (f *fakeProjectResolver) ResolveProjectTools(ctx context.Context, principal iam.Principal, turn workspaceagent.Turn) ([]agentruntime.RuntimeTool, string, error) {
	f.lastMachine, f.lastSet = executionenvironment.Selected(ctx)
	if !principal.CanAccessWorkspace(turn.WorkspaceID) {
		return nil, "", workspaceagent.ErrForbidden
	}
	defs := []agentruntime.RuntimeToolDefinition{
		{
			Kind:           agentruntime.RuntimeToolQuery,
			Name:           "project_lookup",
			Version:        "v1",
			Description:    "lookup",
			InputSchema:    json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"additionalProperties":false}`),
			OutputSchema:   json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"},"items":{"type":"array"},"total":{"type":"integer"}},"additionalProperties":false}`),
			Timeout:        time.Second,
			MaxOutputBytes: 64 << 10,
		},
		{
			Kind:           agentruntime.RuntimeToolQuery,
			Name:           "project_repositories",
			Version:        "v1",
			Description:    "repos",
			InputSchema:    json.RawMessage(`{"type":"object","properties":{"projectId":{"type":"string"}},"additionalProperties":false}`),
			OutputSchema:   json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"},"project":{"type":"object"},"repositories":{"type":"array"},"truncated":{"type":"boolean"}},"additionalProperties":false}`),
			Timeout:        time.Second,
			MaxOutputBytes: 64 << 10,
		},
	}
	tools, err := agentruntime.NewRuntimeTools(defs, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		m, set := executionenvironment.Selected(callCtx)
		f.lastMachine, f.lastSet = m, set
		if call.Name == "project_lookup__v1" {
			return json.RawMessage(`{"status":"matched","items":[{"id":"proj-1","name":"demo"}],"total":1}`), nil
		}
		return json.RawMessage(`{"status":"matched","project":{"id":"proj-1"},"repositories":[{"path":"repo-a"}],"truncated":false}`), nil
	}))
	return tools, "", err
}

func newTestFixture(t *testing.T) (*Handler, *Signer, *knowledge.Service, *knowledgetest.MemoryRepository, *fakeKnowledgeBackend, *fakeProjectResolver) {
	t.Helper()
	signer, err := NewSigner([]byte(strings.Repeat("s", 32)))
	if err != nil {
		t.Fatal(err)
	}
	repo := knowledgetest.NewMemoryRepository()
	backend := newFakeKnowledgeBackend()
	kbSvc, err := knowledge.New(knowledge.Config{Repository: repo, Backend: backend, Cipher: fakeCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	sys := knowledge.Principal{SubjectID: "sys", OrganizationIDs: []string{"org-1"}, SystemAdmin: true, WorkspaceOrganizations: map[string]string{"ws-1": "org-1"}}
	if _, err := kbSvc.ConfigureOrganizationRuntime(t.Context(), sys, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-1", BaseURL: "https://lightrag.invalid", APIKey: "k"}); err != nil {
		t.Fatal(err)
	}

	userA := iam.Principal{
		SubjectID:     "user-a",
		Status:        iam.UserActive,
		WorkspaceIDs:  []string{"ws-1"},
		Organizations: []iam.Organization{{ID: "org-1"}},
		Memberships:   []iam.Membership{{OrganizationID: "org-1", WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	queryAuth, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: "workspace_tasks", Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	_ = queryAuth
	queryReg, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{
		Definition: workspaceagent.QueryToolDefinition{
			Name: "workspace_tasks", Version: "v1", Description: "list",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["tasks","count"],"properties":{"tasks":{"type":"array"},"count":{"type":"integer"}},"additionalProperties":false}`),
			Timeout:      time.Second, MaxOutputBytes: 64 << 10,
		},
		Executor: workspaceagent.QueryToolExecutorFunc(func(_ context.Context, call workspaceagent.QueryToolCall) (json.RawMessage, error) {
			return json.Marshal(map[string]any{"tasks": []map[string]string{{"id": "task-1", "workspaceId": call.WorkspaceID}}, "count": 1})
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	projects := &fakeProjectResolver{}
	h, err := New(Config{
		Signer:             signer,
		Principals:         fakePrincipalResolver{byID: map[string]iam.Principal{"user-a": userA}},
		Knowledge:          kbSvc,
		WorkspaceKnowledge: &workspaceagent.KnowledgeTools{Service: kbSvc},
		QueryTools:         queryReg,
		Projects:           projects,
		Logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, signer, kbSvc, repo, backend, projects
}

func doPOST(t *testing.T, h http.Handler, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, BasePath+path, bytes.NewBufferString(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSignerValidationAndTampering(t *testing.T) {
	if _, err := NewSigner([]byte("short")); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for short key, got %v", err)
	}
	if _, err := New(Config{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for empty config, got %v", err)
	}
	signer, _ := NewSigner([]byte(strings.Repeat("a", 32)))
	now := time.Unix(1000, 0).UTC()
	signer.now = func() time.Time { return now }
	tok, err := signer.Sign(Claims{SubjectID: "u1", WorkspaceID: "ws-1", ScopeKind: ScopeTask, ExecutionID: "t1"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signer.Verify(tok); err != nil {
		t.Fatalf("verify valid: %v", err)
	}
	if _, err := signer.Verify(tok + "x"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected tampered rejection, got %v", err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := signer.Verify(tok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected expired rejection, got %v", err)
	}
}

func TestHandlerAuthAndExecutionVerification(t *testing.T) {
	h, signer, _, _, _, _ := newTestFixture(t)
	if rec := doPOST(t, h, "/tasks/list", "", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status=%d", rec.Code)
	}
	badWS, _ := signer.Sign(Claims{SubjectID: "user-a", WorkspaceID: "ws-other", ScopeKind: ScopeManagedRun, ExecutionID: "r1"}, time.Minute)
	if rec := doPOST(t, h, "/tasks/list", badWS, `{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong workspace status=%d", rec.Code)
	}
	h.cfg.VerifyExecution = func(context.Context, Claims) error { return errors.New("cancelled") }
	tok, _ := signer.Sign(Claims{SubjectID: "user-a", WorkspaceID: "ws-1", ScopeKind: ScopeTask, ExecutionID: "t1"}, time.Minute)
	if rec := doPOST(t, h, "/tasks/list", tok, `{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("inactive execution status=%d", rec.Code)
	}
}

func TestHandlerKnowledgeRecallReportHookAndWorkspaceDocs(t *testing.T) {
	h, signer, kbSvc, repo, backend, _ := newTestFixture(t)
	kbActor := knowledge.Principal{SubjectID: "user-a", OrganizationIDs: []string{"org-1"}, WorkspaceIDs: []string{"ws-1"}, WorkspaceAdminIDs: []string{"ws-1"}, WorkspaceOrganizations: map[string]string{"ws-1": "org-1"}}
	wsBase, err := kbSvc.CreateKnowledgeBase(t.Context(), kbActor, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "ws-1", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	selfBase, err := kbSvc.CreateKnowledgeBase(t.Context(), kbActor, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "ws-1", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Personal"})
	if err != nil {
		t.Fatal(err)
	}
	selfBase.Scope = knowledge.KnowledgeScopeSelf
	selfBase.OwnerSubjectID = "user-a"
	if err := repo.UpdateKnowledgeBase(t.Context(), selfBase, selfBase.Revision); err != nil {
		t.Fatal(err)
	}
	doc, err := kbSvc.SaveDocument(t.Context(), kbActor, knowledge.SaveDocumentInput{KnowledgeBaseID: wsBase.ID, Path: "guide.md", Title: "Guide", Content: "deploy guide", ContentType: "text/markdown"})
	if err != nil {
		t.Fatal(err)
	}
	backend.hits = []knowledge.BackendSearchHit{{DocumentID: doc.ID, ChunkID: "c1", Content: "deploy guide", Score: 0.9, Metadata: map[string]any{"indexVersion": doc.CurrentRevisionID}}}

	unboundTok, _ := signer.Sign(Claims{SubjectID: "user-a", WorkspaceID: "ws-1", ScopeKind: ScopeManagedRun, ExecutionID: "run-1"}, time.Minute)
	if rec := doPOST(t, h, "/knowledge/recall", unboundTok, `{"query":"deploy"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound recall expected 403, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doPOST(t, h, "/knowledge/bases/list", unboundTok, `{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound bases/list expected 403, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doPOST(t, h, "/knowledge/documents/save", unboundTok, `{"knowledgeBaseId":"`+wsBase.ID+`","path":"new.md","title":"New","content":"hello","expectedRevision":0}`); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound documents/save expected 403, got %d body=%s", rec.Code, rec.Body.String())
	}

	boundTok, _ := signer.Sign(Claims{SubjectID: "user-a", OrganizationID: "org-1", WorkspaceID: "ws-1", ScopeKind: ScopeTask, ExecutionID: "task-1", KnowledgePolicyID: "pol-1", KnowledgeBaseIDs: []string{wsBase.ID}}, time.Minute)
	rec := doPOST(t, h, "/knowledge/bases/list", boundTok, `{}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), wsBase.ID) || strings.Contains(rec.Body.String(), selfBase.ID) {
		t.Fatalf("bases list unexpected: %d %s", rec.Code, rec.Body.String())
	}
	rec = doPOST(t, h, "/knowledge/documents/list", boundTok, `{"knowledgeBaseId":"`+selfBase.ID+`"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unbound self base, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doPOST(t, h, "/knowledge/documents/save", boundTok, `{"knowledgeBaseId":"`+wsBase.ID+`","path":"new.md","title":"New","content":"hello","expectedRevision":0}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("save failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doPOST(t, h, "/knowledge/recall", boundTok, `{"query":"deploy","limit":5}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("recall failed: %d %s", rec.Code, rec.Body.String())
	}
	var recalled knowledge.TaskRecallResult
	if err := json.Unmarshal(rec.Body.Bytes(), &recalled); err != nil || recalled.EvidenceID == "" || len(recalled.Hits) != 1 {
		t.Fatalf("unexpected recall result: %s err=%v", rec.Body.String(), err)
	}
	// report 拒绝未知字段（防止回传正文）
	if bad := doPOST(t, h, "/knowledge/report", boundTok, `{"reportId":"r1","evidenceId":"`+recalled.EvidenceID+`","helpfulness":"helpful","uses":[],"answer":"leak"}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown field, got %d", bad.Code)
	}
	okReport := `{"reportId":"r1","evidenceId":"` + recalled.EvidenceID + `","helpfulness":"helpful","uses":[{"knowledgeBaseId":"` + wsBase.ID + `","documentId":"` + doc.ID + `","revisionId":"` + doc.CurrentRevisionID + `","chunkId":"c1","usage":"cited"}],"issueCodes":[]}`
	if rep := doPOST(t, h, "/knowledge/report", boundTok, okReport); rep.Code != http.StatusAccepted {
		t.Fatalf("report failed: %d %s", rep.Code, rep.Body.String())
	}
	if hk := doPOST(t, h, "/knowledge/hook", boundTok, `{"eventId":"e1","workNodeId":"n1","attempt":1,"phase":"worknode.complete","outcome":"completed"}`); hk.Code != http.StatusAccepted {
		t.Fatalf("hook failed: %d %s", hk.Code, hk.Body.String())
	}
}

func TestHandlerTasksAndProjectsPinPlatformMachine(t *testing.T) {
	h, signer, _, _, _, projects := newTestFixture(t)
	tok, _ := signer.Sign(Claims{SubjectID: "user-a", WorkspaceID: "ws-1", ScopeKind: ScopeManagedRun, ExecutionID: "run-1"}, time.Minute)

	tasksRec := doPOST(t, h, "/tasks/list", tok, "")
	if tasksRec.Code != http.StatusOK || !strings.Contains(tasksRec.Body.String(), "task-1") {
		t.Fatalf("tasks list failed: %d %s", tasksRec.Code, tasksRec.Body.String())
	}

	projRec := doPOST(t, h, "/projects/lookup", tok, `{"query":"demo"}`)
	if projRec.Code != http.StatusOK || !strings.Contains(projRec.Body.String(), "proj-1") {
		t.Fatalf("projects lookup failed: %d %s", projRec.Code, projRec.Body.String())
	}
	if !projects.lastSet || projects.lastMachine != "" {
		t.Fatalf("expected platform machine pinned to empty, got set=%v machine=%q", projects.lastSet, projects.lastMachine)
	}

	repoRec := doPOST(t, h, "/projects/repositories", tok, `{"projectId":"proj-1"}`)
	if repoRec.Code != http.StatusOK || !strings.Contains(repoRec.Body.String(), "repo-a") {
		t.Fatalf("projects repositories failed: %d %s", repoRec.Code, repoRec.Body.String())
	}
}

func TestHandlerDocumentsGetListAndErrorPaths(t *testing.T) {
	h, signer, kbSvc, _, _, _ := newTestFixture(t)
	kbActor := knowledge.Principal{SubjectID: "user-a", OrganizationIDs: []string{"org-1"}, WorkspaceIDs: []string{"ws-1"}, WorkspaceAdminIDs: []string{"ws-1"}, WorkspaceOrganizations: map[string]string{"ws-1": "org-1"}}
	wsBase, err := kbSvc.CreateKnowledgeBase(t.Context(), kbActor, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "ws-1", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Docs"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := kbSvc.SaveDocument(t.Context(), kbActor, knowledge.SaveDocumentInput{KnowledgeBaseID: wsBase.ID, Path: "a.md", Title: "A", Content: "body-a", ContentType: "text/markdown"})
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := signer.Sign(Claims{SubjectID: "user-a", OrganizationID: "org-1", WorkspaceID: "ws-1", ScopeKind: ScopeTask, ExecutionID: "task-1", KnowledgePolicyID: "pol-1", KnowledgeBaseIDs: []string{wsBase.ID}}, time.Minute)

	listRec := doPOST(t, h, "/knowledge/documents/list", tok, `{"knowledgeBaseId":"`+wsBase.ID+`","query":"a.md"}`)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), doc.ID) {
		t.Fatalf("documents list failed: %d %s", listRec.Code, listRec.Body.String())
	}
	getRec := doPOST(t, h, "/knowledge/documents/get", tok, `{"knowledgeBaseId":"`+wsBase.ID+`","documentId":"`+doc.ID+`"}`)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), "body-a") {
		t.Fatalf("document get failed: %d %s", getRec.Code, getRec.Body.String())
	}

	// 非法 JSON 与未绑定/错误分支
	if bad := doPOST(t, h, "/knowledge/recall", tok, `{bad`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid recall json, got %d", bad.Code)
	}
	if bad := doPOST(t, h, "/knowledge/recall", tok, `{"query":""}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty query, got %d", bad.Code)
	}
	if bad := doPOST(t, h, "/knowledge/hook", tok, `{"eventId":""}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid hook, got %d", bad.Code)
	}
	if bad := doPOST(t, h, "/knowledge/documents/list", tok, `{bad`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid json, got %d", bad.Code)
	}
	if bad := doPOST(t, h, "/tasks/list", tok, `{bad`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid tasks json, got %d", bad.Code)
	}
	if bad := doPOST(t, h, "/projects/lookup", tok, `{bad`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid projects json, got %d", bad.Code)
	}
	unbound, _ := signer.Sign(Claims{SubjectID: "user-a", WorkspaceID: "ws-1", ScopeKind: ScopeManagedRun, ExecutionID: "r1"}, time.Minute)
	if unb := doPOST(t, h, "/knowledge/report", unbound, `{}`); unb.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unbound report, got %d", unb.Code)
	}
	if unb := doPOST(t, h, "/knowledge/hook", unbound, `{}`); unb.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unbound hook, got %d", unb.Code)
	}

	// Sign 边界与错误映射
	if _, err := signer.Sign(Claims{SubjectID: "", WorkspaceID: "ws-1", ScopeKind: ScopeTask, ExecutionID: "t1"}, time.Minute); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for empty subject, got %v", err)
	}
	if _, err := signer.Sign(Claims{SubjectID: "u1", WorkspaceID: "ws-1", ScopeKind: "other", ExecutionID: "t1"}, time.Minute); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for bad scope, got %v", err)
	}
	if status, _ := mapKnowledgeError(knowledge.ErrForbidden); status != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", status)
	}
	if status, _ := mapKnowledgeError(knowledge.ErrNotFound); status != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", status)
	}
	if status, _ := mapKnowledgeError(knowledge.ErrConflict); status != http.StatusConflict {
		t.Fatalf("expected 409, got %d", status)
	}
	if status := mapToolErrorStatus(workspaceagent.ErrInvalid); status != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", status)
	}
	if status := mapToolErrorStatus(workspaceagent.ErrForbidden); status != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", status)
	}
	if status := mapToolErrorStatus(workspaceagent.ErrAgentServerUnavailable); status != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", status)
	}

	// 服务缺失时返回 503
	emptyHandler, err := New(Config{Signer: signer, Principals: h.cfg.Principals, Logger: h.cfg.Logger})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/knowledge/recall", "/knowledge/report", "/knowledge/hook", "/knowledge/bases/list", "/tasks/list", "/projects/lookup"} {
		if rec := doPOST(t, emptyHandler, path, tok, `{}`); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s expected 503, got %d", path, rec.Code)
		}
	}
}
