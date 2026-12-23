package platformconfighttp

import (
	"errors"
	"net/http"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) assistantRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.principal(w, r, true)
	if !ok {
		return
	}
	settings := h.config.AssistantRuntimeSettings
	if settings == nil {
		h.unavailable(w, r, "assistant_runtime_settings")
		return
	}
	if _, err := decode.Query(r, decode.Spec{}); err != nil {
		h.invalid(w, r)
		return
	}
	if r.Method == http.MethodGet {
		value, err := settings.Get(r.Context(), principal)
		h.writeAssistantRuntimeSettings(w, r, value, err)
		return
	}
	var input struct {
		TurnTimeoutMinutes *int                     `json:"turnTimeoutMinutes"`
		SmartApprovalModel *workspaceagent.ModelRef `json:"smartApprovalModel"`
		ExpectedRevision   *uint64                  `json:"expectedRevision"`
	}
	if !h.json(w, r, &input) {
		return
	}
	if input.TurnTimeoutMinutes == nil || input.ExpectedRevision == nil {
		h.invalid(w, r)
		return
	}
	value, err := settings.Save(r.Context(), principal, workspaceagent.SaveRuntimeSettingsRequest{
		TurnTimeoutMinutes: *input.TurnTimeoutMinutes,
		SmartApprovalModel: input.SmartApprovalModel,
		ExpectedRevision:   *input.ExpectedRevision,
	})
	h.writeAssistantRuntimeSettings(w, r, value, err)
}

func (h *Handler) writeAssistantRuntimeSettings(w http.ResponseWriter, r *http.Request, value workspaceagent.RuntimeSettings, err error) {
	if err == nil {
		response.OK(w, r, value)
		return
	}
	switch {
	case errors.Is(err, workspaceagent.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, workspaceagent.ErrInvalid):
		h.invalid(w, r)
	case errors.Is(err, workspaceagent.ErrConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "assistant_runtime_settings.revision_conflict", Info: "Assistant runtime settings changed. Refresh and try again."})
	default:
		h.unavailable(w, r, "assistant_runtime_settings")
	}
}
