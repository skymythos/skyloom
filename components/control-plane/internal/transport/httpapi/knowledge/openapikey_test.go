package knowledgehttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
)

type machineKnowledgeStub struct {
	fakeKnowledge
	bases        map[string]domain.KnowledgeBase
	docs         map[string][]domain.DocumentSummary
	details      map[string]domain.DocumentDetail
	revisions    map[string]domain.DocumentRevisionDetail
	assets       map[string]domain.AssetContent
	searchCalled []string
}

func newMachineKnowledgeStub() *machineKnowledgeStub {
	return &machineKnowledgeStub{
		bases: map[string]domain.KnowledgeBase{
			"kb-ws": {
				ID:               "kb-ws",
				OwnerWorkspaceID: "ws-1",
				Scope:            domain.KnowledgeScopeWorkspace,
				Name:             "Workspace KB",
			},
			"kb-ws-2": {
				ID:               "kb-ws-2",
				OwnerWorkspaceID: "ws-1",
				Scope:            domain.KnowledgeScopeWorkspace,
				Name:             "Workspace KB 2",
			},
			"kb-self": {
				ID:               "kb-self",
				OwnerWorkspaceID: "ws-1",
				OwnerSubjectID:   "user-1",
				Scope:            domain.KnowledgeScopeSelf,
				Name:             "Personal KB",
			},
			"kb-other-ws": {
				ID:               "kb-other-ws",
				OwnerWorkspaceID: "ws-2",
				Scope:            domain.KnowledgeScopeWorkspace,
				Name:             "Other Workspace KB",
			},
		},
		docs: map[string][]domain.DocumentSummary{
			"kb-ws": {
				{
					ID:                  "doc-pub",
					KnowledgeBaseID:     "kb-ws",
					Path:                "guides/pub.md",
					Title:               "Published Doc",
					PublishedRevisionID: "rev-pub-1",
					CurrentRevisionID:   "rev-draft-2",
					DraftDirty:          true,
				},
				{
					ID:                  "doc-draft",
					KnowledgeBaseID:     "kb-ws",
					Path:                "guides/draft.md",
					Title:               "Unpublished Draft",
					PublishedRevisionID: "",
					DraftDirty:          true,
				},
			},
		},
		details: map[string]domain.DocumentDetail{
			"kb-ws/doc-pub": {
				DocumentSummary: domain.DocumentSummary{
					ID:                  "doc-pub",
					KnowledgeBaseID:     "kb-ws",
					Path:                "guides/pub.md",
					Title:               "Dirty Draft Title",
					ContentType:         "text/markdown",
					PublishedRevisionID: "rev-pub-1",
					CurrentRevisionID:   "rev-draft-2",
					DraftDirty:          true,
				},
				Content:   "UNPUBLISHED DRAFT CONTENT",
				CanManage: true,
				CanDelete: true,
			},
			"kb-ws/doc-draft": {
				DocumentSummary: domain.DocumentSummary{
					ID:                  "doc-draft",
					KnowledgeBaseID:     "kb-ws",
					Path:                "guides/draft.md",
					Title:               "Draft Only",
					PublishedRevisionID: "",
				},
				Content: "DRAFT ONLY CONTENT",
			},
			"kb-ws/asset-pub": {
				DocumentSummary: domain.DocumentSummary{
					ID:                  "asset-pub",
					KnowledgeBaseID:     "kb-ws",
					Path:                "assets/manual.pdf",
					Title:               "Manual",
					Kind:                domain.DocumentKindAttachment,
					ContentType:         "application/pdf",
					PublishedRevisionID: "rev-asset-pub",
				},
			},
		},
		revisions: map[string]domain.DocumentRevisionDetail{
			"rev-pub-1": {
				DocumentRevision: domain.DocumentRevision{
					ID:          "rev-pub-1",
					DocumentID:  "doc-pub",
					Path:        "guides/pub.md",
					Title:       "Published Title",
					ContentType: "text/markdown",
					Status:      "ready",
				},
				Content: "PUBLISHED CONTENT V1",
			},
		},
		assets: map[string]domain.AssetContent{
			"kb-ws/asset-pub/rev-asset-pub": {
				FileName:    "manual-published.pdf",
				ContentType: "application/pdf",
				Content:     []byte("PUBLISHED PDF BYTES"),
			},
			"kb-ws/asset-pub/": {
				FileName:    "manual-draft.pdf",
				ContentType: "application/pdf",
				Content:     []byte("DRAFT PDF BYTES"),
			},
		},
	}
}

func (s *machineKnowledgeStub) ListWorkspace(_ context.Context, _ domain.Principal, workspaceID string) ([]domain.KnowledgeBase, error) {
	out := make([]domain.KnowledgeBase, 0, len(s.bases))
	for _, id := range []string{"kb-ws", "kb-ws-2", "kb-self", "kb-other-ws"} {
		base := s.bases[id]
		if base.OwnerWorkspaceID == workspaceID {
			out = append(out, base)
		}
	}
	return out, nil
}

func (s *machineKnowledgeStub) GetMetadata(_ context.Context, _ domain.Principal, kbID string) (domain.Detail, error) {
	base, ok := s.bases[kbID]
	if !ok {
		return domain.Detail{}, domain.ErrNotFound
	}
	return domain.Detail{KnowledgeBase: base}, nil
}

func (s *machineKnowledgeStub) SearchInBase(_ context.Context, _ domain.Principal, kbID, _ string, _ int) ([]domain.SearchHit, error) {
	s.searchCalled = append(s.searchCalled, kbID)
	score := 0.5
	if kbID == "kb-ws-2" {
		score = 0.9
	}
	return []domain.SearchHit{{KnowledgeBaseID: kbID, DocumentID: "doc-" + kbID, Score: score}}, nil
}

func (s *machineKnowledgeStub) ListWorkspaceDocuments(_ context.Context, _ domain.Principal, kbID string) ([]domain.DocumentSummary, error) {
	return s.docs[kbID], nil
}

func (s *machineKnowledgeStub) GetWorkspaceDocument(_ context.Context, _ domain.Principal, kbID, docID string) (domain.DocumentDetail, error) {
	detail, ok := s.details[kbID+"/"+docID]
	if !ok {
		return domain.DocumentDetail{}, domain.ErrNotFound
	}
	return detail, nil
}

func (s *machineKnowledgeStub) GetDocumentRevision(_ context.Context, _ domain.Principal, _, _, revID string) (domain.DocumentRevisionDetail, error) {
	rev, ok := s.revisions[revID]
	if !ok {
		return domain.DocumentRevisionDetail{}, domain.ErrNotFound
	}
	return rev, nil
}

func (s *machineKnowledgeStub) GetAssetContent(_ context.Context, _ domain.Principal, kbID, docID, revID string) (domain.AssetContent, error) {
	asset, ok := s.assets[kbID+"/"+docID+"/"+revID]
	if !ok {
		return domain.AssetContent{}, domain.ErrNotFound
	}
	return asset, nil
}

func serveMachineKnowledge(handler http.Handler, caller openapikey.Caller, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req = req.WithContext(openapikey.WithCaller(req.Context(), caller))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestKnowledgeOpenApiKeyRouteWhitelistAndWorkspaceIsolation(t *testing.T) {
	t.Parallel()
	stub := newMachineKnowledgeStub()
	handler := New(Config{Knowledge: stub})
	caller := openapikey.Caller{
		KeyID:       "key-1",
		WorkspaceID: "ws-1",
		Grants: []openapikey.Grant{
			{
				Scope:        openapikey.ScopeKnowledgeBasesSearch,
				ResourceType: openapikey.ResourceWorkspace,
			},
			{
				Scope:        openapikey.ScopeKnowledgeDocumentsRead,
				ResourceType: openapikey.ResourceWorkspace,
			},
		},
	}

	for _, unexposed := range [][2]string{
		{http.MethodGet, "/api/v1/knowledge-base/get?knowledgeBaseId=kb-ws"},
		{http.MethodGet, "/api/v1/knowledge-base/list-accessible"},
		{http.MethodPost, "/api/v1/knowledge-document/save"},
		{http.MethodGet, "/api/v1/personal-memory/get"},
		{http.MethodGet, "/api/v1/platform-knowledge/bases"},
	} {
		rec := serveMachineKnowledge(handler, caller, unexposed[0], unexposed[1], `{}`)
		assertKnowledgeEnvelope(t, rec, http.StatusForbidden, "openapikey.endpoint_not_exposed")
	}

	// 拒绝个人范围（self）知识库及跨工作区知识库。
	for _, target := range []string{
		"/api/v1/knowledge-document/list?knowledgeBaseId=kb-self",
		"/api/v1/knowledge-document/list?knowledgeBaseId=kb-other-ws",
		"/api/v1/knowledge-base/list-workspace?workspaceId=ws-2",
	} {
		rec := serveMachineKnowledge(handler, caller, http.MethodGet, target, "")
		assertKnowledgeEnvelope(t, rec, http.StatusForbidden, "openapikey.resource_not_granted")
	}
	rec := serveMachineKnowledge(handler, caller, http.MethodPost, "/api/v1/knowledge-base/search", `{"knowledgeBaseId":"kb-self","query":"q"}`)
	assertKnowledgeEnvelope(t, rec, http.StatusForbidden, "openapikey.resource_not_granted")
}

func TestKnowledgeOpenApiKeySpecificBaseGrantFiltering(t *testing.T) {
	t.Parallel()
	stub := newMachineKnowledgeStub()
	handler := New(Config{Knowledge: stub})
	caller := openapikey.Caller{
		KeyID:       "key-2",
		WorkspaceID: "ws-1",
		Grants: []openapikey.Grant{
			{
				Scope:        openapikey.ScopeKnowledgeBasesSearch,
				ResourceType: openapikey.ResourceKnowledgeBase,
				ResourceIDs:  []string{"kb-ws"},
			},
		},
	}

	rec := serveMachineKnowledge(handler, caller, http.MethodGet, "/api/v1/knowledge-base/list-workspace?workspaceId=ws-1", "")
	body := assertKnowledgeEnvelope(t, rec, http.StatusOK, "ok")
	items := body.Data.([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != "kb-ws" {
		t.Fatalf("filtered list-workspace = %s", rec.Body.String())
	}

	rec = serveMachineKnowledge(handler, caller, http.MethodPost, "/api/v1/knowledge-base/search", `{"knowledgeBaseId":"kb-ws-2","query":"q"}`)
	assertKnowledgeEnvelope(t, rec, http.StatusForbidden, "openapikey.resource_not_granted")

	rec = serveMachineKnowledge(handler, caller, http.MethodPost, "/api/v1/knowledge-base/search", `{"query":"q"}`)
	assertKnowledgeEnvelope(t, rec, http.StatusOK, "ok")
	if len(stub.searchCalled) != 1 || stub.searchCalled[0] != "kb-ws" {
		t.Fatalf("searchCalled = %v, want [kb-ws]", stub.searchCalled)
	}
}

func TestKnowledgeOpenApiKeyEnforcesPublishedOnlyDocumentsAndContent(t *testing.T) {
	t.Parallel()
	stub := newMachineKnowledgeStub()
	handler := New(Config{Knowledge: stub})
	caller := openapikey.Caller{
		KeyID:       "key-3",
		WorkspaceID: "ws-1",
		Grants: []openapikey.Grant{
			{
				Scope:        openapikey.ScopeKnowledgeDocumentsRead,
				ResourceType: openapikey.ResourceKnowledgeBase,
				ResourceIDs:  []string{"kb-ws"},
			},
		},
	}

	// document/list 过滤未发布草稿，且清除脏草稿标记。
	listRec := serveMachineKnowledge(handler, caller, http.MethodGet, "/api/v1/knowledge-document/list?knowledgeBaseId=kb-ws", "")
	listBody := assertKnowledgeEnvelope(t, listRec, http.StatusOK, "ok")
	items := listBody.Data.([]any)
	if listBody.Total == nil || *listBody.Total != 1 || len(items) != 1 {
		t.Fatalf("published list = %s", listRec.Body.String())
	}
	item := items[0].(map[string]any)
	if item["id"] != "doc-pub" || item["draftDirty"] != false || item["currentRevisionId"] != "rev-pub-1" {
		t.Fatalf("unexpected summary projection = %#v", item)
	}

	// document/get 对未发布草稿返回 404。
	draftRec := serveMachineKnowledge(handler, caller, http.MethodGet, "/api/v1/knowledge-document/get?knowledgeBaseId=kb-ws&documentId=doc-draft", "")
	assertKnowledgeEnvelope(t, draftRec, http.StatusNotFound, "request.not_found")

	// document/get 在草稿已修改时必须回退读取已发布版本内容。
	pubRec := serveMachineKnowledge(handler, caller, http.MethodGet, "/api/v1/knowledge-document/get?knowledgeBaseId=kb-ws&documentId=doc-pub", "")
	pubBody := assertKnowledgeEnvelope(t, pubRec, http.StatusOK, "ok")
	detail := pubBody.Data.(map[string]any)
	if detail["content"] != "PUBLISHED CONTENT V1" || detail["title"] != "Published Title" || detail["canManage"] != false || detail["draftDirty"] != false {
		t.Fatalf("published detail leaked draft = %#v", detail)
	}

	// document/content 拒绝非已发布 revisionId 并强制返回已发布二进制正文。
	badRev := serveMachineKnowledge(handler, caller, http.MethodGet, "/api/v1/knowledge-document/content?knowledgeBaseId=kb-ws&documentId=asset-pub&revisionId=rev-draft-99", "")
	assertKnowledgeEnvelope(t, badRev, http.StatusNotFound, "request.not_found")

	goodContent := serveMachineKnowledge(handler, caller, http.MethodGet, "/api/v1/knowledge-document/content?knowledgeBaseId=kb-ws&documentId=asset-pub", "")
	if goodContent.Code != http.StatusOK || goodContent.Body.String() != "PUBLISHED PDF BYTES" {
		t.Fatalf("published asset content = status:%d body:%q", goodContent.Code, goodContent.Body.String())
	}
}
