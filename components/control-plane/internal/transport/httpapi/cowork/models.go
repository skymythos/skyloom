package agentshttp

import (
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// modelList 返回平台网关中本工作区可以使用的模型。节点的 Model 必须取自这个列表的 key。
// 它不调用 Worker，所以没有 Worker 时编辑页也能选择模型。
func (h Handler) modelList(w http.ResponseWriter, r *http.Request) {
	workspace := r.URL.Query().Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	values, err := h.Service.WorkerModels(r.Context(), principal, workspace)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.List(w, r, 200, values, len(values))
}
