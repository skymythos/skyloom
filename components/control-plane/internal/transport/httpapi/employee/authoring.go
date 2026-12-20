package employee

import (
	"context"
	"errors"
	"net/http"
	"time"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

type authoringDirectory interface {
	Definition(context.Context, iam.Principal, string, domain.ExecutionScope) (domain.Definition, error)
	Save(context.Context, iam.Principal, string, domain.SaveRequest) (domain.View, error)
}

type previewDirectory interface {
	Preview(context.Context, iam.Principal, domain.PreviewRequest) (domain.PreviewResult, error)
}

// preview 只执行一次不落库的草稿试做；失败时返回固定错误码，不回传模型或 Skill 正文。
func (h *Handler) preview(w http.ResponseWriter, r *http.Request, p iam.Principal) {
	service, ok := h.config.Service.(previewDirectory)
	if !ok {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	var input domain.PreviewRequest
	if !h.body(w, r, &input) {
		return
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(11 * time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	v, err := service.Preview(r.Context(), p, input)
	h.write(w, r, v, err)
}

func (h *Handler) definition(w http.ResponseWriter, r *http.Request, p iam.Principal) {
	service, ok := h.config.Service.(authoringDirectory)
	if !ok {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	q, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "employeeId", Required: true}, {Name: "workspaceId"}}})
	if err != nil {
		h.fail(w, r, 400, "employee.invalid_request")
		return
	}
	v, err := service.Definition(r.Context(), p, q.String("employeeId"), domain.ExecutionScope{WorkspaceID: q.String("workspaceId")})
	h.write(w, r, v, err)
}
func (h *Handler) save(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	service, ok := h.config.Service.(authoringDirectory)
	if !ok {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	var input domain.SaveRequest
	if !h.body(w, r, &input) {
		return
	}
	v, err := service.Save(r.Context(), p, key, input)
	h.write(w, r, v, err)
}
