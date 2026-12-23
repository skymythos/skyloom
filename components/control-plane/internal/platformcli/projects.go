package platformcli

import (
	"encoding/json"
	"net/http"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (h *Handler) handleProjectsLookup(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	h.callProjectTool(w, r, claims, principal, "project_lookup__v1")
}

func (h *Handler) handleProjectsRepositories(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	h.callProjectTool(w, r, claims, principal, "project_repositories__v1")
}

func (h *Handler) callProjectTool(
	w http.ResponseWriter,
	r *http.Request,
	claims Claims,
	principal iam.Principal,
	toolName string,
) {
	if h.cfg.Projects == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "projects.unavailable")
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
	args, err := json.Marshal(payload)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	// 显式固定平台执行环境，防止项目查询按项目绑定跳转到用户开发机。
	ctx := executionenvironment.WithMachine(r.Context(), "")
	turn, scopeID := newTurnScope(claims, principal)
	tools, _, err := h.cfg.Projects.ResolveProjectTools(ctx, principal, turn)
	if err != nil {
		writeErrorJSON(w, mapToolErrorStatus(err), mapToolErrorCode(err))
		return
	}
	out, status, errCode := executeRuntimeTool(ctx, tools, toolName, claims, scopeID, args)
	if errCode != "" {
		writeErrorJSON(w, status, errCode)
		return
	}
	writeRawJSON(w, http.StatusOK, out)
}
