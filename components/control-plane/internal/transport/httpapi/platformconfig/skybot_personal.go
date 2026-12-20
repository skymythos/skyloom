package platformconfighttp

import (
	"errors"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) skybotPersonalSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.platformAdministrator(w, r); !ok {
		return
	}
	settings := h.config.SkybotPersonal
	if settings == nil {
		h.unavailable(w, r, "skybot_personal_runner")
		return
	}
	if _, err := decode.Query(r, decode.Spec{}); err != nil {
		h.invalid(w, r)
		return
	}
	if r.Method == http.MethodGet {
		value, err := settings.PlatformSettings(r.Context())
		h.writeSkybotPersonalSettings(w, r, value, err)
		return
	}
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
	value, err := settings.SavePlatformSettings(r.Context(), *input.Enabled, *input.ExpectedRevision)
	h.writeSkybotPersonalSettings(w, r, value, err)
}

func (h *Handler) writeSkybotPersonalSettings(w http.ResponseWriter, r *http.Request, value skybotpersonal.Settings, err error) {
	if err == nil {
		response.OK(w, r, value)
		return
	}
	if errors.Is(err, skybotpersonal.ErrConflict) {
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "skybot_personal_runner.revision_conflict", Info: "Personal Runner settings changed. Refresh and try again."})
		return
	}
	h.unavailable(w, r, "skybot_personal_runner")
}
