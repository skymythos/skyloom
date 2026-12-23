package agentshttp

import (
	"encoding/json"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"io"
	"net/http"
	"strings"
)

// AttemptAuthorizationHandler 是仅返回准入判定的内部入口，凭据由控制面签发。
func (h Handler) AttemptAuthorizationHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body automation.AttemptAuthorizationCheck
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(&struct{}{}) != io.EOF || body.NodeID == "" || body.Digest == "" || body.RunID == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if h.Service == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := h.Service.AuthorizeAttempt(r.Context(), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), body); err != nil {
		failure(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
