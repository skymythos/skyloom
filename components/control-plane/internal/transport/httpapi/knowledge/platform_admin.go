package knowledgehttp

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type platformKnowledgeService interface {
	PlatformOverview(context.Context, knowledge.Principal) (knowledge.PlatformKnowledgeOverview, error)
	PlatformBases(context.Context, knowledge.Principal, knowledge.PlatformKnowledgeQuery) ([]knowledge.PlatformKnowledgeBaseSummary, int, error)
	PlatformBase(context.Context, knowledge.Principal, string) (knowledge.PlatformKnowledgeBaseSummary, error)
	PlatformArticles(context.Context, knowledge.Principal, string, knowledge.PlatformKnowledgeQuery) ([]knowledge.PlatformKnowledgeArticle, int, error)
	PlatformArticle(context.Context, knowledge.Principal, string, string) (knowledge.PlatformKnowledgeArticleDetail, error)
	PlatformArticleContent(context.Context, knowledge.Principal, string, string) (knowledge.AssetContent, error)
	GetPlatformEmbeddingService(context.Context, knowledge.Principal) (knowledge.PlatformEmbeddingService, error)
	SavePlatformEmbeddingService(context.Context, knowledge.Principal, knowledge.SavePlatformEmbeddingServiceInput) (knowledge.PlatformEmbeddingService, error)
}

func (h *Handler) platformKnowledge(w http.ResponseWriter, r *http.Request) {
	method, known := knownMethods[r.URL.Path]
	if !known {
		response.Failure(w, r, response.Fault{Status: 404, Code: "request.not_found", Info: "The requested operation was not found."})
		return
	}
	if method != r.Method {
		w.Header().Set("Allow", method)
		response.Failure(w, r, response.Fault{Status: 405, Code: "request.method_not_allowed", Info: "This operation does not support that HTTP method."})
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return
	}
	if !activeKnowledgePlatformAdmin(principal) {
		h.authFailure(w, r, authz.ErrForbidden)
		return
	}
	service, ok := h.config.Knowledge.(platformKnowledgeService)
	if !ok {
		h.unavailable(w, r, "knowledge")
		return
	}
	actor := projectKnowledgePrincipal(principal)
	if r.Method == http.MethodPost {
		h.platformEmbeddingSave(w, r, service, actor)
		return
	}
	values, ok := h.platformKnowledgeQuery(w, r)
	if !ok {
		return
	}
	h.platformKnowledgeRead(w, r, service, actor, values)
}

func (h *Handler) platformKnowledgeRead(w http.ResponseWriter, r *http.Request, service platformKnowledgeService, actor knowledge.Principal, values decode.Values) {
	switch strings.TrimPrefix(r.URL.Path, prefix+"platform-knowledge/") {
	case "overview":
		value, getErr := service.PlatformOverview(r.Context(), actor)
		h.writePlatformKnowledge(w, r, value, getErr)
	case "base":
		value, getErr := service.PlatformBase(r.Context(), actor, values.String("knowledgeBaseId"))
		h.writePlatformKnowledge(w, r, value, getErr)
	case "article":
		value, getErr := service.PlatformArticle(r.Context(), actor, values.String("knowledgeBaseId"), values.String("documentId"))
		h.writePlatformKnowledge(w, r, value, getErr)
	case "article-content":
		h.platformArticleContent(w, r, service, actor, values)
	case "embedding":
		value, getErr := service.GetPlatformEmbeddingService(r.Context(), actor)
		h.writePlatformKnowledge(w, r, value, getErr)
	default:
		h.platformKnowledgeList(w, r, service, actor, values)
	}
}

func (h *Handler) platformKnowledgeQuery(w http.ResponseWriter, r *http.Request) (decode.Values, bool) {
	fields := []decode.Field{}
	switch strings.TrimPrefix(r.URL.Path, prefix+"platform-knowledge/") {
	case "bases":
		fields = []decode.Field{{Name: "q"}, {Name: "workspaceId"}, {Name: "scope"}, {Name: "sort"}, {Name: "page"}, {Name: "size"}}
	case "base":
		fields = []decode.Field{{Name: "knowledgeBaseId", Required: true}}
	case "articles":
		fields = []decode.Field{{Name: "knowledgeBaseId", Required: true}, {Name: "q"}, {Name: "sort"}, {Name: "page"}, {Name: "size"}}
	case "article", "article-content":
		fields = documentQuerySpec().Fields
	}
	values, err := decode.Query(r, decode.Spec{Fields: fields})
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, false
	}
	return values, true
}

func (h *Handler) platformKnowledgeList(w http.ResponseWriter, r *http.Request, service platformKnowledgeService, actor knowledge.Principal, values decode.Values) {
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return
	}
	query := knowledge.PlatformKnowledgeQuery{Query: values.String("q"), WorkspaceID: values.String("workspaceId"), Scope: values.String("scope"), Sort: values.String("sort"), Page: page.Page, Size: page.Size}
	if strings.HasSuffix(r.URL.Path, "/bases") {
		rows, total, getErr := service.PlatformBases(r.Context(), actor, query)
		if getErr != nil {
			h.platformKnowledgeFailure(w, r, getErr)
			return
		}
		response.List(w, r, http.StatusOK, rows, total)
		return
	}
	rows, total, err := service.PlatformArticles(r.Context(), actor, values.String("knowledgeBaseId"), query)
	if err != nil {
		h.platformKnowledgeFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, rows, total)
}

func (h *Handler) platformArticleContent(w http.ResponseWriter, r *http.Request, service platformKnowledgeService, actor knowledge.Principal, values decode.Values) {
	value, err := service.PlatformArticleContent(r.Context(), actor, values.String("knowledgeBaseId"), values.String("documentId"))
	if err != nil {
		h.platformKnowledgeFailure(w, r, err)
		return
	}
	w.Header().Set("Content-Type", value.ContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": value.FileName}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(value.Content)
}

func (h *Handler) platformEmbeddingSave(w http.ResponseWriter, r *http.Request, service platformKnowledgeService, actor knowledge.Principal) {
	if _, err := decode.Query(r, decode.Spec{}); err != nil {
		h.invalid(w, r)
		return
	}
	var input knowledge.SavePlatformEmbeddingServiceInput
	if err := decode.JSONBody(r, &input, decode.DefaultBodyLimit); err != nil {
		h.invalid(w, r)
		return
	}
	value, err := service.SavePlatformEmbeddingService(r.Context(), actor, input)
	h.writePlatformKnowledge(w, r, value, err)
}

func (h *Handler) writePlatformKnowledge(w http.ResponseWriter, r *http.Request, value any, err error) {
	if err != nil {
		h.platformKnowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) platformKnowledgeFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, llmgateway.ErrEmbeddingModelAmbiguous):
		response.Failure(w, r, response.Fault{Status: 422, Code: "embedding.service_model_ambiguous", Info: "服务没有唯一可确认的向量模型，请使用提供单一模型的服务地址。"})
	case errors.Is(err, llmgateway.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: 409, Code: "embedding.revision_conflict", Info: "配置已更新，请刷新后重试。"})
	case errors.Is(err, llmgateway.ErrInvalid):
		h.invalid(w, r)
	case errors.Is(err, llmgateway.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, llmgateway.ErrSecretUnavailable):
		response.Failure(w, r, response.Fault{Status: 422, Code: "embedding.credential_unavailable", Info: "请提供当前服务地址和 Header Key 对应的鉴权值。"})
	case errors.Is(err, llmgateway.ErrDiscoveryUnauthorized):
		response.Failure(w, r, response.Fault{Status: 422, Code: "embedding.authentication_failed", Info: "服务拒绝了鉴权值，请检查后重试。"})
	case errors.Is(err, llmgateway.ErrDiscoveryFailed), errors.Is(err, llmgateway.ErrEmbeddingProbeFailed):
		response.Failure(w, r, response.Fault{Status: 502, Code: "embedding.verification_failed", Info: "无法验证向量服务，请确认服务可用后重试。"})
	default:
		h.knowledgeFailure(w, r, err)
	}
}

func activeKnowledgePlatformAdmin(principal iam.Principal) bool {
	return principal.IsPlatformAdmin() && (principal.Status == "" || principal.Status == iam.UserActive)
}
