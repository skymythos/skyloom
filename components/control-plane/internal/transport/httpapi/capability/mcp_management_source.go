package capabilityhttp

import (
	"encoding/json"
	"errors"
	"net/http"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func (h *Handler) mcpDiscoveryReleaseFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, assetlibrary.ErrLocalMCPDiscoveryUnsupported) {
		h.mcpLocalUnsupported(w, r)
		return
	}
	h.invalid(w, r)
}

func validateMCPRemoteRelease(asset assetlibrary.Asset, q mcpConnectionRequest) error {
	if asset.Kind != assetlibrary.KindMCP || asset.Status != assetlibrary.StatusActive || !mcpReleaseAccessible(asset, q) {
		return assetlibrary.ErrInvalid
	}
	if localMCPRelease(asset, q.Version) {
		return assetlibrary.ErrLocalMCPDiscoveryUnsupported
	}
	return nil
}

// localMCPRelease 在解析个人值前判定类型，本地命令不会进入 Gateway。
func localMCPRelease(asset assetlibrary.Asset, version string) bool {
	if version == "current" {
		version = asset.LatestVersion
	}
	for _, release := range asset.Releases {
		if release.Version != version {
			continue
		}
		var content struct {
			Servers map[string]struct {
				Type string `json:"type"`
			} `json:"mcpServers"`
		}
		if json.Unmarshal(release.Content, &content) != nil {
			return false
		}
		for _, source := range content.Servers {
			if source.Type == "local_mcp" {
				return true
			}
		}
	}
	return false
}

type mcpConnectionStatusResponse struct {
	ConnectionID             string `json:"connectionId"`
	AuthStatus               string `json:"authStatus"`
	CallbackURL              string `json:"callbackUrl,omitempty"`
	PersonalSecretConfigured *bool  `json:"personalSecretConfigured,omitempty"`
}

func (h *Handler) mcpConnectionStatus(w http.ResponseWriter, r *http.Request, prepared api.Prepared, source api.Source) {
	result := mcpConnectionStatusResponse{ConnectionID: prepared.ConnectionID, AuthStatus: prepared.AuthStatus}
	if source.Auth.Type == "oauth" {
		base, err := h.mcpPublicBaseURL(r.Context())
		if err != nil {
			h.mcpConnectionFailure(w, r, environmentconfig.ErrUnavailable)
			return
		}
		if callback, err := mcpOAuthCallbackURL(base); err == nil {
			result.CallbackURL = callback
		}
		configured := source.Auth.OAuth != nil && source.Auth.OAuth.ClientSecret != ""
		result.PersonalSecretConfigured = &configured
	}
	response.OK(w, r, result)
}
