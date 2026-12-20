package platformconfighttp

import (
	"context"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const personalModelKeysPrefix = prefix + "skybot/personal-model-keys/"

type personalModelKeySession func(context.Context, *http.Request) (iam.Principal, bool)

// RegisterPersonalModelKeys attaches the browser-only family to the Console mux.
// The subtree handles unknown operations so their responses cannot fall through to the SPA.
func (h *Handler) RegisterPersonalModelKeys(mux *http.ServeMux, authenticate personalModelKeySession, store idempotency.Store) {
	operations := map[string]struct {
		method  string
		handler http.Handler
	}{
		personalModelKeysPrefix + "status": {http.MethodGet, http.HandlerFunc(h.personalModelKeyStatus)},
		personalModelKeysPrefix + "set":    {http.MethodPost, personalModelKeyCommand(store, h.personalModelKeySet)},
		personalModelKeysPrefix + "delete": {http.MethodPost, personalModelKeyCommand(store, h.personalModelKeyDelete)},
	}
	mux.HandleFunc(personalModelKeysPrefix, func(w http.ResponseWriter, r *http.Request) {
		operation, exists := operations[r.URL.Path]
		if !exists {
			response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "request.not_found", Info: "The requested operation was not found."})
			return
		}
		if r.Method != operation.method {
			w.Header().Set("Allow", operation.method)
			response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method_not_allowed", Info: "This operation does not support that HTTP method."})
			return
		}
		principal, ok := h.authenticatePersonalModelKeys(w, r, authenticate)
		if !ok {
			return
		}
		if _, err := decode.Query(r, decode.Spec{}); err != nil {
			h.invalid(w, r)
			return
		}
		if h.config.LLMGateways == nil {
			h.unavailable(w, r, "skybot_personal_model_keys")
			return
		}
		r = r.WithContext(iam.WithPrincipal(r.Context(), principal))
		operation.handler.ServeHTTP(w, r)
	})
}

func (h *Handler) authenticatePersonalModelKeys(w http.ResponseWriter, r *http.Request, authenticate personalModelKeySession) (iam.Principal, bool) {
	if !sameOriginPersonalModelKeys(r) {
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "auth.invalid_origin", Info: "A same-origin browser request is required."})
		return iam.Principal{}, false
	}
	principal, ok := authenticate(r.Context(), r)
	if !ok || principal.SubjectID == "" {
		h.authFailure(w, r, authz.ErrUnauthenticated)
		return iam.Principal{}, false
	}
	if principal.Status != iam.UserActive || principal.IsService() {
		h.authFailure(w, r, authz.ErrForbidden)
		return iam.Principal{}, false
	}
	return principal, true
}

func personalModelKeyCommand(store idempotency.Store, next http.HandlerFunc) http.Handler {
	command := idempotency.Middleware(store, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
			response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.idempotency_key_required", Info: "Idempotency-Key is required for commands."})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, decode.DefaultBodyLimit)
		command.ServeHTTP(w, r)
	})
}

func sameOriginPersonalModelKeys(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	if site == "cross-site" || site == "same-site" {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return r.Method == http.MethodGet
	}
	if len(origins) != 1 {
		return false
	}
	// TLS may terminate at the Console ingress. Compare the external host
	// directly without accepting a caller-supplied forwarded host.
	return strings.EqualFold(origins[0], "https://"+r.Host) ||
		r.TLS == nil && strings.EqualFold(origins[0], "http://"+r.Host)
}

func (h *Handler) personalModelKeyStatus(w http.ResponseWriter, r *http.Request) {
	values, err := h.config.LLMGateways.StatusPersonalModelKeys(r.Context())
	if err != nil {
		h.gatewayFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, values, len(values))
}

func (h *Handler) personalModelKeySet(w http.ResponseWriter, r *http.Request) {
	var input struct {
		GatewayID        string  `json:"gatewayId"`
		APIKey           string  `json:"apiKey"`
		ExpectedRevision *uint64 `json:"expectedRevision"`
	}
	if !h.json(w, r, &input) {
		return
	}
	if input.ExpectedRevision == nil {
		h.invalid(w, r)
		return
	}
	value, err := h.config.LLMGateways.SetPersonalModelKey(r.Context(), llmgateway.SetCredentialRequest{
		GatewayID: input.GatewayID, APIKey: input.APIKey, ExpectedRevision: *input.ExpectedRevision,
	})
	h.writeGateway(w, r, value, err)
}

func (h *Handler) personalModelKeyDelete(w http.ResponseWriter, r *http.Request) {
	var request llmgateway.DeleteCredentialRequest
	if !h.json(w, r, &request) {
		return
	}
	value, err := h.config.LLMGateways.DeletePersonalModelKey(r.Context(), request)
	h.writeGateway(w, r, value, err)
}
