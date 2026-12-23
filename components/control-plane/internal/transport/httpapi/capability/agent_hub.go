package capabilityhttp

import (
	"encoding/json"
	"net/http"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// Agent Hub 只开放托管角色；历史资产不删除，内部会话仍可读取原 Release。
func (h *Handler) agentHubContent(w http.ResponseWriter, r *http.Request, kind assetlibrary.Kind, content json.RawMessage) bool {
	if kind != assetlibrary.KindAgent || assetlibrary.IsManagedRoleContent(content) {
		return true
	}
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "marketplace.agent.managed_role_required", Info: "Agent Hub only accepts Fusion managed roles."})
	return false
}

func (h *Handler) agentHubMutationTarget(w http.ResponseWriter, r *http.Request, principal iam.Principal, id string) (assetlibrary.Asset, bool) {
	asset, err := h.config.Marketplace.Get(r.Context(), principal, id)
	if err != nil {
		h.marketplaceFailure(w, r, err)
		return assetlibrary.Asset{}, false
	}
	if asset.Kind == assetlibrary.KindAgent && (!assetlibrary.IsManagedRoleAsset(asset) || asset.Draft != nil && !assetlibrary.IsManagedRoleContent(asset.Draft.Content)) {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "marketplace.agent.managed_role_required", Info: "Agent Hub only accepts Fusion managed roles."})
		return assetlibrary.Asset{}, false
	}
	return asset, true
}

func agentHubAssets(items []assetlibrary.Asset) []assetlibrary.Asset {
	visible := make([]assetlibrary.Asset, 0, len(items))
	for _, item := range items {
		if item.Kind != assetlibrary.KindAgent || assetlibrary.IsManagedRoleAsset(item) {
			visible = append(visible, item)
		}
	}
	return visible
}
