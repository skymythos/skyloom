package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type larkDiscoverModeKey struct{}

func withLarkDiscoverMode(ctx context.Context) context.Context {
	return context.WithValue(ctx, larkDiscoverModeKey{}, true)
}

func isLarkDiscoverMode(ctx context.Context) bool {
	v, _ := ctx.Value(larkDiscoverModeKey{}).(bool)
	return v
}

func isLarkEnterpriseSource(source api.Source) bool {
	return source.Auth.Type == api.AuthTypeEnterpriseConnector && source.Type == "remote_mcp"
}

func validLarkMCPURL(value string) bool {
	u, err := url.Parse(strings.TrimSpace(value))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == ""
}

func larkAuthStatus(ctx context.Context, cfg Config, binding api.BindingRequest) (string, error) {
	if cfg.BuiltinURL == "" {
		return "not_required", nil
	}
	grant, err := fetchBuiltinLarkGrant(ctx, cfg, api.BuiltinLarkRequest{
		Mode:          api.LarkModeDiscover,
		AssetID:       binding.AssetID,
		OwnerUserID:   binding.OwnerUserID,
		WorkspaceID:   binding.WorkspaceID,
		EnvironmentID: binding.EnvironmentID,
		Purpose:       binding.Purpose,
	})
	if err != nil {
		return "", err
	}
	if !grant.Enabled {
		return "authorization_required", nil
	}
	if grant.IdentityMode == api.LarkIdentityBot {
		if strings.TrimSpace(grant.AppID) != "" && grant.AuthRequiredReason == "" {
			return "authorized", nil
		}
		return "authorization_required", nil
	}
	for _, conn := range grant.Connections {
		if conn.Ready && conn.Active {
			return "authorized", nil
		}
	}
	if len(grant.Connections) > 0 {
		return "authorization_required", nil
	}
	return "authorization_required", nil
}

func fetchBuiltinLarkGrant(ctx context.Context, cfg Config, req api.BuiltinLarkRequest) (api.BuiltinLarkGrant, error) {
	if cfg.BuiltinURL == "" {
		return api.BuiltinLarkGrant{}, ErrUpstream
	}
	endpoint, err := url.Parse(cfg.BuiltinURL)
	if err != nil {
		return api.BuiltinLarkGrant{}, ErrUpstream
	}
	endpoint.Path = api.BuiltinLarkPath
	raw, err := json.Marshal(req)
	if err != nil {
		return api.BuiltinLarkGrant{}, ErrInvalid
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(raw))
	if err != nil {
		return api.BuiltinLarkGrant{}, ErrUpstream
	}
	httpReq.Header.Set("Authorization", "Bearer "+cfg.ManagementToken)
	httpReq.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 64 << 10}
	defer transport.CloseIdleConnections()
	client := safehttp.NewWithTransport(transport, 5*time.Second, true)
	resp, err := client.Do(httpReq)
	if err != nil {
		return api.BuiltinLarkGrant{}, ErrUpstream
	}
	defer func() { _ = resp.Body.Close() }()
	if statusErr := mapBuiltinLarkHTTPStatus(resp.StatusCode); statusErr != nil {
		return api.BuiltinLarkGrant{}, statusErr
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return api.BuiltinLarkGrant{}, ErrUpstream
	}
	grant, err := api.UnmarshalLarkGrant(body)
	if err != nil {
		return api.BuiltinLarkGrant{}, ErrUpstream
	}
	return grant, nil
}

func mapBuiltinLarkHTTPStatus(status int) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusUnauthorized:
		return ErrAuthorization
	default:
		return ErrUpstream
	}
}

func buildLarkContextHeader(grant api.BuiltinLarkGrant, c connection, mode string, scopedTools leaseToolScope) (string, error) {
	allowedList, hasFilter := computeEffectiveAllowedTools(grant, c, scopedTools)
	payload := api.LarkContextPayload{
		Mode:                  mode,
		IdentityMode:          grant.IdentityMode,
		Provider:              grant.Provider,
		AppID:                 grant.AppID,
		AppUserScopes:         grant.AppUserScopes,
		AppTenantScopes:       grant.AppTenantScopes,
		AppScopesIntrospected: grant.AppScopesIntrospected,
		WorkspaceID:           grant.WorkspaceID,
		OwnerUserID:           grant.OwnerUserID,
		Shared:                grant.Shared,
		GroupChatID:           grant.GroupChatID,
		BoundExternalChatID:   grant.BoundExternalChatID,
		ExternalTenantID:      grant.ExternalTenantID,
		SelectedConnectionID:  grant.SelectedConnectionID,
		UserAccessToken:       grant.UserAccessToken,
		TenantAccessToken:     grant.TenantAccessToken,
		GrantedScopes:         grant.GrantedScopes,
		Connections:           grant.Connections,
		AllowedTools:          allowedList,
		DeniedTools:           grant.DeniedTools,
		HasAllowedToolsFilter: hasFilter,
		AuthorizationGuidance: grant.AuthorizationGuidance,
		FileBridgeURL:         grant.FileBridgeURL,
		FileBridgeToken:       grant.FileBridgeToken,
		AuthRequiredReason:    grant.AuthRequiredReason,
		MissingScopes:         grant.MissingScopes,
		Caller:                grant.Caller,
	}
	return api.EncodeLarkContextHeader(payload)
}

func computeEffectiveAllowedTools(grant api.BuiltinLarkGrant, c connection, scopedTools leaseToolScope) ([]string, bool) {
	lists := [][]string{}
	for _, list := range [][]string{c.Binding.Source.AllowedTools, c.AllowedTools, c.PersonalAllowedTools, grant.AllowedTools, scopedTools.allowed} {
		if list != nil {
			lists = append(lists, list)
		}
	}
	if len(lists) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(lists[0]))
	for _, item := range lists[0] {
		include := true
		for _, other := range lists[1:] {
			if !slices.Contains(other, item) {
				include = false
				break
			}
		}
		if include && !slices.Contains(grant.DeniedTools, item) && !slices.Contains(scopedTools.denied, item) {
			out = append(out, item)
		}
	}
	return out, true
}

func connectLarkMCP(ctx context.Context, cfg Config, headerVal string) (*mcp.ClientSession, error) {
	if strings.TrimSpace(cfg.LarkMCPURL) == "" {
		return nil, ErrUpstream
	}
	client := safehttp.NewDirect(60 * time.Second)
	client.Transport = larkInternalTransport{
		base:  client.Transport,
		token: cfg.ManagementToken,
		ctx:   headerVal,
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint:             cfg.LarkMCPURL,
		HTTPClient:           client,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "fusion-mcp-gateway", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		return nil, ErrUpstream
	}
	return session, nil
}

type larkInternalTransport struct {
	base  http.RoundTripper
	token string
	ctx   string
}

func (t larkInternalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.Header.Set("Authorization", "Bearer "+t.token)
	cloned.Header.Set(api.LarkContextHeader, t.ctx)
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(cloned)
}

func discoverLarkTools(ctx context.Context, cfg Config, c connection, scopedTools leaseToolScope) ([]*mcp.Tool, error) {
	if !c.Enabled || !scopedTools.matchesWorkspace(c.Binding.WorkspaceID) {
		return nil, ErrForbidden
	}
	grant, err := fetchBuiltinLarkGrant(ctx, cfg, api.BuiltinLarkRequest{
		Mode:          api.LarkModeDiscover,
		AssetID:       c.Binding.AssetID,
		OwnerUserID:   c.Binding.OwnerUserID,
		WorkspaceID:   c.Binding.WorkspaceID,
		EnvironmentID: c.Binding.EnvironmentID,
		Purpose:       c.Binding.Purpose,
	})
	if err != nil {
		return nil, err
	}
	if !grant.Enabled {
		return nil, ErrForbidden
	}
	mode := api.LarkModeCall
	if isLarkDiscoverMode(ctx) {
		mode = api.LarkModeDiscover
	}
	headerVal, err := buildLarkContextHeader(grant, c, mode, scopedTools)
	if err != nil {
		return nil, ErrUpstream
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	session, err := connectLarkMCP(ctx, cfg, headerVal)
	if err != nil {
		return nil, err
	}
	defer func() { _ = session.Close() }()
	tools, err := listRemoteTools(ctx, session, nil)
	if err != nil {
		return nil, err
	}
	enterprise := enterprisePolicy{allowed: grant.AllowedTools, denied: grant.DeniedTools}
	return sanitizeFilteredTools(tools, c, enterprise, scopedTools)
}

func callLarkTool(ctx context.Context, cfg Config, c connection, name string, args json.RawMessage, scopedTools leaseToolScope) (*mcp.CallToolResult, error) {
	if !c.Enabled || !scopedTools.matchesWorkspace(c.Binding.WorkspaceID) || !allowed(c, name) || !scopedTools.allows(name) {
		return nil, ErrForbidden
	}
	grant, cleanArgs, err := resolveLarkToolCallGrant(ctx, cfg, c, name, args, scopedTools.managed)
	if err != nil {
		return nil, err
	}
	headerVal, err := buildLarkContextHeader(grant, c, api.LarkModeCall, scopedTools)
	if err != nil {
		return nil, ErrUpstream
	}
	return invokeUpstreamLarkTool(ctx, cfg, headerVal, name, cleanArgs)
}

func resolveLarkToolCallGrant(ctx context.Context, cfg Config, c connection, name string, args json.RawMessage, managed *api.ManagedToolScope) (api.BuiltinLarkGrant, json.RawMessage, error) {
	managedCall, cleanArgs, err := buildLarkManagedCall(name, args, managed)
	if err != nil {
		return api.BuiltinLarkGrant{}, nil, err
	}
	var caller *api.LarkCallerIdentity
	if managed != nil {
		caller = managed.LarkCaller
	}
	grant, err := fetchBuiltinLarkGrant(ctx, cfg, api.BuiltinLarkRequest{
		Mode:          api.LarkModeCall,
		AssetID:       c.Binding.AssetID,
		OwnerUserID:   c.Binding.OwnerUserID,
		WorkspaceID:   c.Binding.WorkspaceID,
		EnvironmentID: c.Binding.EnvironmentID,
		Purpose:       c.Binding.Purpose,
		ToolName:      name,
		ConnectionID:  extractLarkConnectionID(cleanArgs),
		ManagedCall:   managedCall,
		Caller:        caller,
	})
	if err != nil {
		return api.BuiltinLarkGrant{}, nil, err
	}
	enterprise := enterprisePolicy{allowed: grant.AllowedTools, denied: grant.DeniedTools, managedCallAllowed: grant.ManagedCallAllowed}
	if !grant.Enabled || !enterprise.allows(name) || (managedCall != nil && !enterprise.managedCallAllowed) {
		return api.BuiltinLarkGrant{}, nil, ErrForbidden
	}
	return grant, cleanArgs, nil
}

func buildLarkManagedCall(name string, args json.RawMessage, scope *api.ManagedToolScope) (*api.ManagedToolCall, json.RawMessage, error) {
	if scope == nil {
		return nil, args, nil
	}
	canonical, hash, err := api.CanonicalToolCall(args)
	if err != nil {
		return nil, nil, ErrInvalid
	}
	call := &api.ManagedToolCall{
		WorkspaceID:      scope.WorkspaceID,
		SessionID:        scope.SessionID,
		ServerName:       scope.ServerName,
		ToolName:         name,
		ArgumentsHash:    hash,
		RequiresApproval: scope.Policy(name) == "ask",
	}
	if !call.Valid() {
		return nil, nil, ErrInvalid
	}
	return call, canonical, nil
}

func invokeUpstreamLarkTool(ctx context.Context, cfg Config, headerVal, name string, args json.RawMessage) (*mcp.CallToolResult, error) {
	callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	session, err := connectLarkMCP(callCtx, cfg, headerVal)
	if err != nil {
		return nil, err
	}
	defer func() { _ = session.Close() }()
	return session.CallTool(callCtx, &mcp.CallToolParams{Name: name, Arguments: args})
}

func extractLarkConnectionID(args json.RawMessage) string {
	if len(args) == 0 {
		return ""
	}
	var m struct {
		ConnectionID string `json:"connection_id"`
	}
	if json.Unmarshal(args, &m) == nil {
		return strings.TrimSpace(m.ConnectionID)
	}
	return ""
}

func attachLarkResourceProxy(cfg Config, c connection, server *mcp.Server) {
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method != "resources/list" && method != "resources/read" {
				return next(ctx, method, request)
			}
			return proxyLarkResourceRequest(ctx, cfg, c, method, request)
		}
	})
}

func proxyLarkResourceRequest(ctx context.Context, cfg Config, c connection, method string, request mcp.Request) (mcp.Result, error) {
	grant, err := fetchBuiltinLarkGrant(ctx, cfg, api.BuiltinLarkRequest{
		Mode:          api.LarkModeDiscover,
		AssetID:       c.Binding.AssetID,
		OwnerUserID:   c.Binding.OwnerUserID,
		WorkspaceID:   c.Binding.WorkspaceID,
		EnvironmentID: c.Binding.EnvironmentID,
		Purpose:       c.Binding.Purpose,
	})
	if err != nil || !grant.Enabled {
		return nil, ErrForbidden
	}
	headerVal, err := buildLarkContextHeader(grant, c, api.LarkModeDiscover, leaseToolScope{})
	if err != nil {
		return nil, ErrUpstream
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	session, err := connectLarkMCP(callCtx, cfg, headerVal)
	if err != nil {
		return nil, ErrUpstream
	}
	defer func() { _ = session.Close() }()
	if method == "resources/list" {
		params, _ := request.GetParams().(*mcp.ListResourcesParams)
		return session.ListResources(callCtx, params)
	}
	params, _ := request.GetParams().(*mcp.ReadResourceParams)
	return session.ReadResource(callCtx, params)
}
