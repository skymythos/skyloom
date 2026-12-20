package identityhttp

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) onboardingRequirements(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireMethod(w, r, http.MethodGet) || !validQuery(w, r, decode.Spec{}) {
		return
	}
	if _, ok := h.principal(w, r); !ok {
		return
	}
	response.OK(w, r, struct {
		EmbeddingRequired bool `json:"embeddingRequired"`
	}{h.embeddingRequired})
}
