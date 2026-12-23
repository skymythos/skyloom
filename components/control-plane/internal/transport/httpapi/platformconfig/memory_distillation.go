package platformconfighttp

import (
	"errors"
	"net/http"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	distillationconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/distillationconfig"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) memoryDistillation(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.MemoryDistillation == nil {
		h.unavailable(w, r, "memory_distillation")
		return
	}
	principal, ok := h.platformAdministrator(w, r)
	if !ok {
		return
	}

	switch operation {
	case "memory-distillation/get":
		if _, err := decode.Query(r, decode.Spec{}); err != nil {
			h.invalid(w, r)
			return
		}
		value, err := h.config.MemoryDistillation.Get(r.Context(), principal)
		h.writeMemoryDistillation(w, r, value, err)
	case "memory-distillation/save":
		var input struct {
			Enabled          *bool   `json:"enabled"`
			ExpectedRevision *uint64 `json:"expectedRevision"`
		}
		if !h.json(w, r, &input) {
			return
		}
		if input.Enabled == nil || input.ExpectedRevision == nil {
			h.invalid(w, r)
			return
		}
		value, err := h.config.MemoryDistillation.Save(r.Context(), principal, distillationconfig.SaveRequest{
			Enabled: *input.Enabled, ExpectedRevision: *input.ExpectedRevision,
		})
		h.writeMemoryDistillation(w, r, value, err)
	}
}

func (h *Handler) platformAdministrator(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	value, accepted := h.principal(w, r, true)
	if !accepted {
		return iam.Principal{}, false
	}
	if !distillationconfig.CanConfigureContext(r.Context(), value) {
		h.authFailure(w, r, authz.ErrForbidden)
		return iam.Principal{}, false
	}
	return value, true
}

func (h *Handler) writeMemoryDistillation(w http.ResponseWriter, r *http.Request, value distillationconfig.Overview, err error) {
	if err == nil {
		response.OK(w, r, value)
		return
	}
	switch {
	case errors.Is(err, distillationconfig.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, distillationconfig.ErrInvalid):
		h.invalid(w, r)
	case errors.Is(err, distillationconfig.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "memory_distillation.revision_conflict", Info: "Memory distillation configuration changed; refresh and retry."})
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "memory_distillation.operation_failed", Info: "Memory distillation configuration operation failed."})
	}
}
