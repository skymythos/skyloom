package capabilityhttp

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// MCPToolCatalog 列出当前用户可选择的工具，包含此前取消的工具。
func (h *Handler) MCPToolCatalog(w http.ResponseWriter, r *http.Request) {
	h.mcpToolPolicy(w, r, false)
}

// MCPToolPolicySave 只替换个人工具范围；资产版本和管理员状态保持不变。
func (h *Handler) MCPToolPolicySave(w http.ResponseWriter, r *http.Request) {
	h.mcpToolPolicy(w, r, true)
}

func (h *Handler) mcpToolPolicy(w http.ResponseWriter, r *http.Request, save bool) {
	p, ok := h.commandPrincipal(w, r)
	if !ok {
		return
	}
	var q struct {
		mcpConnectionRequest
		AllowedTools []string `json:"allowedTools"`
	}
	if !h.json(w, r, &q) {
		return
	}
	if save && q.AllowedTools == nil {
		h.invalid(w, r)
		return
	}
	binding, err := h.resolveMCPBinding(r.Context(), p, q.mcpConnectionRequest)
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	client := h.gatewayClient()
	if client == nil {
		h.mcpConnectionFailure(w, r, environmentconfig.ErrUnavailable)
		return
	}
	var result any
	if save {
		result, err = client.SaveToolPolicy(r.Context(), api.ToolPolicyRequest{Binding: binding, AllowedTools: q.AllowedTools})
	} else {
		result, err = client.ToolCatalog(r.Context(), binding)
	}
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}
