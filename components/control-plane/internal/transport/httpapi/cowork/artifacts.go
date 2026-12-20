package agentshttp

import (
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// artifactDownload 返回 Run 一个产物的预签名下载链接和过期时间。
func (h Handler) artifactDownload(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	workspace := query.Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	value, err := h.Service.ArtifactURL(r.Context(), principal, workspace, query.Get("runId"), query.Get("uri"))
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
