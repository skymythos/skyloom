package capabilityhttp

import (
	"errors"
	"net/http"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// MCPPreview 在当前工作区权限内读取未保存的远程声明，不写入资产或个人凭据。
func (h *Handler) MCPPreview(w http.ResponseWriter, r *http.Request) {
	p, ok := h.commandPrincipal(w, r)
	if !ok {
		return
	}
	var q struct {
		WorkspaceID string     `json:"workspaceId"`
		Source      api.Source `json:"source"`
	}
	if !h.json(w, r, &q) {
		return
	}
	if strings.TrimSpace(q.WorkspaceID) == "" {
		h.invalid(w, r)
		return
	}
	if !p.CanAccessWorkspace(q.WorkspaceID) {
		h.mcpConnectionFailure(w, r, assetlibrary.ErrForbidden)
		return
	}
	if q.Source.Type == "local_mcp" {
		h.mcpLocalUnsupported(w, r)
		return
	}
	if q.Source.Auth.Type != "none" && q.Source.Auth.Type != "header" && q.Source.Auth.Type != "query" {
		h.invalid(w, r)
		return
	}
	source, err := q.Source.RenderParameterBindings(nil)
	if errors.Is(err, api.ErrUnresolvedBinding) {
		h.mcpConnectionFailure(w, r, environmentconfig.ErrMissingKeys)
		return
	}
	if err != nil {
		h.invalid(w, r)
		return
	}
	q.Source = source
	client := h.gatewayClient()
	if client == nil {
		h.mcpConnectionFailure(w, r, environmentconfig.ErrUnavailable)
		return
	}
	result, err := client.Preview(r.Context(), api.PreviewRequest{Source: q.Source})
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) mcpLocalUnsupported(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "marketplace.mcp.local_discovery_unsupported", Info: "Local MCP discovery requires a task runtime."})
}
