package knowledgehttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

func NewQualityHandler(service *knowledge.Service) http.Handler { return &qualityHandler{service} }

type qualityHandler struct{ service *knowledge.Service }

func (h *qualityHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	principal, err := authz.Principal(r.Context())
	if err != nil {
		response.Failure(w, r, response.Fault{Status: 401, Code: "unauthenticated", Info: "请先登录。"})
		return
	}
	if h.service == nil {
		response.Failure(w, r, response.Fault{Status: 503, Code: "quality.unavailable", Info: "知识质量服务尚未启用。"})
		return
	}
	p := projectKnowledgePrincipal(principal)
	fail := func(err error) {
		status := 500
		code := "quality.failed"
		info := "知识质量操作失败。"
		switch {
		case errors.Is(err, knowledge.ErrForbidden):
			status = 403
			code = "quality.forbidden"
			info = "没有当前知识或空间的访问权限。"
		case errors.Is(err, knowledge.ErrInvalid):
			status = 400
			code = "quality.invalid"
			info = "质量请求格式或评估标注无效。"
		case errors.Is(err, knowledge.ErrNotFound):
			status = 404
			code = "quality.not_found"
			info = "检索证据或执行不存在。"
		case errors.Is(err, knowledge.ErrConflict), errors.Is(err, knowledge.ErrRevisionConflict):
			status = 409
			code = "quality.conflict"
			info = "版本已变化或请求标识重复，请刷新后重试。"
		}
		response.Failure(w, r, response.Fault{Status: status, Code: code, Info: info})
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/knowledge-quality":
		values := r.URL.Query()
		for key, v := range values {
			if len(v) != 1 || !containsQualityKey(key) {
				fail(knowledge.ErrInvalid)
				return
			}
		}
		v := q.Query{WorkspaceID: values.Get("workspaceId"), TaskID: values.Get("taskId"), FlowID: values.Get("flowId"), KnowledgeBaseID: values.Get("knowledgeBaseId")}
		if values.Get("from") != "" {
			v.From, err = time.Parse(time.RFC3339, values.Get("from"))
			if err != nil {
				fail(knowledge.ErrInvalid)
				return
			}
		}
		if values.Get("to") != "" {
			v.To, err = time.Parse(time.RFC3339, values.Get("to"))
			if err != nil {
				fail(knowledge.ErrInvalid)
				return
			}
		}
		view, e := h.service.Quality(r.Context(), p, v)
		if e != nil {
			fail(e)
			return
		}
		response.OK(w, r, view)
	case "GET /api/v1/knowledge-quality/policy":
		value, e := h.service.QualityPolicy(r.Context(), p, r.URL.Query().Get("workspaceId"))
		if e != nil {
			fail(e)
			return
		}
		response.OK(w, r, value)
	case "POST /api/v1/knowledge-quality/policy":
		var v struct {
			WorkspaceID      string                  `json:"workspaceId"`
			ExpectedRevision uint64                  `json:"expectedRevision"`
			Enabled          bool                    `json:"enabled"`
			AnalysisEnabled  bool                    `json:"analysisEnabled"`
			Hooks            []knowledge.QualityHook `json:"hooks"`
		}
		if !qualityBody(w, r, &v) {
			return
		}
		saved, e := h.service.SaveQualityPolicy(r.Context(), p, knowledge.QualityPolicy{WorkspaceID: v.WorkspaceID, Enabled: v.Enabled, AnalysisEnabled: v.AnalysisEnabled, Hooks: v.Hooks}, v.ExpectedRevision)
		if e != nil {
			fail(e)
			return
		}
		response.OK(w, r, saved)
	case "POST /api/v1/knowledge-quality/evaluate":
		var v knowledge.QualityEvaluationRequest
		if !qualityBody(w, r, &v) {
			return
		}
		receipt, e := h.service.EvaluateQuality(r.Context(), p, v)
		if e != nil {
			fail(e)
			return
		}
		response.Accepted(w, r, receipt)
	default:
		response.Failure(w, r, response.Fault{Status: 405, Code: "method_not_allowed", Info: "不支持此操作。"})
	}
}
func qualityBody(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		response.Failure(w, r, response.Fault{Status: 400, Code: "quality.invalid", Info: "质量请求格式无效。"})
		return false
	}
	return true
}
func containsQualityKey(v string) bool {
	switch v {
	case "workspaceId", "taskId", "flowId", "knowledgeBaseId", "from", "to":
		return true
	}
	return false
}
