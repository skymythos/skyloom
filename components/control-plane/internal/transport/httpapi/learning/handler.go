// Package learning 提供文件权威形成操作的 Query/Command API。
package learning

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type Handler struct {
	Service *domain.Service
	Recalls domain.RecallQueries
}

// 内部租约/指纹/草稿不成为公开协议；文件存储仍保留这些恢复事实。
type formationView struct{ Formation domain.Formation }

func (v formationView) MarshalJSON() ([]byte, error) {
	f := v.Formation
	if f.ExperienceIDs == nil {
		f.ExperienceIDs = []string{}
	}
	if f.ExperienceRevisions == nil {
		f.ExperienceRevisions = map[string]uint64{}
	}
	if f.Artifacts == nil {
		f.Artifacts = []domain.Artifact{}
	}
	// 白名单投影防止新增内部恢复字段被嵌入公开协议。
	return json.Marshal(struct {
		Plan                *domain.FormationPlan    `json:"plan,omitempty"`
		SourceDetails       []domain.FormationSource `json:"sourceDetails"`
		Confirmed           bool                     `json:"confirmed"`
		Stage               string                   `json:"stage,omitempty"`
		ID                  string                   `json:"id"`
		EmployeeID          string                   `json:"employeeId"`
		Request             domain.FormRequest       `json:"request"`
		State               string                   `json:"state"`
		Revision            uint64                   `json:"revision"`
		ExperienceIDs       []string                 `json:"experienceIds"`
		ExperienceRevisions map[string]uint64        `json:"experienceRevisions"`
		ExperienceRefs      []domain.ExperienceRef   `json:"experienceRefs,omitempty"`
		Coverage            domain.Coverage          `json:"coverage"`
		Automatic           bool                     `json:"automatic"`
		OutputKind          string                   `json:"outputKind"`
		AssetScope          string                   `json:"assetScope,omitempty"`
		SourceCursor        string                   `json:"sourceCursor,omitempty"`
		Artifacts           []domain.Artifact        `json:"artifacts"`
		FormedEmployeeID    string                   `json:"formedEmployeeId,omitempty"`
		EmployeeConfigured  bool                     `json:"employeeConfigured"`
		FailureCode         string                   `json:"failureCode,omitempty"`
		UpdatedAt           time.Time                `json:"updatedAt"`
	}{f.Plan, f.SourceDetails, f.Confirmed, f.Stage, f.ID, f.EmployeeID, f.Request, f.State, f.Revision, f.ExperienceIDs, f.ExperienceRevisions, f.ExperienceRefs, f.Coverage, f.Automatic, f.OutputKind, f.AssetScope, f.SourceCursor, f.Artifacts, f.FormedEmployeeID, f.EmployeeConfigured, f.FailureCode, f.UpdatedAt})
}

type evidenceView struct {
	ID              string        `json:"id"`
	EmployeeID      string        `json:"employeeId"`
	WorkID          string        `json:"workId"`
	WorkAssociation string        `json:"workAssociation"`
	Source          domain.Source `json:"source"`
	Outcome         string        `json:"outcome"`
	TestsExecuted   bool          `json:"testsExecuted"`
	CapturedAt      time.Time     `json:"capturedAt"`
}

func publicEvidence(records []domain.Evidence) []evidenceView {
	result := make([]evidenceView, 0, len(records))
	for _, v := range records {
		result = append(result, evidenceView{v.ID, v.EmployeeID, v.WorkID, v.WorkAssociation, v.Source, v.Outcome, v.TestsExecuted, v.CapturedAt})
	}
	return result
}

func (h *Handler) Paths() []string {
	return []string{"GET /api/v1/learning/recalls", "GET /api/v1/learning/sources", "GET /api/v1/learning/list", "POST /api/v1/learning/confirm", "GET /api/v1/learning/get", "GET /api/v1/learning/evidence", "POST /api/v1/learning/form", "POST /api/v1/learning/retry"}
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, err := authz.Principal(r.Context())
	if err != nil {
		response.Failure(w, r, response.Fault{Status: 401, Code: "auth.unauthenticated"})
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/learning/recalls" {
		h.recalls(w, r, p)
		return
	}
	if h.Service == nil {
		failure(w, r, employee.ErrUnavailable)
		return
	}
	var value any
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/learning/get", "GET /api/v1/learning/evidence":
		q, e := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "employeeId", Required: true}, {Name: "operationId", Required: r.URL.Path == "/api/v1/learning/get"}}})
		if e != nil {
			failure(w, r, employee.ErrInvalid)
			return
		}
		if r.URL.Path == "/api/v1/learning/evidence" {
			value, err = h.Service.ReadableEvidence(r.Context(), p, q.String("employeeId"))
		} else {
			var f domain.Formation
			f, err = h.Service.Formation(r.Context(), p, q.String("employeeId"), q.String("operationId"))
			value = f
		}
	case "POST /api/v1/learning/form":
		var q domain.FormRequest
		if decode.JSONBody(r, &q, 64<<10) != nil || r.Header.Get("Idempotency-Key") == "" {
			failure(w, r, employee.ErrInvalid)
			return
		}
		value, err = h.Service.Form(r.Context(), p, r.Header.Get("Idempotency-Key"), q)
	case "GET /api/v1/learning/sources", "GET /api/v1/learning/list":
		value, err = h.catalog(r, p)
	case "POST /api/v1/learning/retry", "POST /api/v1/learning/confirm":
		var q struct {
			EmployeeID       string `json:"employeeId"`
			OperationID      string `json:"operationId"`
			ExpectedRevision uint64 `json:"expectedRevision"`
		}
		if decode.JSONBody(r, &q, 4096) != nil || r.Header.Get("Idempotency-Key") == "" {
			failure(w, r, employee.ErrInvalid)
			return
		}
		if r.URL.Path == "/api/v1/learning/confirm" {
			value, err = h.Service.Confirm(r.Context(), p, q.EmployeeID, q.OperationID, r.Header.Get("Idempotency-Key"), q.ExpectedRevision)
		} else {
			value, err = h.Service.Retry(r.Context(), p, q.EmployeeID, q.OperationID, r.Header.Get("Idempotency-Key"), q.ExpectedRevision)
		}
	default:
		response.Failure(w, r, response.Fault{Status: 405, Code: "http.method_not_allowed"})
		return
	}
	if err != nil {
		failure(w, r, err)
		return
	}
	if f, ok := value.(domain.Formation); ok {
		f, err = h.Service.PublicFormation(r.Context(), p, f)
		if err != nil {
			failure(w, r, err)
			return
		}
		value = formationView{Formation: f}
	}
	if page, ok := value.(domain.FormationPage); ok {
		value = publicFormationPage(page)
	}
	if records, ok := value.([]domain.Evidence); ok {
		value = publicEvidence(records)
	}
	response.OK(w, r, value)
}
func failure(w http.ResponseWriter, r *http.Request, err error) {
	status, code := 503, "learning.unavailable"
	switch {
	case errors.Is(err, employee.ErrPersonalCredentialRequired):
		status, code = http.StatusUnprocessableEntity, "learning.personal_credential_required"
	case errors.Is(err, employee.ErrInvalid):
		status, code = 400, "learning.invalid"
	case errors.Is(err, employee.ErrForbidden):
		status, code = 403, "auth.forbidden"
	case errors.Is(err, employee.ErrNotFound):
		status, code = 404, "learning.not_found"
	case errors.Is(err, employee.ErrRevisionConflict), errors.Is(err, employee.ErrIdempotencyConflict):
		status, code = 409, "learning.conflict"
	case errors.Is(err, employee.ErrNotReady):
		status, code = 409, "learning.needs_validation"
	case errors.Is(err, employee.ErrSourceRuntimeUnavailable):
		status, code = 503, "chat.agent_server_unavailable"
	}
	response.Failure(w, r, response.Fault{Status: status, Code: code})
}
