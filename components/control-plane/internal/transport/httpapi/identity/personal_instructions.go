package identityhttp

import (
	"net/http"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) personalInstructionsGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireMethod(w, r, http.MethodGet) || !validQuery(w, r, decode.Spec{}) {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok || !h.hasPersonalInstructions(w, r) {
		return
	}
	value, err := h.personalInstructions.GetPersonalInstructions(r.Context(), principal)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

type savePersonalInstructionsRequest struct {
	Text             *string `json:"text"`
	Enabled          *bool   `json:"enabled"`
	ExpectedRevision *uint64 `json:"expectedRevision"`
}

func (h *Handler) personalInstructionsSave(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok || !h.hasPersonalInstructions(w, r) {
		return
	}
	var input savePersonalInstructionsRequest
	if !jsonBody(w, r, &input) {
		return
	}
	if input.Text == nil || input.Enabled == nil || input.ExpectedRevision == nil {
		invalidRequest(w, r)
		return
	}
	value, err := h.personalInstructions.SavePersonalInstructions(r.Context(), principal, iam.SavePersonalInstructionsInput{
		Text: *input.Text, Enabled: *input.Enabled, ExpectedRevision: *input.ExpectedRevision,
	})
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

type personalInstructionsHistoryResponse struct {
	Items []iam.PersonalInstructions `json:"items"`
}

func (h *Handler) personalInstructionsHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireMethod(w, r, http.MethodGet) || !validQuery(w, r, decode.Spec{}) {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok || !h.hasPersonalInstructions(w, r) {
		return
	}
	items, err := h.personalInstructions.ListPersonalInstructionVersions(r.Context(), principal)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, personalInstructionsHistoryResponse{Items: items})
}

func (h *Handler) hasPersonalInstructions(w http.ResponseWriter, r *http.Request) bool {
	if h.personalInstructions != nil {
		return true
	}
	unavailable(w, r)
	return false
}
