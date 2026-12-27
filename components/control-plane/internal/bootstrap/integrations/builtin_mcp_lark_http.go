package integrations

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type LarkGatewayRoutesDeps struct {
	Assets                *assetlibrary.Service
	Enterprise            any
	AgentBot              AgentLarkBotAuthority
	ResolveUser           func(ctx context.Context, userID string) (identity.Principal, error)
	Approvals             MCPApprovalConsumer
	Local                 *localconnector.Service
	Orchestrator          *managed.Orchestrator
	Pool                  *e2bpool.Pool
	Blobs                 transcriptstore.BlobSink
	PersonalSandbox       PersonalSandboxRuntime
	Sessions              ManagedSessionLookup
	ResolveConsoleBaseURL func(context.Context) (string, error)
}

func RegisterControlPlaneLarkGatewayRoutes(mux *http.ServeMux, deps LarkGatewayRoutesDeps) {
	token := strings.TrimSpace(os.Getenv("FUSION_MCP_GATEWAY_TOKEN"))
	authority, _ := deps.Enterprise.(LarkEnterpriseAuthority)
	var larkEnabled LarkEnterpriseEnabledFunc
	if authority != nil {
		larkEnabled = authority.LarkMCPEnabled
	}
	RegisterBuiltinMCPPolicyWithLark(mux, deps.Assets, token, deps.Approvals, larkEnabled)
	if ent, ok := deps.Enterprise.(enterpriseconnector.Service); ok && deps.ResolveUser != nil && len(token) >= 32 {
		RegisterBuiltinMCPIM(mux, BuiltinMCPIMConfig{Assets: deps.Assets, Enterprise: ent, ResolveUser: deps.ResolveUser, Approvals: deps.Approvals, Token: token})
	}
	if (authority == nil || deps.ResolveUser == nil) && deps.AgentBot == nil || len(token) < 32 {
		return
	}
	RegisterBuiltinMCPLark(mux, BuiltinMCPLarkConfig{
		Assets:                deps.Assets,
		Enterprise:            authority,
		AgentBot:              deps.AgentBot,
		ResolveUser:           deps.ResolveUser,
		Approvals:             deps.Approvals,
		Sessions:              deps.Sessions,
		Orchestrator:          deps.Orchestrator,
		Token:                 token,
		FileBridgeBase:        resolveFileBridgeBase(),
		ConsoleBaseURL:        strings.TrimRight(strings.TrimSpace(os.Getenv("FUSION_PUBLIC_BASE_URL")), "/"),
		ResolveConsoleBaseURL: deps.ResolveConsoleBaseURL,
	})
	var localStore LocalConnectorFileStore
	if deps.Local != nil {
		localStore = LocalConnectorBridgeAdapter{Service: deps.Local}
	}
	var managedStore ManagedRunFileStore
	if deps.Orchestrator != nil || deps.Pool != nil || deps.Blobs != nil {
		managedStore = ManagedFileBridgeAdapter{Orchestrator: deps.Orchestrator, Pool: deps.Pool, Blobs: deps.Blobs}
	}
	var sandboxStore PersonalSandboxFileStore
	if deps.PersonalSandbox != nil && deps.ResolveUser != nil {
		sandboxStore = PersonalSandboxBridgeAdapter{Runtime: deps.PersonalSandbox, ResolveUser: deps.ResolveUser}
	}
	RegisterLarkFileBridge(mux, LarkFileBridgeConfig{Token: token, Local: localStore, Managed: managedStore, Sandbox: sandboxStore})
}

func resolveFileBridgeBase() string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv("FUSION_CONTROL_PLANE_INTERNAL_URL")), "/"); v != "" {
		return v
	}
	if podIP := strings.TrimSpace(os.Getenv("FUSION_POD_IP")); podIP != "" {
		return "http://" + net.JoinHostPort(podIP, "8080")
	}
	return "http://127.0.0.1:8080"
}

type LarkEnterpriseAuthority interface {
	LarkMCPEnabled(ctx context.Context) (bool, error)
	ResolveLarkMCPApplicationScopes(ctx context.Context, principal enterpriseconnector.Principal, workspaceID string) (bool, []string, error)
	ListLarkCLIConnections(ctx context.Context, principal enterpriseconnector.Principal, workspaceID string) ([]enterpriseconnector.LarkCLIConnection, error)
	WithLarkCLICredential(ctx context.Context, principal enterpriseconnector.Principal, req enterpriseconnector.LarkCLIRequest, use func(enterpriseconnector.LarkCLIAccess) error) error
}

type BuiltinMCPLarkConfig struct {
	Assets                *assetlibrary.Service
	Enterprise            LarkEnterpriseAuthority
	AgentBot              AgentLarkBotAuthority
	ResolveUser           func(ctx context.Context, userID string) (identity.Principal, error)
	Approvals             MCPApprovalConsumer
	Sessions              ManagedSessionLookup
	Orchestrator          *managed.Orchestrator
	Token                 string
	FileBridgeBase        string
	ConsoleBaseURL        string
	ResolveConsoleBaseURL func(context.Context) (string, error)
	Now                   func() time.Time
}

func RegisterBuiltinMCPLark(mux *http.ServeMux, cfg BuiltinMCPLarkConfig) {
	if len(cfg.Token) >= 32 {
		mux.Handle("POST "+api.BuiltinLarkPath, BuiltinMCPLarkHandler(cfg))
	}
}

func BuiltinMCPLarkHandler(cfg BuiltinMCPLarkConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(cfg.Token) < 32 || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+cfg.Token)) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		serveBuiltinLark(w, r, cfg)
	})
}

func serveBuiltinLark(w http.ResponseWriter, r *http.Request, cfg BuiltinMCPLarkConfig) {
	if cfg.Assets == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	req, ok := decodeBuiltinLarkRequest(w, r)
	if !ok {
		return
	}
	policy, err := cfg.Assets.BuiltinMCPToolPolicy(r.Context(), req.AssetID)
	if err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if agentID, connID, boundChatID, isBot := api.ParseLarkAgentBotPurpose(req.Purpose); isBot {
		serveBuiltinLarkAgentBot(w, r, cfg, policy, req, agentID, connID, boundChatID)
		return
	}
	if cfg.Enterprise == nil || cfg.ResolveUser == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	principal, err := cfg.ResolveUser(r.Context(), strings.TrimSpace(req.OwnerUserID))
	if err != nil || !principal.CanAccessWorkspace(req.WorkspaceID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	grant, status, err := buildBuiltinLarkGrant(r.Context(), cfg, policy, principal, req)
	if err != nil {
		http.Error(w, "unavailable", status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(grant)
}

func decodeBuiltinLarkRequest(w http.ResponseWriter, r *http.Request) (api.BuiltinLarkRequest, bool) {
	var req api.BuiltinLarkRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	var extra any
	if dec.Decode(&req) != nil || dec.Decode(&extra) != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return api.BuiltinLarkRequest{}, false
	}
	if req.AssetID != OfficialMCPID("lark") || strings.TrimSpace(req.OwnerUserID) == "" || strings.TrimSpace(req.WorkspaceID) == "" || !api.ValidLarkEnterpriseBindingPurpose(req.Purpose) {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return api.BuiltinLarkRequest{}, false
	}
	if req.Mode != api.LarkModeDiscover && req.Mode != api.LarkModeCall {
		http.Error(w, "invalid mode", http.StatusBadRequest)
		return api.BuiltinLarkRequest{}, false
	}
	return req, true
}

func buildBuiltinLarkGrant(ctx context.Context, cfg BuiltinMCPLarkConfig, policy assetlibrary.BuiltinMCPPolicy, principal identity.Principal, req api.BuiltinLarkRequest) (api.BuiltinLarkGrant, int, error) {
	entPrincipal := toEnterprisePrincipal(principal)
	entEnabled, appScopes, err := cfg.Enterprise.ResolveLarkMCPApplicationScopes(ctx, entPrincipal, req.WorkspaceID)
	if err != nil {
		return api.BuiltinLarkGrant{}, http.StatusForbidden, err
	}
	conns, err := cfg.Enterprise.ListLarkCLIConnections(ctx, entPrincipal, req.WorkspaceID)
	if err != nil {
		return api.BuiltinLarkGrant{}, http.StatusForbidden, err
	}
	enabled := entEnabled && (policy.Revision == 0 || policy.Enabled)
	consoleBaseURL := resolveBuiltinLarkConsoleBaseURL(ctx, cfg)
	grant, sharedProvider, sharedTenant, shared := newBaseBuiltinLarkGrant(policy, appScopes, conns, principal.SubjectID, req, enabled, consoleBaseURL)
	if req.ManagedCall != nil {
		allowed, mStatus, mErr := checkManagedCallApproval(ctx, policy, *req.ManagedCall, cfg.Approvals)
		if mErr != nil {
			return api.BuiltinLarkGrant{}, mStatus, mErr
		}
		grant.ManagedCallAllowed = allowed
	}
	if enabled {
		populateFileBridge(ctx, &grant, cfg, req)
		if req.Mode == api.LarkModeCall {
			attachCallCredential(ctx, cfg, entPrincipal, req, conns, sharedProvider, sharedTenant, shared, &grant)
		}
	}
	return grant, http.StatusOK, nil
}

func resolveBuiltinLarkConsoleBaseURL(ctx context.Context, cfg BuiltinMCPLarkConfig) string {
	if cfg.ResolveConsoleBaseURL != nil {
		if base, err := cfg.ResolveConsoleBaseURL(ctx); err == nil {
			if trimmed := strings.TrimRight(strings.TrimSpace(base), "/"); trimmed != "" {
				return trimmed
			}
		}
	}
	return strings.TrimRight(strings.TrimSpace(cfg.ConsoleBaseURL), "/")
}

func newBaseBuiltinLarkGrant(policy assetlibrary.BuiltinMCPPolicy, appScopes []string, conns []enterpriseconnector.LarkCLIConnection, subjectID string, req api.BuiltinLarkRequest, enabled bool, consoleBaseURL string) (api.BuiltinLarkGrant, string, string, bool) {
	sharedProvider, sharedTenant, sharedGroupID, shared := api.ParseLarkSharedGroupPurpose(req.Purpose)
	grant := api.BuiltinLarkGrant{
		Enabled:               enabled,
		AllowedTools:          slices.Clone(policy.AllowedTools),
		DeniedTools:           slices.Clone(policy.DeniedTools),
		AppUserScopes:         appScopes,
		WorkspaceID:           req.WorkspaceID,
		OwnerUserID:           subjectID,
		Shared:                shared,
		GroupChatID:           sharedGroupID,
		Connections:           summarizeLarkConnections(conns),
		AuthorizationGuidance: agentbotv1.LarkAuthorizationGuidanceWithBaseURL(consoleBaseURL, req.WorkspaceID),
	}
	if shared {
		grant.Provider = sharedProvider
		grant.ExternalTenantID = sharedTenant
	}
	return grant, sharedProvider, sharedTenant, shared
}

func checkManagedCallApproval(ctx context.Context, policy assetlibrary.BuiltinMCPPolicy, call api.ManagedToolCall, approvals MCPApprovalConsumer) (bool, int, error) {
	if !call.Valid() {
		return false, http.StatusBadRequest, assetlibrary.ErrInvalid
	}
	allowed, err := authorizeManagedCall(ctx, policy, call, approvals)
	if err != nil {
		return false, http.StatusServiceUnavailable, err
	}
	return allowed, http.StatusOK, nil
}

func populateFileBridge(ctx context.Context, grant *api.BuiltinLarkGrant, cfg BuiltinMCPLarkConfig, req api.BuiltinLarkRequest) {
	base := strings.TrimRight(strings.TrimSpace(cfg.FileBridgeBase), "/")
	if base == "" {
		return
	}
	now := time.Now
	if cfg.Now != nil {
		now = cfg.Now
	}
	claims := FileBridgeClaims{
		OwnerUserID:   grant.OwnerUserID,
		WorkspaceID:   req.WorkspaceID,
		EnvironmentID: req.EnvironmentID,
		ManagedRunID:  resolveManagedRunIDForBridge(ctx, cfg, req),
		Purpose:       req.Purpose,
		Shared:        grant.Shared,
		ExpiresAtUnix: now().UTC().Add(10 * time.Minute).Unix(),
	}
	token, err := SignFileBridgeToken(cfg.Token, claims)
	if err != nil {
		return
	}
	grant.FileBridgeURL = base + api.LarkFileBridgePath
	grant.FileBridgeToken = token
}

func resolveManagedRunIDForBridge(ctx context.Context, cfg BuiltinMCPLarkConfig, req api.BuiltinLarkRequest) string {
	if req.ManagedCall == nil {
		return ""
	}
	sessionID := strings.TrimSpace(req.ManagedCall.SessionID)
	if sessionID == "" {
		return ""
	}
	if cfg.Sessions != nil {
		if sess, _, err := cfg.Sessions.GetSession(ctx, req.WorkspaceID, sessionID); err == nil && strings.TrimSpace(sess.ManagedRunID) != "" {
			return strings.TrimSpace(sess.ManagedRunID)
		}
	}
	if cfg.Orchestrator != nil {
		if rec, err := cfg.Orchestrator.GetRun(ctx, req.WorkspaceID, sessionID); err == nil && strings.TrimSpace(rec.RunID) != "" {
			return strings.TrimSpace(rec.RunID)
		}
	}
	return ""
}

func attachCallCredential(ctx context.Context, cfg BuiltinMCPLarkConfig, entPrincipal enterpriseconnector.Principal, req api.BuiltinLarkRequest, conns []enterpriseconnector.LarkCLIConnection, sharedProvider, sharedTenant string, shared bool, grant *api.BuiltinLarkGrant) {
	selectedID, reason := selectLarkConnection(req.ConnectionID, conns, sharedProvider, sharedTenant, shared)
	if selectedID == "" {
		grant.AuthRequiredReason = reason
		return
	}
	grant.SelectedConnectionID = selectedID
	err := cfg.Enterprise.WithLarkCLICredential(ctx, entPrincipal, enterpriseconnector.LarkCLIRequest{WorkspaceID: req.WorkspaceID, ConnectionID: selectedID}, func(access enterpriseconnector.LarkCLIAccess) error {
		grant.Provider = access.Provider
		grant.AppID = access.AppID
		grant.ExternalTenantID = access.ExternalTenantID
		grant.UserAccessToken = access.UserAccessToken
		grant.GrantedScopes = slices.Clone(access.GrantedScopes)
		return nil
	})
	if err != nil {
		grant.UserAccessToken = ""
		grant.AuthRequiredReason = "credential_unavailable"
	}
}

func selectLarkConnection(requestedID string, conns []enterpriseconnector.LarkCLIConnection, sharedProvider, sharedTenant string, shared bool) (string, string) {
	matching := filterEligibleLarkConnections(conns, sharedProvider, sharedTenant, shared)
	if reqID := strings.TrimSpace(requestedID); reqID != "" {
		return findRequestedLarkConnection(reqID, matching)
	}
	if len(matching) == 0 {
		return "", "no_authorized_connection"
	}
	if len(matching) > 1 {
		return "", "multiple_connections_select_required"
	}
	return matching[0].ID, ""
}

func filterEligibleLarkConnections(conns []enterpriseconnector.LarkCLIConnection, sharedProvider, sharedTenant string, shared bool) []enterpriseconnector.LarkCLIConnection {
	matching := make([]enterpriseconnector.LarkCLIConnection, 0, len(conns))
	for _, c := range conns {
		if !c.Ready || !c.Active {
			continue
		}
		if shared && (c.Provider != sharedProvider || c.ExternalTenantID != sharedTenant) {
			continue
		}
		matching = append(matching, c)
	}
	return matching
}

func findRequestedLarkConnection(reqID string, matching []enterpriseconnector.LarkCLIConnection) (string, string) {
	for _, c := range matching {
		if c.ID == reqID {
			return c.ID, ""
		}
	}
	return "", "requested_connection_unavailable"
}

func summarizeLarkConnections(conns []enterpriseconnector.LarkCLIConnection) []api.BuiltinLarkConnectionSummary {
	out := make([]api.BuiltinLarkConnectionSummary, 0, len(conns))
	for _, c := range conns {
		out = append(out, api.BuiltinLarkConnectionSummary{
			ID:               c.ID,
			Provider:         c.Provider,
			AppID:            c.AppID,
			ExternalSubject:  c.ExternalSubject,
			ExternalTenantID: c.ExternalTenantID,
			GrantedScopes:    slices.Clone(c.GrantedScopes),
			Ready:            c.Ready,
			Active:           c.Active,
		})
	}
	return out
}

func toEnterprisePrincipal(p identity.Principal) enterpriseconnector.Principal {
	out := enterpriseconnector.Principal{
		SubjectID:              p.SubjectID,
		WorkspaceIDs:           slices.Clone(p.WorkspaceIDs),
		WorkspaceOrganizations: make(map[string]string, len(p.Memberships)),
		SystemAdmin:            p.HasRole(identity.RoleSystemAdmin),
	}
	for _, m := range p.Memberships {
		if m.OrganizationID != "" {
			out.WorkspaceOrganizations[m.WorkspaceID] = m.OrganizationID
		}
		if m.Role == identity.WorkspaceAdmin {
			out.WorkspaceAdminIDs = append(out.WorkspaceAdminIDs, m.WorkspaceID)
		}
	}
	for _, o := range p.Organizations {
		out.OrganizationIDs = append(out.OrganizationIDs, o.ID)
	}
	for _, m := range p.OrganizationMemberships {
		if m.Role == identity.OrganizationAdmin {
			out.OrganizationAdminIDs = append(out.OrganizationAdminIDs, m.OrganizationID)
		}
	}
	return out
}

type FileBridgeClaims struct {
	OwnerUserID   string `json:"ownerUserId"`
	WorkspaceID   string `json:"workspaceId"`
	EnvironmentID string `json:"environmentId,omitempty"`
	ManagedRunID  string `json:"managedRunId,omitempty"`
	Purpose       string `json:"purpose,omitempty"`
	Shared        bool   `json:"shared,omitempty"`
	ExpiresAtUnix int64  `json:"exp"`
}

func SignFileBridgeToken(secret string, claims FileBridgeClaims) (string, error) {
	if len(secret) < 32 || claims.OwnerUserID == "" || claims.WorkspaceID == "" {
		return "", assetlibrary.ErrInvalid
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, fileBridgeSigningKey(secret))
	_, _ = mac.Write([]byte(encoded))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encoded + "." + sig, nil
}

func VerifyFileBridgeToken(secret, token string, now time.Time) (FileBridgeClaims, bool) {
	encoded, sig, ok := splitBridgeToken(secret, token)
	if !ok {
		return FileBridgeClaims{}, false
	}
	mac := hmac.New(sha256.New, fileBridgeSigningKey(secret))
	_, _ = mac.Write([]byte(encoded))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return FileBridgeClaims{}, false
	}
	return decodeAndValidateBridgeClaims(encoded, now)
}

func splitBridgeToken(secret, token string) (string, []byte, bool) {
	if len(secret) < 32 {
		return "", nil, false
	}
	encoded, sigRaw, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || encoded == "" || sigRaw == "" {
		return "", nil, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigRaw)
	if err != nil {
		return "", nil, false
	}
	return encoded, sig, true
}

func decodeAndValidateBridgeClaims(encoded string, now time.Time) (FileBridgeClaims, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return FileBridgeClaims{}, false
	}
	var claims FileBridgeClaims
	if json.Unmarshal(raw, &claims) != nil || claims.OwnerUserID == "" || claims.WorkspaceID == "" || now.Unix() > claims.ExpiresAtUnix {
		return FileBridgeClaims{}, false
	}
	return claims, true
}

func fileBridgeSigningKey(secret string) []byte {
	sum := sha256.Sum256([]byte("fusion-lark-file-bridge-v1:" + secret))
	return sum[:]
}
