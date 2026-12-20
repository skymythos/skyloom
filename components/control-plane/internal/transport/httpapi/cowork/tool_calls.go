package agentshttp

import (
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h Handler) toolCalls(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	workspace := query.Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	page, err := h.Service.ListToolCalls(r.Context(), principal, workspace, query.Get("runId"), query.Get("nodeId"), query.Get("attemptId"), query.Get("after"))
	if err != nil {
		failure(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.OK(w, r, page)
}

type toolContentRequest struct {
	WorkspaceID string `json:"workspaceId"`
	RunID       string `json:"runId"`
	CallID      string `json:"callId"`
	Reveal      bool   `json:"reveal"`
}

func (h Handler) toolContent(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[toolContentRequest](w, r)
	if !ok {
		return
	}
	if !request.Reveal {
		failure(w, r, agentsservice.ErrInvalid)
		return
	}
	principal, err := authz.RequireWorkspace(r.Context(), request.WorkspaceID)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	call, err := h.Service.ToolCallContent(r.Context(), principal, request.WorkspaceID, request.RunID, request.CallID)
	if err != nil {
		failure(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.OK(w, r, call)
}
