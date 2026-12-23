// Package employee 提供员工 Query/Command 协议，身份只读认证中间件。
package employee

import (
	"context"
	"net/http"
	"sort"
	"strings"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type Directory interface {
	SetAvatar(context.Context, iam.Principal, string, domain.SetAvatarRequest) (domain.Instance, error)
	List(context.Context, iam.Principal, domain.ListRequest) (domain.Page, error)
	Get(context.Context, iam.Principal, string, domain.ExecutionScope) (domain.View, error)
	Candidates(context.Context, iam.Principal, domain.ExecutionScope) ([]domain.View, error)
	Hire(context.Context, iam.Principal, string, domain.HireRequest) (domain.View, error)
	Retire(context.Context, iam.Principal, string, domain.LifecycleRequest) (domain.Instance, error)
	Restore(context.Context, iam.Principal, string, domain.LifecycleRequest) (domain.Instance, error)
}
type Config struct {
	Service            Directory
	Cultivation        CultivationService
	Learning           domain.LearningPort
	Records            domain.WorkRecordsPort
	WorkNodeDefinition func(context.Context, iam.Principal, string, string) (WorkNodeDefinition, error)
}
type Handler struct{ config Config }

func New(c Config) *Handler { return &Handler{config: c} }

var methods = map[string]string{
	"/api/v1/employees/definition":         http.MethodGet,
	"/api/v1/employees/save":               http.MethodPost,
	"/api/v1/employees/preview":            http.MethodPost,
	"/api/v1/employees/feedback":           http.MethodPost,
	"/api/v1/employees/feedback/list":      http.MethodGet,
	"/api/v1/employees/set-avatar":         http.MethodPost,
	"/api/v1/employee/worknode-definition": http.MethodGet,
	"/api/v1/employees/list":               http.MethodGet, "/api/v1/employees/get": http.MethodGet, "/api/v1/employees/candidates": http.MethodGet,
	"/api/v1/employees/work-summary": http.MethodGet, "/api/v1/employees/work-records": http.MethodGet, "/api/v1/employees/experience": http.MethodGet, "/api/v1/employees/experience-history": http.MethodGet,
	"/api/v1/employees/hire": http.MethodPost, "/api/v1/employees/retire": http.MethodPost, "/api/v1/employees/restore": http.MethodPost,
	"/api/v1/employees/correct-experience": http.MethodPost, "/api/v1/employees/exclude-experience": http.MethodPost,
	"/api/v1/employees/copy":  http.MethodPost,
	"/api/v1/employees/share": http.MethodPost,
	"/api/v1/cultivation/get": http.MethodGet, "/api/v1/cultivation/save": http.MethodPost, "/api/v1/cultivation/prepare": http.MethodPost,
	"/api/v1/cultivation/edit": http.MethodPost, "/api/v1/cultivation/propose": http.MethodPost, "/api/v1/cultivation/verify": http.MethodPost, "/api/v1/cultivation/apply": http.MethodPost,
}

func (h *Handler) Paths() []string {
	out := []string{}
	for p := range methods {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method, ok := methods[r.URL.Path]
	if !ok {
		h.fail(w, r, 404, "request.not_found")
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		h.fail(w, r, 405, "request.method_not_allowed")
		return
	}
	p, e := authz.Principal(r.Context())
	if e != nil {
		h.fail(w, r, 401, "auth.unauthenticated")
		return
	}
	if h.config.Service == nil {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	// 创建前试做是只读的模型调用，不写幂等回执，因此不要求 Idempotency-Key。
	if r.URL.Path == "/api/v1/employees/preview" {
		h.preview(w, r, p)
		return
	}
	if method == http.MethodPost {
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" {
			h.fail(w, r, 400, "request.idempotency_key_required")
			return
		}
		h.command(w, r, p, key)
		return
	}
	h.query(w, r, p)
}
func (h *Handler) query(w http.ResponseWriter, r *http.Request, p iam.Principal) {
	if strings.HasPrefix(r.URL.Path, cultivationPrefix) {
		h.cultivationQuery(w, r, p)
		return
	}
	if r.URL.Path == "/api/v1/employees/work-summary" {
		h.workSummary(w, r, p)
		return
	}
	if r.URL.Path == "/api/v1/employees/feedback/list" {
		h.feedbackList(w, r, p)
		return
	}
	if r.URL.Path == "/api/v1/employees/definition" {
		h.definition(w, r, p)
		return
	}
	if r.URL.Path == "/api/v1/employee/worknode-definition" {
		h.workNodeDefinition(w, r, p)
		return
	}
	operation := strings.TrimPrefix(r.URL.Path, "/api/v1/employees/")
	fields := []decode.Field{{Name: "workspaceId"}, {Name: "projectId"}, {Name: "audienceKind"}, {Name: "audienceId"}}
	switch operation {
	case "list":
		fields = append(fields, decode.Field{Name: "page"}, decode.Field{Name: "size"}, decode.Field{Name: "lifecycle"}, decode.Field{Name: "kind"})
	case "get":
		fields = append(fields, decode.Field{Name: "employeeId", Required: true})
	case "candidates":
	case "work-records":
		fields = append(fields, decode.Field{Name: "employeeId", Required: true}, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	case "experience", "experience-history":
		fields = append(fields, decode.Field{Name: "employeeId", Required: true}, decode.Field{Name: "entryId", Required: operation == "experience-history"}, decode.Field{Name: "size"}, decode.Field{Name: "cursor"})
		if operation == "experience" {
			fields = append(fields, decode.Field{Name: "query"}, decode.Field{Name: "kind"}, decode.Field{Name: "state"}, decode.Field{Name: "scope"})
		}

	}
	q, e := decode.Query(r, decode.Spec{Fields: fields})
	if e != nil {
		h.failure(w, r, domain.ErrInvalid)
		return
	}
	scope := domain.ExecutionScope{WorkspaceID: q.String("workspaceId"), ProjectID: q.String("projectId"), AudienceKind: q.String("audienceKind"), AudienceID: q.String("audienceId")}
	page, e := q.Pagination()
	if e != nil {
		h.failure(w, r, domain.ErrInvalid)
		return
	}
	switch operation {
	case "list":
		v, err := h.config.Service.List(r.Context(), p, domain.ListRequest{ExecutionScope: scope, Page: page.Page, Size: page.Size, Lifecycle: domain.Lifecycle(q.String("lifecycle")), Kind: domain.Kind(q.String("kind"))})
		if err != nil {
			h.failure(w, r, err)
			return
		}
		response.List(w, r, 200, v.Items, v.Total)
	case "get":
		v, err := h.config.Service.Get(r.Context(), p, q.String("employeeId"), scope)
		h.write(w, r, v, err)
	case "candidates":
		v, err := h.config.Service.Candidates(r.Context(), p, scope)
		h.write(w, r, v, err)
	case "work-records", "experience", "experience-history":
		// 目录所有权先检查；端口随后逐条检查来源与范围，metadata可见不自动授权正文。
		if _, err := h.config.Service.Get(r.Context(), p, q.String("employeeId"), scope); err != nil {
			h.failure(w, r, err)
			return
		}
		if operation == "work-records" {
			if h.config.Records == nil {
				h.failure(w, r, domain.ErrUnavailable)
				return
			}
			v, err := h.config.Records.WorkRecords(r.Context(), p, domain.WorkRecordsQuery{EmployeeID: q.String("employeeId"), ExecutionScope: scope, Page: page.Page, Size: page.Size})
			if err != nil {
				h.failure(w, r, err)
				return
			}
			response.ListWithUnavailableSources(w, r, 200, v.Items, v.Total, v.UnavailableSources)
			return
		}
		if h.config.Learning == nil {
			h.failure(w, r, domain.ErrUnavailable)
			return
		}
		input := domain.ExperienceQuery{Query: q.String("query"), Scope: q.String("scope"), EmployeeID: q.String("employeeId"), EntryID: q.String("entryId"), ExecutionScope: scope, Kind: q.String("kind"), State: q.String("state"), Size: page.Size, Cursor: q.String("cursor")}
		var v any
		var err error
		if operation == "experience-history" {
			v, err = h.config.Learning.ExperienceHistory(r.Context(), p, input)
		} else {
			v, err = h.config.Learning.Experience(r.Context(), p, input)
		}
		h.write(w, r, v, err)
	}
}
func (h *Handler) command(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	if strings.HasPrefix(r.URL.Path, cultivationPrefix) {
		h.cultivationCommand(w, r, p, key)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/api/v1/employees/") {
	case "save":
		h.save(w, r, p, key)
	case "feedback":
		h.feedbackSubmit(w, r, p, key)
	case "copy":
		copier, ok := h.config.Service.(interface {
			Copy(context.Context, iam.Principal, string, domain.CopyRequest) (domain.View, error)
		})
		if !ok {
			h.fail(w, r, 503, "employee.unavailable")
			return
		}
		var input domain.CopyRequest
		if !h.body(w, r, &input) {
			return
		}
		v, e := copier.Copy(r.Context(), p, key, input)
		h.write(w, r, v, e)
	case "share":
		sharer, ok := h.config.Service.(interface {
			Share(context.Context, iam.Principal, string, domain.ShareRequest) (domain.ShareResult, error)
		})
		if !ok {
			h.fail(w, r, 503, "employee.unavailable")
			return
		}
		var input domain.ShareRequest
		if !h.body(w, r, &input) {
			return
		}
		result, e := sharer.Share(r.Context(), p, key, input)
		if e != nil {
			h.failure(w, r, e)
			return
		}
		value, e := h.config.Service.Get(r.Context(), p, input.EmployeeID, input.ExecutionScope)
		if e != nil {
			h.failure(w, r, e)
			return
		}
		h.write(w, r, domain.ShareView{Employee: value, ShareResult: result}, e)
	case "set-avatar":
		var input domain.SetAvatarRequest
		if !h.body(w, r, &input) {
			return
		}
		v, e := h.config.Service.SetAvatar(r.Context(), p, key, input)
		h.write(w, r, v, e)
	case "hire":
		var input domain.HireRequest
		if !h.body(w, r, &input) {
			return
		}
		v, e := h.config.Service.Hire(r.Context(), p, key, input)
		h.write(w, r, v, e)
	case "retire", "restore":
		var input domain.LifecycleRequest
		if !h.body(w, r, &input) {
			return
		}
		var v domain.Instance
		var e error
		if strings.HasSuffix(r.URL.Path, "/retire") {
			v, e = h.config.Service.Retire(r.Context(), p, key, input)
		} else {
			v, e = h.config.Service.Restore(r.Context(), p, key, input)
		}
		h.write(w, r, v, e)
	case "correct-experience":
		var input domain.CorrectExperienceRequest
		if !h.body(w, r, &input) {
			return
		}
		if _, e := h.config.Service.Get(r.Context(), p, input.EmployeeID, input.ExecutionScope); e != nil {
			h.failure(w, r, e)
			return
		}
		if h.config.Learning == nil {
			h.failure(w, r, domain.ErrUnavailable)
			return
		}
		v, e := h.config.Learning.CorrectExperience(r.Context(), p, key, input)
		h.write(w, r, v, e)
	case "exclude-experience":
		var input domain.ExcludeExperienceRequest
		if !h.body(w, r, &input) {
			return
		}
		if _, e := h.config.Service.Get(r.Context(), p, input.EmployeeID, input.ExecutionScope); e != nil {
			h.failure(w, r, e)
			return
		}
		if h.config.Learning == nil {
			h.failure(w, r, domain.ErrUnavailable)
			return
		}
		v, e := h.config.Learning.ExcludeExperience(r.Context(), p, key, input)
		h.write(w, r, v, e)
	}
}
func (h *Handler) body(w http.ResponseWriter, r *http.Request, v any) bool {
	if e := decode.JSONBody(r, v, decode.DefaultBodyLimit); e != nil {
		h.failure(w, r, domain.ErrInvalid)
		return false
	}
	return true
}
func (h *Handler) write(w http.ResponseWriter, r *http.Request, v any, e error) {
	if e != nil {
		h.failure(w, r, e)
		return
	}
	response.OK(w, r, v)
}
var employeeErrorRules = []response.ErrorRule{
	response.Rule(domain.ErrInvalid, http.StatusBadRequest, "employee.invalid_request", "employee.invalid_request"),
	response.Rule(domain.ErrReadOnly, http.StatusForbidden, "employee.read_only", "employee.read_only"),
	{Targets: []error{domain.ErrForbidden, authz.ErrForbidden}, Fault: response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "auth.forbidden"}},
	response.Rule(domain.ErrNotFound, http.StatusNotFound, "employee.not_found", "employee.not_found"),
	response.Rule(domain.ErrIdempotencyConflict, http.StatusConflict, "employee.idempotency_conflict", "employee.idempotency_conflict"),
	response.Rule(domain.ErrRevisionConflict, http.StatusConflict, "employee.revision_conflict", "employee.revision_conflict"),
	response.Rule(domain.ErrNotReady, http.StatusConflict, "employee.not_ready", "employee.not_ready"),
	response.Rule(domain.ErrSourceRuntimeUnavailable, http.StatusServiceUnavailable, "chat.agent_server_unavailable", "chat.agent_server_unavailable"),
	response.Rule(domain.ErrUnavailable, http.StatusServiceUnavailable, "employee.unavailable", "employee.unavailable"),
	response.Rule(domain.ErrPersonalCredentialRequired, http.StatusUnprocessableEntity, "employee.personal_credential_required", "employee.personal_credential_required"),
}

func (h *Handler) failure(w http.ResponseWriter, r *http.Request, e error) {
	defaultFault := response.Fault{Status: http.StatusInternalServerError, Code: "employee.operation_failed", Info: "employee.operation_failed"}
	response.WriteMappedError(w, r, e, defaultFault, employeeErrorRules...)
}
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, status int, code string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: code})
}
