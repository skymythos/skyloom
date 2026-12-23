// Package systemskillhttp exposes the public Skill's System classification.
// Authentication middleware supplies the Principal; the Registry owns policy.
package systemskillhttp

import (
	"context"
	"errors"
	"net/http"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type Settings interface {
	GetSystemSetting(context.Context, iam.Principal, string) (capabilityregistry.SystemSetting, error)
	SaveSystemSetting(context.Context, iam.Principal, capabilityregistry.SystemSettingSaveRequest) (capabilityregistry.SystemSetting, error)
}

type Handler struct{ settings Settings }

func New(settings Settings) *Handler { return &Handler{settings: settings} }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.settings == nil {
		response.Failure(w, r, response.Fault{Status: 503, Code: "skill.system.unavailable", Info: "System Skill settings are unavailable."})
		return
	}
	switch r.URL.Path {
	case "/api/v1/skill/system-settings-get":
		if r.Method != http.MethodGet {
			h.methodNotAllowed(w, r, http.MethodGet)
			return
		}
		h.get(w, r)
	case "/api/v1/skill/system-settings-save":
		if r.Method != http.MethodPost {
			h.methodNotAllowed(w, r, http.MethodPost)
			return
		}
		h.save(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: 404, Code: "request.not_found", Info: "The operation was not found."})
	}
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.failure(w, r, err)
		return
	}
	query, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "capabilityId", Required: true}}})
	if err != nil || query.String("capabilityId") == "" {
		h.failure(w, r, capabilityregistry.ErrInvalid)
		return
	}
	setting, err := h.settings.GetSystemSetting(r.Context(), principal, query.String("capabilityId"))
	if err != nil {
		h.failure(w, r, err)
		return
	}
	response.OK(w, r, setting)
}

func (h *Handler) save(w http.ResponseWriter, r *http.Request) {
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.failure(w, r, err)
		return
	}
	var body struct {
		CapabilityID     string  `json:"capabilityId"`
		System           *bool   `json:"system"`
		Enabled          *bool   `json:"enabled"`
		ExpectedRevision *uint64 `json:"expectedRevision"`
	}
	if err := decode.JSONBody(r, &body, decode.DefaultBodyLimit); err != nil || body.CapabilityID == "" || body.System == nil || body.Enabled == nil || body.ExpectedRevision == nil {
		h.failure(w, r, capabilityregistry.ErrInvalid)
		return
	}
	setting, err := h.settings.SaveSystemSetting(r.Context(), principal, capabilityregistry.SystemSettingSaveRequest{CapabilityID: body.CapabilityID, System: *body.System, Enabled: *body.Enabled, ExpectedRevision: *body.ExpectedRevision})
	if err != nil {
		h.failure(w, r, err)
		return
	}
	response.OK(w, r, setting)
}

func (h *Handler) methodNotAllowed(w http.ResponseWriter, r *http.Request, method string) {
	w.Header().Set("Allow", method)
	response.Failure(w, r, response.Fault{Status: 405, Code: "request.method_not_allowed", Info: "This operation does not support that HTTP method."})
}

func (h *Handler) failure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, authz.ErrUnauthenticated):
		response.Failure(w, r, response.Fault{Status: 401, Code: "auth.unauthenticated", Info: "Authentication is required."})
	case errors.Is(err, capabilityregistry.ErrForbidden):
		response.Failure(w, r, response.Fault{Status: 403, Code: "skill.system.forbidden", Info: "You cannot change this System Skill."})
	case errors.Is(err, capabilityregistry.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: 404, Code: "skill.system.not_found", Info: "The published public Skill was not found."})
	case errors.Is(err, capabilityregistry.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: 409, Code: "skill.system.revision_conflict", Info: "The System Skill setting has changed."})
	case errors.Is(err, capabilityregistry.ErrInvalid):
		response.Failure(w, r, response.Fault{Status: 400, Code: "skill.system.invalid", Info: "A published public Skill and valid setting are required."})
	default:
		response.Failure(w, r, response.Fault{Status: 500, Code: "skill.system.failed", Info: "System Skill setting operation failed."})
	}
}
