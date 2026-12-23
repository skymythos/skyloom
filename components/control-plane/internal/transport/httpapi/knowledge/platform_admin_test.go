package knowledgehttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type platformKnowledgeStub struct {
	fakeKnowledge
	calls int
	query knowledge.PlatformKnowledgeQuery
	input knowledge.SavePlatformEmbeddingServiceInput
}

func TestPlatformKnowledgeHTTPPreservesDependencyAndConflictFailureCodes(t *testing.T) {
	handler := New(Config{})
	for _, item := range []struct {
		err    error
		status int
		code   string
	}{
		{llmgateway.ErrEmbeddingModelAmbiguous, 422, "embedding.service_model_ambiguous"},
		{llmgateway.ErrRevisionConflict, 409, "embedding.revision_conflict"},
		{llmgateway.ErrInvalid, 400, "request.invalid"},
		{llmgateway.ErrForbidden, 403, "auth.forbidden"},
		{llmgateway.ErrSecretUnavailable, 422, "embedding.credential_unavailable"},
		{llmgateway.ErrDiscoveryUnauthorized, 422, "embedding.authentication_failed"},
		{llmgateway.ErrEmbeddingProbeFailed, 502, "embedding.verification_failed"},
		{knowledge.ErrBackendUnavailable, 502, "knowledge.backend_unavailable"},
		{errors.New("unexpected failure"), 500, "knowledge.operation_failed"},
	} {
		response := httptest.NewRecorder()
		handler.writePlatformKnowledge(response, httptest.NewRequest(http.MethodGet, prefix+"platform-knowledge/embedding", nil), nil, item.err)
		assertKnowledgeEnvelope(t, response, item.status, item.code)
	}
}

func TestPlatformKnowledgeHTTPMethodGateAndUnavailableService(t *testing.T) {
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	handler := New(Config{Knowledge: fakeKnowledge{}})
	assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodGet, prefix+"platform-knowledge/overview", "", admin), 503, "knowledge.unavailable")
	response := serveKnowledge(handler, http.MethodPost, prefix+"platform-knowledge/overview", `{}`, admin)
	assertKnowledgeEnvelope(t, response, 405, "request.method_not_allowed")
	if response.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("allow=%q", response.Header().Get("Allow"))
	}
	assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodGet, prefix+"platform-knowledge/missing", "", admin), 404, "request.not_found")
}

func (s *platformKnowledgeStub) PlatformOverview(context.Context, knowledge.Principal) (knowledge.PlatformKnowledgeOverview, error) {
	s.calls++
	return knowledge.PlatformKnowledgeOverview{KnowledgeBaseCount: 2, ArticleCount: 3, ArticleBytes: 19}, nil
}
func (s *platformKnowledgeStub) PlatformBases(_ context.Context, _ knowledge.Principal, q knowledge.PlatformKnowledgeQuery) ([]knowledge.PlatformKnowledgeBaseSummary, int, error) {
	s.calls++
	s.query = q
	return []knowledge.PlatformKnowledgeBaseSummary{}, 7, nil
}
func (s *platformKnowledgeStub) PlatformBase(context.Context, knowledge.Principal, string) (knowledge.PlatformKnowledgeBaseSummary, error) {
	s.calls++
	return knowledge.PlatformKnowledgeBaseSummary{WorkspaceName: "研发团队"}, nil
}
func (s *platformKnowledgeStub) PlatformArticles(_ context.Context, _ knowledge.Principal, _ string, q knowledge.PlatformKnowledgeQuery) ([]knowledge.PlatformKnowledgeArticle, int, error) {
	s.calls++
	s.query = q
	return []knowledge.PlatformKnowledgeArticle{{ID: "article", Bytes: 6}}, 3, nil
}
func (s *platformKnowledgeStub) PlatformArticle(context.Context, knowledge.Principal, string, string) (knowledge.PlatformKnowledgeArticleDetail, error) {
	s.calls++
	return knowledge.PlatformKnowledgeArticleDetail{Content: "正文", PreviewAvailable: true}, nil
}
func (s *platformKnowledgeStub) PlatformArticleContent(context.Context, knowledge.Principal, string, string) (knowledge.AssetContent, error) {
	s.calls++
	return knowledge.AssetContent{Content: []byte{0xff, 0}, ContentType: "application/pdf", FileName: "原文.pdf"}, nil
}
func (s *platformKnowledgeStub) GetPlatformEmbeddingService(context.Context, knowledge.Principal) (knowledge.PlatformEmbeddingService, error) {
	s.calls++
	return knowledge.PlatformEmbeddingService{BuiltinEnabled: true, Configured: true}, nil
}
func (s *platformKnowledgeStub) SavePlatformEmbeddingService(_ context.Context, _ knowledge.Principal, input knowledge.SavePlatformEmbeddingServiceInput) (knowledge.PlatformEmbeddingService, error) {
	s.calls++
	s.input = input
	return knowledge.PlatformEmbeddingService{BaseURL: input.BaseURL, HeaderKey: input.HeaderKey, Configured: true, Revision: 4, CredentialRevision: 5}, nil
}

func TestPlatformKnowledgeHTTPRequiresActivePlatformAdminForEveryEntry(t *testing.T) {
	service := &platformKnowledgeStub{}
	handler := New(Config{Knowledge: service})
	paths := []string{"overview", "bases", "base?knowledgeBaseId=kb", "articles?knowledgeBaseId=kb", "article?knowledgeBaseId=kb&documentId=doc", "article-content?knowledgeBaseId=kb&documentId=doc", "embedding", "embedding-save"}
	principals := []iam.Principal{{}, {SubjectID: "operator", PlatformRole: iam.PlatformRoleOperations}, {SubjectID: "workspace-admin", Roles: []iam.Role{iam.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"team"}}, {SubjectID: "suspended", PlatformRole: iam.PlatformRoleAdmin, Status: iam.UserSuspended}}
	for _, suffix := range paths {
		method := http.MethodGet
		if suffix == "embedding-save" {
			method = http.MethodPost
		}
		for _, principal := range principals {
			recorder := serveKnowledge(handler, method, prefix+"platform-knowledge/"+suffix, `{}`, principal)
			want := http.StatusForbidden
			if principal.SubjectID == "" {
				want = http.StatusUnauthorized
			}
			if recorder.Code != want {
				t.Fatalf("path=%s principal=%+v status=%d body=%s", suffix, principal, recorder.Code, recorder.Body.String())
			}
		}
	}
	if service.calls != 0 {
		t.Fatalf("unauthorized domain calls=%d", service.calls)
	}
}

func TestPlatformKnowledgeHTTPDispatchesTypedReadsAndPrivateOriginal(t *testing.T) {
	service := &platformKnowledgeStub{}
	handler := New(Config{Knowledge: service})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin, Status: iam.UserActive}
	for _, path := range []string{"overview", "base?knowledgeBaseId=kb", "article?knowledgeBaseId=kb&documentId=doc", "embedding"} {
		assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodGet, prefix+"platform-knowledge/"+path, "", admin), 200, "ok")
	}
	response := assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodGet, prefix+"platform-knowledge/bases?q=研发&workspaceId=team&scope=self&sort=bytes&page=2&size=5", "", admin), 200, "ok")
	if response.Total == nil || *response.Total != 7 || service.query.Query != "研发" || service.query.WorkspaceID != "team" || service.query.Page != 2 || service.query.Size != 5 {
		t.Fatalf("query=%+v response=%+v", service.query, response)
	}
	assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodGet, prefix+"platform-knowledge/articles?knowledgeBaseId=kb&q=正文&sort=name&page=1&size=1", "", admin), 200, "ok")
	raw := serveKnowledge(handler, http.MethodGet, prefix+"platform-knowledge/article-content?knowledgeBaseId=kb&documentId=doc", "", admin)
	if raw.Code != 200 || raw.Header().Get("Cache-Control") != "private, no-store" || raw.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(raw.Header().Get("Content-Disposition"), "attachment") || len(raw.Body.Bytes()) != 2 || raw.Body.Bytes()[0] != 0xff {
		t.Fatalf("raw=%+v body=%v", raw.Header(), raw.Body.Bytes())
	}
}

func TestPlatformKnowledgeHTTPRejectsUndeclaredFieldsAndPreservesSaveCAS(t *testing.T) {
	service := &platformKnowledgeStub{}
	handler := New(Config{Knowledge: service})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	for _, path := range []string{"overview?workspaceId=team", "base", "article?knowledgeBaseId=kb", "bases?page=0", "articles?knowledgeBaseId=kb&size=101", "embedding?model=hidden"} {
		assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodGet, prefix+"platform-knowledge/"+path, "", admin), 400, "request.invalid")
	}
	assertKnowledgeEnvelope(t, serveKnowledge(handler, http.MethodPost, prefix+"platform-knowledge/embedding-save", `{"baseUrl":"https://service.test/v1","headerKey":"Authorization","model":"forbidden"}`, admin), 400, "request.invalid")
	response := serveKnowledge(handler, http.MethodPost, prefix+"platform-knowledge/embedding-save", `{"baseUrl":"https://service.test/v1","headerKey":"X-Key","headerValue":"never-in-response","expectedRevision":3,"expectedCredentialRevision":4}`, admin)
	assertKnowledgeEnvelope(t, response, 200, "ok")
	if service.input.ExpectedRevision != 3 || service.input.ExpectedCredentialRevision != 4 || service.input.HeaderValue != "never-in-response" || strings.Contains(response.Body.String(), "never-in-response") {
		t.Fatalf("input=%+v response=%s", service.input, response.Body.String())
	}
	if service.calls != 1 {
		t.Fatalf("invalid requests reached domain: %d", service.calls)
	}
}
