package capabilityhttp

import (
	"context"
	"encoding/json"
	"net/http"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// TemplateAssignmentValidator 与执行库共用 Employee 来源和当前权限校验。
type TemplateAssignmentValidator interface {
	ValidateMarketplaceSources(context.Context, iam.Principal, assetlibrary.Asset, string, json.RawMessage) error
}

func (h *Handler) templateAssignment(w http.ResponseWriter, r *http.Request, p iam.Principal, asset assetlibrary.Asset, workspace string, content json.RawMessage) bool {
	if asset.Kind != assetlibrary.KindFlow && asset.Kind != assetlibrary.KindWorkNode {
		return true
	}
	if workspace == "" {
		workspace = asset.MaintenanceWorkspaceID
	}
	if !templateWorkspaceAllowed(p, asset, workspace) {
		h.marketplaceFailure(w, r, assetlibrary.ErrForbidden)
		return false
	}
	if h.config.TemplateAssignments == nil {
		h.marketplaceFailure(w, r, assetlibrary.ErrInvalid)
		return false
	}
	if err := h.config.TemplateAssignments.ValidateMarketplaceSources(r.Context(), p, asset, workspace, content); err != nil {
		h.marketplaceFailure(w, r, err)
		return false
	}
	return true
}
func assetDraftContent(asset assetlibrary.Asset) json.RawMessage {
	if asset.Draft != nil {
		return asset.Draft.Content
	}
	return nil
}

func templateWorkspaceAllowed(p iam.Principal, asset assetlibrary.Asset, workspace string) bool {
	if workspace != "" {
		return p.CanWriteWorkspace(workspace)
	}
	return asset.ID != ""
}
