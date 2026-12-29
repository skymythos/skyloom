package capabilityhttp

import (
	"context"
	"net/http"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/marketplace/discovery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpToolsResponse struct {
	Tools   []gatewayapi.Tool `json:"tools"`
	Version string            `json:"version"`
}

type mcpGatewayToolsResponse struct {
	Tools        []gatewayapi.Tool `json:"tools"`
	Version      string            `json:"version"`
	ConnectionID string            `json:"connectionId"`
	AuthStatus   string            `json:"authStatus"`
}

type mcpDirectToolsResponse struct {
	Tools   []*mcp.Tool `json:"tools"`
	Version string      `json:"version"`
}

// Handler 提供 Capability、Skill 和 Marketplace 的 HTTP 接口。
type Handler struct {
	config Config
	mcp    mcpendpoint.Policy
}

func New(config Config) *Handler { return &Handler{config: config} }

// WithMCPPolicy 设置工具发现使用的地址策略。未设置时使用零值，只允许 HTTPS 公网地址。
func (h *Handler) WithMCPPolicy(policy mcpendpoint.Policy) *Handler {
	h.mcp = policy
	return h
}

type MCPConfigurationResolver interface {
	ResolveForUse(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error)
}

func (h *Handler) mcpDiscover(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok {
		return
	}
	if h.config.Marketplace == nil || h.config.MCPConfiguration == nil {
		h.unavailable(w, r, "marketplace.mcp.unavailable", "MCP discovery is unavailable.")
		return
	}
	var q mcpConnectionRequest
	if !h.json(w, r, &q) {
		return
	}
	if !validMCPBindingRequest(principal, q) {
		h.invalid(w, r)
		return
	}
	asset, err := h.config.Marketplace.Get(r.Context(), principal, q.AssetID)
	if err != nil {
		h.marketplaceFailure(w, r, err)
		return
	}
	if err := validateMCPRemoteRelease(asset, q); err != nil {
		h.mcpDiscoveryReleaseFailure(w, r, err)
		return
	}
	if h.discoverOpenAPITools(w, r, asset, q) {
		return
	}
	snapshot, err := h.resolveMCPDiscoveryConfiguration(r.Context(), principal, q.CredentialMode, q.EmployeeID, environmentconfig.ResolveRequest{ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: q.AssetID, ArtifactVersion: q.Version, WorkspaceID: q.WorkspaceID, TemplateVersion: q.Version, EnvironmentID: q.EnvironmentID, UseID: "mcp-discovery:" + uuid.NewString()})
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	h.discoverMCPSnapshot(w, r, principal, q, snapshot)
}

// discoverOpenAPITools 使用已授权版本的原始文档；声明读取不经过个人环境解析。
func (h *Handler) discoverOpenAPITools(w http.ResponseWriter, r *http.Request, asset assetlibrary.Asset, q mcpConnectionRequest) bool {
	version := q.Version
	if version == "current" {
		version = asset.LatestVersion
	}
	for _, release := range asset.Releases {
		if release.Version != version {
			continue
		}
		_, source, err := mcpgateway.ParseSource(release.Content)
		if err != nil || source.Type != "openapi" {
			return false
		}
		client := h.gatewayClient()
		if client == nil {
			h.mcpConnectionFailure(w, r, environmentconfig.ErrUnavailable)
			return true
		}
		result, err := client.OpenAPITools(r.Context(), gatewayapi.PreviewRequest{Source: source})
		if err != nil {
			h.mcpConnectionFailure(w, r, err)
			return true
		}
		response.OK(w, r, mcpToolsResponse{Tools: result.Tools, Version: q.Version})
		return true
	}
	return false
}

func (h *Handler) discoverMCPSnapshot(w http.ResponseWriter, r *http.Request, principal iam.Principal, q mcpConnectionRequest, snapshot environmentconfig.UseSnapshot) {
	if snapshot.EnvironmentID != "" {
		q.EnvironmentID = snapshot.EnvironmentID
	}
	if client := h.gatewayClient(); client != nil {
		_, source, parseErr := mcpgateway.ParseSource(snapshot.RenderedContent)
		if parseErr != nil {
			h.invalid(w, r)
			return
		}
		_, result, gatewayErr := discovery.GatewayTools(r.Context(), client, gatewayapi.BindingRequest{CredentialRevisions: environmentconfig.CredentialRevisions(snapshot), OwnerUserID: principal.SubjectID, WorkspaceID: q.WorkspaceID, EnvironmentID: q.EnvironmentID, AssetID: q.AssetID, Version: q.Version, Source: source})
		if gatewayErr != nil {
			h.mcpConnectionFailure(w, r, gatewayErr)
			return
		}
		response.OK(w, r, mcpGatewayToolsResponse{Tools: result.Tools, Version: q.Version, ConnectionID: result.ConnectionID, AuthStatus: result.AuthStatus})
		return
	}
	if mcpgateway.RequiresGateway(snapshot.RenderedContent) {
		h.mcpConnectionFailure(w, r, environmentconfig.ErrUnavailable)
		return
	}
	tools, err := discovery.MCPTools(r.Context(), h.mcp, snapshot.RenderedContent)
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	response.OK(w, r, mcpDirectToolsResponse{Tools: tools, Version: q.Version})
}
