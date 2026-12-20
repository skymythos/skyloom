package autopilothttp

import (
	"net/http"
	"strconv"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type publicationWorkspaceBody struct {
	WorkspaceID string `json:"workspaceId"`
}

func (h Handler) previewAgentRelease(w http.ResponseWriter, r *http.Request, agentID string) {
	body, ok := decodeJSON[publicationWorkspaceBody](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), body.WorkspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	preview, err := h.Service.PreviewAgentRelease(r.Context(), principal, body.WorkspaceID, agentID)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, preview)
}

func (h Handler) listPublishedAgents(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	workspaceID := query.Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	list, next, err := h.Service.ListPublishedAgents(r.Context(), principal, workspaceID, query.Get("search"), query.Get("cursor"))
	if err != nil {
		fail(w, r, err)
		return
	}
	response.ListPage(w, r, http.StatusOK, list, len(list), next)
}

func (h Handler) previewEmployeeImport(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[autopilot.EmployeeImportRequest](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), body.WorkspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	preview, err := h.Service.PreviewEmployeeImport(r.Context(), principal, body)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, preview)
}

func (h Handler) applyEmployeeImport(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[autopilot.ApplyEmployeeImportRequest](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), body.WorkspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	saved, err := h.Service.ApplyEmployeeImport(r.Context(), principal, body)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, saved)
}

type availabilityBody struct {
	WorkspaceID  string                        `json:"workspaceId"`
	Availability autopilot.ReleaseAvailability `json:"availability"`
}

func (h Handler) setReleaseAvailability(w http.ResponseWriter, r *http.Request, agentID, rawVersion string) {
	version, err := strconv.Atoi(rawVersion)
	if err != nil {
		fail(w, r, autopilot.ErrInvalid)
		return
	}
	body, ok := decodeJSON[availabilityBody](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), body.WorkspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	if err := h.Service.SetReleaseAvailability(r.Context(), principal, body.WorkspaceID, agentID, version, body.Availability); err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, map[string]autopilot.ReleaseAvailability{"availability": body.Availability})
}

func (h Handler) listAgentUsage(w http.ResponseWriter, r *http.Request, agentID string) {
	query := r.URL.Query()
	workspaceID := query.Get("workspaceId")
	principal, err := authz.RequireWorkspaceWriter(r.Context(), workspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	var version int
	if raw := query.Get("version"); raw != "" {
		version, err = strconv.Atoi(raw)
		if version < 1 || err != nil {
			fail(w, r, autopilot.ErrInvalid)
			return
		}
	}
	list, err := h.Service.ListAgentUsage(r.Context(), principal, workspaceID, agentID, version)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, list, len(list))
}
