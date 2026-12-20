package employee

import (
	"context"
	"errors"
	"net/http"
	"strings"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// CultivationService 是培养草稿的 Query/Command 端口；HTTP 只负责解码、幂等键和固定错误码。
type CultivationService interface {
	CultivationGet(context.Context, iam.Principal, string, domain.ExecutionScope) (domain.Cultivation, error)
	CultivationSave(context.Context, iam.Principal, string, domain.CultivationSaveRequest) (domain.Cultivation, error)
	CultivationPrepare(context.Context, iam.Principal, string, domain.CultivationPrepareRequest) (domain.Cultivation, error)
	CultivationEdit(context.Context, iam.Principal, string, domain.CultivationEditRequest) (domain.Cultivation, error)
	CultivationPropose(context.Context, iam.Principal, string, domain.CultivationProposeRequest) (domain.Cultivation, error)
	CultivationVerify(context.Context, iam.Principal, string, domain.CultivationVerifyRequest) (domain.Cultivation, error)
	CultivationApply(context.Context, iam.Principal, string, domain.CultivationApplyRequest) (domain.Cultivation, error)
}

const cultivationPrefix = "/api/v1/cultivation/"

func (h *Handler) cultivationQuery(w http.ResponseWriter, r *http.Request, p iam.Principal) {
	if h.config.Cultivation == nil {
		h.cultivationFailure(w, r, domain.ErrUnavailable)
		return
	}
	q, err := decode.Query(r, decode.Spec{Fields: []decode.Field{
		{Name: "employeeId", Required: true}, {Name: "workspaceId"}, {Name: "projectId"}, {Name: "audienceKind"}, {Name: "audienceId"},
	}})
	if err != nil {
		h.cultivationFailure(w, r, domain.ErrInvalid)
		return
	}
	scope := domain.ExecutionScope{WorkspaceID: q.String("workspaceId"), ProjectID: q.String("projectId"), AudienceKind: q.String("audienceKind"), AudienceID: q.String("audienceId")}
	v, err := h.config.Cultivation.CultivationGet(r.Context(), p, q.String("employeeId"), scope)
	h.writeCultivation(w, r, v, err)
}

func (h *Handler) cultivationCommand(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	if h.config.Cultivation == nil {
		h.cultivationFailure(w, r, domain.ErrUnavailable)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, cultivationPrefix) {
	case "save":
		h.cultivationSave(w, r, p, key)
	case "prepare":
		h.cultivationPrepare(w, r, p, key)
	case "edit":
		h.cultivationEdit(w, r, p, key)
	case "propose":
		h.cultivationPropose(w, r, p, key)
	case "verify":
		h.cultivationVerify(w, r, p, key)
	case "apply":
		h.cultivationApply(w, r, p, key)
	}
}

func (h *Handler) cultivationSave(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	var input domain.CultivationSaveRequest
	if !h.body(w, r, &input) {
		return
	}
	v, err := h.config.Cultivation.CultivationSave(r.Context(), p, key, input)
	h.writeCultivation(w, r, v, err)
}

func (h *Handler) cultivationPrepare(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	var input domain.CultivationPrepareRequest
	if !h.body(w, r, &input) {
		return
	}
	v, err := h.config.Cultivation.CultivationPrepare(r.Context(), p, key, input)
	h.writeCultivation(w, r, v, err)
}

func (h *Handler) cultivationEdit(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	var input domain.CultivationEditRequest
	if !h.body(w, r, &input) {
		return
	}
	v, err := h.config.Cultivation.CultivationEdit(r.Context(), p, key, input)
	h.writeCultivation(w, r, v, err)
}

func (h *Handler) cultivationPropose(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	var input domain.CultivationProposeRequest
	if !h.body(w, r, &input) {
		return
	}
	v, err := h.config.Cultivation.CultivationPropose(r.Context(), p, key, input)
	h.writeCultivation(w, r, v, err)
}

func (h *Handler) cultivationVerify(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	var input domain.CultivationVerifyRequest
	if !h.body(w, r, &input) {
		return
	}
	v, err := h.config.Cultivation.CultivationVerify(r.Context(), p, key, input)
	h.writeCultivation(w, r, v, err)
}

func (h *Handler) cultivationApply(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	var input domain.CultivationApplyRequest
	if !h.body(w, r, &input) {
		return
	}
	v, err := h.config.Cultivation.CultivationApply(r.Context(), p, key, input)
	h.writeCultivation(w, r, v, err)
}

func (h *Handler) writeCultivation(w http.ResponseWriter, r *http.Request, value domain.Cultivation, err error) {
	if err != nil {
		h.cultivationFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) cultivationFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalid):
		h.fail(w, r, 400, "cultivation.invalid")
	case errors.Is(err, domain.ErrReadOnly):
		h.fail(w, r, 403, "cultivation.read_only")
	case errors.Is(err, domain.ErrForbidden):
		h.fail(w, r, 403, "auth.forbidden")
	case errors.Is(err, domain.ErrNotFound):
		h.fail(w, r, 404, "cultivation.not_found")
	case errors.Is(err, domain.ErrIdempotencyConflict):
		h.fail(w, r, 409, "cultivation.conflict")
	case errors.Is(err, domain.ErrRevisionConflict):
		h.fail(w, r, 409, "cultivation.employee_conflict")
	case errors.Is(err, domain.ErrNotReady):
		h.fail(w, r, 409, "cultivation.suggestion_unverified")
	case errors.Is(err, domain.ErrUnavailable):
		h.fail(w, r, 503, "cultivation.unavailable")
	case errors.Is(err, domain.ErrPersonalCredentialRequired):
		h.fail(w, r, 422, "personal_credential_required")
	default:
		h.fail(w, r, 500, "cultivation.operation_failed")
	}
}
