package agentshttp

import (
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// flowTrigger 返回已发布编排的触发方式。Webhook 的签名密钥只返回给工作区管理员。
func (h Handler) flowTrigger(w http.ResponseWriter, r *http.Request) {
	workspace := r.URL.Query().Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	value, err := h.Service.FlowTrigger(r.Context(), principal, workspace, r.URL.Query().Get("definitionId"))
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
