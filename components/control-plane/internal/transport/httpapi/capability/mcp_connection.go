package capabilityhttp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/google/uuid"
)

type mcpConnectionRequest struct {
	AssetID        string `json:"assetId"`
	Version        string `json:"version"`
	WorkspaceID    string `json:"workspaceId"`
	EnvironmentID  string `json:"environmentId"`
	CredentialMode string `json:"credentialMode,omitempty"`
	EmployeeID     string `json:"employeeId,omitempty"`
	ReturnTo       string `json:"returnTo,omitempty"`
}

func (h *Handler) gatewayClient() *mcpgateway.Client {
	source, ok := h.config.MCPConfiguration.(interface{ MCPGateway() *mcpgateway.Client })
	if ok {
		return source.MCPGateway()
	}
	return nil
}

func (h *Handler) resolveMCPBinding(ctx context.Context, p iam.Principal, q mcpConnectionRequest) (api.BindingRequest, error) {
	if h.config.Marketplace == nil || h.config.MCPConfiguration == nil {
		return api.BindingRequest{}, environmentconfig.ErrUnavailable
	}
	if !validMCPBindingRequest(p, q) {
		return api.BindingRequest{}, assetlibrary.ErrInvalid
	}
	asset, err := h.config.Marketplace.Get(ctx, p, q.AssetID)
	if err != nil {
		return api.BindingRequest{}, err
	}
	if err := validateMCPRemoteRelease(asset, q); err != nil {
		return api.BindingRequest{}, err
	}
	snapshot, err := h.resolveMCPDiscoveryConfiguration(ctx, p, q.CredentialMode, q.EmployeeID, environmentconfig.ResolveRequest{ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: q.AssetID, ArtifactVersion: q.Version, WorkspaceID: q.WorkspaceID, TemplateVersion: q.Version, EnvironmentID: q.EnvironmentID, UseID: "mcp-management:" + uuid.NewString()})
	if err != nil {
		return api.BindingRequest{}, err
	}
	if snapshot.EnvironmentID == "" {
		snapshot.EnvironmentID = q.EnvironmentID
	}
	_, source, err := mcpgateway.ParseSource(snapshot.RenderedContent)
	if err != nil {
		return api.BindingRequest{}, assetlibrary.ErrInvalid
	}
	return api.BindingRequest{CredentialRevisions: environmentconfig.CredentialRevisions(snapshot), OwnerUserID: p.SubjectID, WorkspaceID: q.WorkspaceID, EnvironmentID: snapshot.EnvironmentID, AssetID: q.AssetID, Version: q.Version, Source: source}, nil
}
func mcpReleaseAccessible(asset assetlibrary.Asset, q mcpConnectionRequest) bool {
	if q.Version == "current" {
		q.Version = asset.LatestVersion
	}
	for _, release := range asset.Releases {
		if release.Version != q.Version {
			continue
		}
		switch release.Scope {
		case assetlibrary.ScopeWorkspace:
			if release.WorkspaceID != "" && release.WorkspaceID == q.WorkspaceID {
				return true
			}
		case assetlibrary.ScopePublic:
			return true
		}
	}
	return false
}
func (h *Handler) mcpConnection(w http.ResponseWriter, r *http.Request, operation string) {
	p, ok := h.commandPrincipal(w, r)
	if !ok {
		return
	}
	var q mcpConnectionRequest
	if !h.json(w, r, &q) {
		return
	}
	binding, err := h.resolveMCPBinding(r.Context(), p, q)
	client := h.gatewayClient()
	if client == nil && !errors.Is(err, assetlibrary.ErrLocalMCPDiscoveryUnsupported) {
		h.mcpConnectionFailure(w, r, environmentconfig.ErrUnavailable)
		return
	}
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	prepared, err := client.Prepare(r.Context(), binding)
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	h.performMCPConnection(w, r, operation, client, prepared, binding.Source, q.ReturnTo)
}

func (h *Handler) performMCPConnection(w http.ResponseWriter, r *http.Request, operation string, client *mcpgateway.Client, prepared api.Prepared, source api.Source, returnTo string) {
	switch operation {
	case "status":
		h.mcpConnectionStatus(w, r, prepared, source)
	case "revoke":
		if err := client.RevokeOAuth(r.Context(), api.ConnectionRequest{ConnectionID: prepared.ConnectionID}); err != nil {
			h.mcpConnectionFailure(w, r, err)
			return
		}
		response.OK(w, r, map[string]bool{"revoked": true})
	case "begin":
		h.beginMCPOAuth(w, r, client, prepared.ConnectionID, returnTo)
	}
}
func (h *Handler) beginMCPOAuth(w http.ResponseWriter, r *http.Request, client *mcpgateway.Client, connectionID, returnTo string) {
	if !validMCPReturnTo(returnTo) {
		h.invalid(w, r)
		return
	}
	base, err := h.mcpPublicBaseURL(r.Context())
	if err != nil {
		h.mcpConnectionFailure(w, r, environmentconfig.ErrUnavailable)
		return
	}
	callback, err := mcpOAuthCallbackURL(base)
	if err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "marketplace.mcp.oauth_callback_unavailable", Info: "Configure an HTTPS public base URL before OAuth authorization."})
		return
	}
	value, err := client.BeginOAuth(r.Context(), api.OAuthBeginRequest{ConnectionID: connectionID, CallbackURL: callback, ReturnTo: returnTo})
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	if err := h.bindMCPOAuthBrowser(w, value.URL); err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
func validMCPReturnTo(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") && !strings.ContainsAny(value, "\\\r\n") && parsed.Host == "" && parsed.Scheme == "" && !parsed.IsAbs()
}

// MCPOAuthCallback 是匿名返回入口；唯一授权凭据为 Gateway 一次性 state。
func (h *Handler) MCPOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if len(q["state"]) != 1 || q.Get("state") == "" || len(q.Get("state")) > 1024 {
		h.invalid(w, r)
		return
	}
	if !h.consumeMCPOAuthBrowser(w, r, q.Get("state")) {
		h.invalid(w, r)
		return
	}
	value, err := h.gatewayClient().CompleteOAuth(r.Context(), api.OAuthCallback{State: q.Get("state"), Code: q.Get("code"), Error: q.Get("error")})
	if err != nil {
		h.mcpConnectionFailure(w, r, err)
		return
	}
	if !validMCPReturnTo(value.ReturnTo) {
		h.invalid(w, r)
		return
	}
	http.Redirect(w, r, value.ReturnTo, http.StatusSeeOther)
}
func (h *Handler) mcpConnectionFailure(w http.ResponseWriter, r *http.Request, err error) {
	var failure *mcpgateway.Failure
	status, code := http.StatusBadGateway, "discovery_failed"
	switch {
	case errors.Is(err, assetlibrary.ErrLocalMCPDiscoveryUnsupported):
		h.mcpLocalUnsupported(w, r)
		return
	case errors.Is(err, environmentconfig.ErrUnavailable), errors.Is(err, mcpgateway.ErrUnavailable):
		status, code = http.StatusServiceUnavailable, "unavailable"
	case errors.Is(err, environmentconfig.ErrMissingKeys):
		status, code = http.StatusUnprocessableEntity, "missing_parameters"
	case errors.As(err, &failure):
		status, code = gatewayFaultStatus(failure.Code), failure.Code
	case errors.Is(err, assetlibrary.ErrInvalid), errors.Is(err, environmentconfig.ErrInvalid):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, assetlibrary.ErrNotFound), errors.Is(err, environmentconfig.ErrNotFound):
		status, code = http.StatusNotFound, "configuration_unavailable"
	case errors.Is(err, assetlibrary.ErrForbidden), errors.Is(err, environmentconfig.ErrForbidden):
		status, code = http.StatusForbidden, "configuration_unavailable"
	}
	info, data := mcpFailureDetails(err, code)
	response.Failure(w, r, response.Fault{Status: status, Code: "marketplace.mcp." + code, Info: info, Data: data})
}

func validMCPBindingRequest(p iam.Principal, q mcpConnectionRequest) bool {
	return strings.TrimSpace(q.AssetID) != "" && q.Version != "" && q.EnvironmentID != "" && q.WorkspaceID != "" && validMCPCredentialMode(q.CredentialMode) && p.CanAccessWorkspace(q.WorkspaceID)
}

func validMCPCredentialMode(mode string) bool {
	switch mode {
	case "", "workspace", "obo", "bot":
		return true
	default:
		return false
	}
}

// mcpPublicBaseURL 每次生成授权地址时读取平台配置，读取失败不能回退到启动值。
func (h *Handler) mcpPublicBaseURL(ctx context.Context) (string, error) {
	if h.config.ResolveMCPPublicBaseURL != nil {
		return h.config.ResolveMCPPublicBaseURL(ctx)
	}
	return h.config.MCPPublicBaseURL, nil
}

func mcpOAuthCallbackURL(base string) (string, error) {
	parsed, err := url.Parse(base)
	if err != nil || !validMCPOAuthPublicBase(parsed) {
		return "", environmentconfig.ErrUnavailable
	}
	return strings.TrimRight(base, "/") + apiPrefix + "marketplace/mcp-oauth-callback", nil
}
func validMCPOAuthPublicBase(base *url.URL) bool {
	return base.Host != "" && base.Scheme == "https" && base.User == nil && base.RawQuery == "" && !base.ForceQuery && base.Fragment == ""
}

func gatewayFaultStatus(code string) int {
	switch code {
	case "authorization_required":
		return http.StatusUnprocessableEntity
	case "forbidden":
		return http.StatusForbidden
	case "invalid_request":
		return http.StatusBadRequest
	case "conflict":
		return http.StatusConflict
	default:
		return http.StatusBadGateway
	}
}
