package knowledge_test

import (
	"encoding/json"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTaskRecallUsesLatestReadyIndexAndRechecksGrant(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	backend.draftID = "draft"
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", OrganizationIDs: []string{"org-a"}, SystemAdmin: true, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Runbooks"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Path: "restart.md", Title: "Restart", Content: "restart v1"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"})
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := knowledge.NewTaskAccessSigner([]byte(strings.Repeat("k", 32)))
	binding, err := service.BindTaskAccess(t.Context(), signer, viewer, "task-1", "workspace-b", time.Hour)
	if err != nil || binding.PolicyID == "" || binding.SHA256 == "" || binding.AccessToken == "" {
		t.Fatalf("bind: %#v err=%v", binding, err)
	}

	draft, err = service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, Path: "restart.md", Title: "Restart", Content: "restart v2", ExpectedDraftRevision: draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision, ExpectedPublishedRevisionID: first.ID})
	if err != nil {
		t.Fatal(err)
	}
	backend.searchHits = []knowledge.BackendSearchHit{
		{DocumentID: draft.ID, ChunkID: "old-chunk", Content: "stale", Score: 0.99, Metadata: map[string]any{"indexVersion": first.ID}},
		{DocumentID: draft.ID, ChunkID: "unversioned-chunk", Content: "unknown", Score: 0.95},
		{DocumentID: draft.ID, ChunkID: "current-chunk", Content: "restart v2", Score: 0.8, Metadata: map[string]any{"indexVersion": second.ID}},
	}

	handler, _ := knowledge.NewTaskRecallHandler(signer, service)
	request := httptest.NewRequest(http.MethodPost, "/internal/knowledge/search", strings.NewReader(`{"query":"restart","limit":5}`))
	request.Header.Set("Authorization", "Bearer "+binding.AccessToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || len(backend.searchedKBIDs) == 0 || backend.searchedKBIDs[len(backend.searchedKBIDs)-1] != base.DraftBackendKBID {
		t.Fatalf("recall did not use latest ready index: status=%d searched=%#v body=%s", response.Code, backend.searchedKBIDs, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"authorizationMode":"live"`) || !strings.Contains(response.Body.String(), `"evidenceId"`) {
		t.Fatalf("missing live recall evidence: %s", response.Body.String())
	}
	var recalled knowledge.TaskRecallResult
	if err = json.Unmarshal(response.Body.Bytes(), &recalled); err != nil {
		t.Fatal(err)
	}
	if len(recalled.Hits) != 1 || recalled.Hits[0].ChunkID != "current-chunk" || recalled.Hits[0].IndexVersion != second.ID {
		t.Fatalf("recall returned stale or unversioned chunk: %#v", recalled.Hits)
	}
	evidence, _ := repository.RecallEvidenceByID(recalled.EvidenceID)
	if len(evidence.Hits) != 1 || evidence.Hits[0].KnowledgeBaseID != base.ID || evidence.Hits[0].IndexVersion != second.ID || evidence.Hits[0].ChunkID != "current-chunk" || evidence.Hits[0].Rank != 1 {
		t.Fatalf("recall evidence does not identify returned hit: %#v", evidence)
	}

	restored, err := service.RefreshTaskAccess(t.Context(), signer, viewer, "task-1", "workspace-b", binding.PolicyID, binding.SHA256, time.Hour)
	if err != nil || restored.PolicyID != binding.PolicyID || restored.SHA256 != binding.SHA256 {
		t.Fatalf("refresh must preserve the frozen delegation identity: %#v err=%v", restored, err)
	}
	if err = service.RevokeGrant(t.Context(), owner, base.ID, grant.ID); err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/internal/knowledge/search", strings.NewReader(`{"query":"restart"}`))
	request.Header.Set("Authorization", "Bearer "+restored.AccessToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("revoked task retained recall: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestPublicKnowledgeIsOnlyVisibleInsideOwningOrganization(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	backend.draftID = "draft"
	service, _ := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	system := knowledge.Principal{SubjectID: "system", OrganizationIDs: []string{"org-a"}, SystemAdmin: true, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	_, _ = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"})
	base, _ := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopePublic, Name: "Org Handbook"})
	draft, _ := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Path: "handbook.md", Title: "Handbook", Content: "welcome"})
	_, _ = service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision})

	inside := knowledge.Principal{SubjectID: "inside", OrganizationIDs: []string{"org-a"}}
	outside := knowledge.Principal{SubjectID: "outside", OrganizationIDs: []string{"org-b"}}
	anonymous := knowledge.Principal{OrganizationIDs: []string{"org-a"}}
	if values, _ := service.ListAccessible(t.Context(), inside); len(values) != 1 {
		t.Fatalf("org member cannot see public knowledge: %#v", values)
	}
	if values, _ := service.ListAccessible(t.Context(), outside); len(values) != 0 {
		t.Fatalf("cross-org principal saw public knowledge: %#v", values)
	}
	if _, err := service.ListAccessible(t.Context(), anonymous); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("anonymous public access did not fail closed: %v", err)
	}
}

func TestTaskRecallRestrictsExplicitKnowledgeBaseSelection(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	backend.draftID = "draft"
	service, _ := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	system := knowledge.Principal{SubjectID: "system", OrganizationIDs: []string{"org-a"}, SystemAdmin: true, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	_, _ = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"})
	createPublished := func(name, path string) knowledge.KnowledgeBase {
		base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Path: path, Title: name, Content: name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision}); err != nil {
			t.Fatal(err)
		}
		return base
	}
	selected := createPublished("Selected", "selected.md")
	excluded := createPublished("Excluded", "excluded.md")
	signer, _ := knowledge.NewTaskAccessSigner([]byte(strings.Repeat("k", 32)))
	binding, err := service.BindTaskAccess(t.Context(), signer, owner, "task-selected", "workspace-a", time.Hour, selected.ID)
	if err != nil {
		t.Fatal(err)
	}
	handler, _ := knowledge.NewTaskRecallHandler(signer, service)
	request := httptest.NewRequest(http.MethodPost, "/internal/knowledge/search", strings.NewReader(`{"query":"Selected","limit":5}`))
	request.Header.Set("Authorization", "Bearer "+binding.AccessToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("selected recall status=%d body=%s", response.Code, response.Body.String())
	}
	if len(backend.searchedKBIDs) != 1 || backend.searchedKBIDs[0] != selected.DraftBackendKBID {
		t.Fatalf("explicit selection did not restrict search to one knowledge base: selected=%q excluded=%q searched=%#v", selected.ID, excluded.ID, backend.searchedKBIDs)
	}

	if _, err = service.BindTaskAccess(t.Context(), signer, owner, "task-invalid", "workspace-a", time.Hour, "not-accessible"); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("inaccessible explicit selection did not fail closed: %v", err)
	}
}

func TestRefreshTaskAccessPreservesFrozenIdentityAndRechecksCurrentGrant(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", OrganizationIDs: []string{"org-a"}, SystemAdmin: true, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a"}}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Path: "shared.md", Title: "Shared", Content: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision}); err != nil {
		t.Fatal(err)
	}
	grant, err := service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"})
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := knowledge.NewTaskAccessSigner([]byte(strings.Repeat("k", 32)))
	now := time.Date(2026, time.September, 13, 0, 0, 0, 0, time.UTC)
	knowledge.SetSignerNow(signer, func() time.Time { return now })
	frozen, err := service.BindTaskAccess(t.Context(), signer, viewer, "task-refresh", "workspace-b", time.Hour, base.ID)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	refreshed, err := service.RefreshTaskAccess(t.Context(), signer, viewer, "task-refresh", "workspace-b", frozen.PolicyID, frozen.SHA256, time.Hour, base.ID)
	if err != nil || refreshed.PolicyID != frozen.PolicyID || refreshed.SHA256 != frozen.SHA256 || refreshed.AccessToken == frozen.AccessToken {
		t.Fatalf("refresh=%#v frozen=%#v err=%v", refreshed, frozen, err)
	}
	claims, err := knowledge.VerifyTaskAccess(signer, refreshed.AccessToken)
	if err != nil || claims.SubjectID != viewer.SubjectID || claims.PolicyID != frozen.PolicyID || claims.WorkspaceID != "workspace-b" || len(claims.KnowledgeBaseIDs) != 1 || claims.KnowledgeBaseIDs[0] != base.ID {
		t.Fatalf("claims=%#v err=%v", claims, err)
	}
	other := viewer
	other.SubjectID = "other"
	if _, err = service.RefreshTaskAccess(t.Context(), signer, other, "task-refresh", "workspace-b", frozen.PolicyID, frozen.SHA256, time.Hour, base.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("changed identity refreshed frozen binding: %v", err)
	}
	if err = service.RevokeGrant(t.Context(), owner, base.ID, grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RefreshTaskAccess(t.Context(), signer, viewer, "task-refresh", "workspace-b", frozen.PolicyID, frozen.SHA256, time.Hour, base.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("revoked grant refreshed frozen binding: %v", err)
	}
}

// Task 直接召回首个远端 ready 的 pending 版本，命中与证据引用同一版本。
func TestTaskRecallPromotesFirstReadyIndex(t *testing.T) {
	s, repo, principal, claims, prior := qualityFixture(t)
	backend := knowledge.GetBackend(s).(*documentWorkspaceTestBackend)
	doc, err := repo.GetDocument(t.Context(), backend.publishedDocumentID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	doc.ArchivedAt = &now
	repo.SetDocumentRaw(doc)
	backend.publishedStatus, backend.observedStatus = "queued", "queued"
	saved, err := s.SaveDocument(t.Context(), principal, knowledge.SaveDocumentInput{KnowledgeBaseID: prior.Hits[0].KnowledgeBaseID, Path: "task-first.md", Title: "first", Content: "first"})
	if err != nil {
		t.Fatal(err)
	}
	backend.observedStatus = "ready"
	result, err := knowledge.RecallTaskForTest(knowledge.QualityContext(t.Context(), "node", 1), s, claims, "first", 8)
	if err != nil || len(result.Hits) != 1 || result.Hits[0].IndexVersion != saved.CurrentRevisionID {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	evidence, err := repo.GetRecallEvidence(t.Context(), result.EvidenceID)
	if err != nil || len(evidence.IndexVersions) != 1 || evidence.IndexVersions[0] != saved.CurrentRevisionID || len(evidence.Hits) != 1 || evidence.Hits[0].IndexVersion != saved.CurrentRevisionID {
		t.Fatalf("evidence=%+v err=%v", evidence, err)
	}
}
