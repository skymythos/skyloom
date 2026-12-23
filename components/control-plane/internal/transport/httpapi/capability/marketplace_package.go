package capabilityhttp

import (
	"encoding/base64"
	"errors"
	"net/http"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// uploadPackageBodyLimit 允许最大的包 ZIP 经过 base64 编码后再加上 JSON 字段。
var uploadPackageBodyLimit = assetlibrary.MaxPackageArchiveBytes/3*4 + 8<<10

type marketplaceUploadPackageRequest struct {
	TargetScope      assetlibrary.Scope `json:"targetScope,omitempty"`
	WorkspaceID      string             `json:"workspaceId,omitempty"`
	AssetID          string             `json:"assetId"`
	Scope            assetlibrary.Scope `json:"scope"`
	ExpectedRevision uint64             `json:"expectedRevision"`
	PackageBase64    string             `json:"packageBase64"`
}

// marketplaceUploadPackage 接收 Skill 或 CLI 包的 ZIP（base64），编译后写入资产草稿。
func (h *Handler) marketplaceUploadPackage(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.Marketplace == nil {
		if ok {
			h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		}
		return
	}
	var q marketplaceUploadPackageRequest
	if err := decode.JSONBody(r, &q, uploadPackageBodyLimit); err != nil {
		h.invalid(w, r)
		return
	}
	archive, err := base64.StdEncoding.DecodeString(q.PackageBase64)
	if err != nil || len(archive) == 0 {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "marketplace.package.invalid", Info: "packageBase64 must be a base64 ZIP archive."})
		return
	}
	value, err := h.config.Marketplace.UploadPackage(r.Context(), principal, assetlibrary.UploadPackageRequest{SaveCurrent: true, TargetScope: q.TargetScope, WorkspaceID: q.WorkspaceID, AssetID: q.AssetID, Scope: q.Scope, Archive: archive, ExpectedRevision: q.ExpectedRevision})
	if err != nil {
		h.marketplaceFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

// packageFailure 把包的校验问题返回给用户。Info 是第一个问题，data.issues 列出全部问题。
func packageFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	var packageErr *assetlibrary.PackageError
	switch {
	case errors.As(err, &packageErr):
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "marketplace.package.invalid", Info: packageErr.Error(), Data: validationIssuesData{Issues: packageErr.Issues}})
	case errors.Is(err, assetlibrary.ErrPackageStoreUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "marketplace.package.unavailable", Info: "The capability package store is unavailable."})
	default:
		return false
	}
	return true
}
