package platformcli

import (
	"encoding/json"
	"net/http"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (h *Handler) handleTasksList(w http.ResponseWriter, r *http.Request, claims Claims, _ iam.Principal) {
	if h.cfg.QueryTools == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "tasks.unavailable")
		return
	}
	var payload map[string]any
	if !decodeLenientOrEmptyJSON(w, r, &payload) {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: "workspace_tasks", Version: "v1"})
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "tasks.unavailable")
		return
	}
	scopeID := claims.ExecutionID
	if scopeID == "" {
		scopeID = claims.WorkspaceID
	}
	queries, err := h.cfg.QueryTools.ResolveForTurn(r.Context(), authorizer, workspaceagent.QueryToolAuthorizationRequest{
		TurnID:      scopeID,
		WorkspaceID: claims.WorkspaceID,
	})
	if err != nil || len(queries) == 0 {
		writeErrorJSON(w, http.StatusForbidden, "tasks.forbidden")
		return
	}
	payload["workspaceId"] = claims.WorkspaceID
	args, err := json.Marshal(payload)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	d := queries[0].Definition()
	raw, err := queries[0].ExecuteQuery(r.Context(), workspaceagent.QueryToolCall{
		TurnID:      scopeID,
		WorkspaceID: claims.WorkspaceID,
		Name:        d.Name,
		Version:     d.Version,
		Arguments:   args,
	})
	if err != nil {
		writeErrorJSON(w, mapToolErrorStatus(err), mapToolErrorCode(err))
		return
	}
	writeRawJSON(w, http.StatusOK, raw)
}
