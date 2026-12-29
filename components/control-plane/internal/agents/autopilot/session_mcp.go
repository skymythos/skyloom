package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// RuntimeEnvironmentResolver 抽象环境运行时的受控解析能力，避免 autopilot 直接依赖 sandbox/profile。
type RuntimeEnvironmentResolver interface {
	ResolveManagedMCP(ctx context.Context, p iam.Principal, environmentID string, binding artifactruntime.Binding, scope api.ManagedToolScope) (artifactruntime.Payload, error)
}

// MarketplacePolicyLookup 读取 Marketplace MCP 资产当前生效策略。
type MarketplacePolicyLookup interface {
	EffectiveMCPAssetPolicy(ctx context.Context, assetID string) (assetlibrary.MCPAssetPolicy, error)
}

// NewSessionMCPResolver 构建会话启动时的外部 MCP 物化与按服务隔离策略合并解析器。
func NewSessionMCPResolver(envSvc RuntimeEnvironmentResolver, assets MarketplacePolicyLookup) SessionMCPResolver {
	if envSvc == nil && assets == nil {
		return nil
	}
	return func(ctx context.Context, workspaceID, actorID, environmentID, sessionID string, bindings []MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
		return resolveSessionMCPBindings(ctx, envSvc, assets, workspaceID, actorID, environmentID, sessionID, bindings)
	}
}

type AuthorizedSessionMCPResolver func(context.Context, iam.Principal, string, string, string, []MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error)

func NewAuthorizedSessionMCPResolver(envSvc RuntimeEnvironmentResolver, assets MarketplacePolicyLookup) AuthorizedSessionMCPResolver {
	if envSvc == nil || assets == nil {
		return nil
	}
	return func(ctx context.Context, principal iam.Principal, workspaceID, environmentID, sessionID string, bindings []MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
		return resolveSessionMCPForPrincipal(ctx, envSvc, assets, principal, workspaceID, environmentID, sessionID, bindings, true)
	}
}

func resolveSessionMCPBindings(
	ctx context.Context,
	envSvc RuntimeEnvironmentResolver,
	assets MarketplacePolicyLookup,
	workspaceID, actorID, environmentID, sessionID string,
	bindings []MCPBinding,
) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
	principal := sessionMCPPrincipal(workspaceID, actorID)
	if p, ok := iam.PrincipalFromContext(ctx); ok && strings.TrimSpace(p.SubjectID) != "" {
		principal = p
	}
	return resolveSessionMCPForPrincipal(ctx, envSvc, assets, principal, workspaceID, environmentID, sessionID, bindings, false)
}

func resolveSessionMCPForPrincipal(
	ctx context.Context,
	envSvc RuntimeEnvironmentResolver,
	assets MarketplacePolicyLookup,
	principal iam.Principal,
	workspaceID, environmentID, sessionID string,
	bindings []MCPBinding,
	requirePolicy bool,
) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
	if len(bindings) == 0 {
		return nil, nil, nil
	}
	envID := firstNonEmptyTrimmed(environmentID, artifactruntime.DefaultEnvironmentID)

	var servers []managed.MCPServerSpec
	serverOwners := make(map[string]string, len(bindings))
	baseline := make(map[string]assetlibrary.MCPAssetPolicy, len(bindings))

	for _, binding := range bindings {
		assetID, version := ParseMCPBindingAssetRef(binding.MCPID)
		if assetID == "" {
			continue
		}
		if err := recordSessionMCPPolicy(ctx, assets, assetID, baseline); err != nil {
			return nil, nil, err
		}
		rules, _ := buildBindingToolPolicySet(binding, baseline[assetID], true)
		if IsUnattendedScheduledContext(ctx) || isOpenExternalGroupContext(ctx) {
			rules = DowngradeAskPoliciesToDeny(rules)
		}
		bindingEnvID := envID
		bindingCtx := ctx
		mode := effectiveMCPCredentialMode(binding.CredentialMode)
		var larkCaller *api.LarkCallerIdentity
		if mode == CredentialModeOBO || mode == CredentialModeBot {
			bindingEnvID = artifactruntime.DefaultEnvironmentID
		}
		if mode == CredentialModeBot {
			if botScope, ok := larkCallerScopeFromContext(ctx); ok {
				bindingCtx = mcpgateway.WithBindingPurpose(bindingCtx, botScope.purpose)
				larkCaller = botScope.caller
			}
		}
		callerIdentity := buildVerifiedCallerIdentity(bindingCtx, principal, workspaceID, sessionID, string(mode))
		resolvedServers, err := resolveBindingRuntimeServers(bindingCtx, envSvc, principal, workspaceID, bindingEnvID, sessionID, binding.MCPID, assetID, version, rules, larkCaller, callerIdentity)
		if err != nil {
			return nil, nil, err
		}
		if requirePolicy && len(resolvedServers) == 0 {
			return nil, nil, ErrReleaseUnavailable
		}
		for _, server := range resolvedServers {
			if _, duplicate := serverOwners[server.Name]; duplicate || server.Name == "fusion-managed" {
				return nil, nil, ErrReleaseUnavailable
			}
			serverOwners[server.Name] = binding.MCPID
		}
		servers = append(servers, resolvedServers...)
	}
	policies := MergeToolPoliciesWithBaseline(bindings, nil, baseline)
	if IsUnattendedScheduledContext(ctx) || isOpenExternalGroupContext(ctx) {
		policies = DowngradeAskPoliciesToDeny(policies)
	}
	if policies != nil {
		for name, id := range serverOwners {
			if _, conflict := policies.Servers[name]; conflict && name != id {
				return nil, nil, ErrReleaseUnavailable
			}
			if rules := policies.Servers[id]; rules != nil {
				policies.Servers[name] = rules
			}
		}
	}
	return servers, policies, nil
}

func recordSessionMCPPolicy(ctx context.Context, assets MarketplacePolicyLookup, assetID string, baseline map[string]assetlibrary.MCPAssetPolicy) error {
	if assets == nil {
		return ErrUnavailable
	}
	policy, err := assets.EffectiveMCPAssetPolicy(ctx, assetID)
	if err != nil {
		return ErrUnavailable
	}
	if !policy.Enabled {
		return ErrReleaseUnavailable
	}
	baseline[assetID] = policy
	return nil
}

func sessionMCPPrincipal(workspaceID, actorID string) iam.Principal {
	subject := firstNonEmptyTrimmed(actorID, "system:autopilot")
	principal := iam.Principal{
		SubjectID:    subject,
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: workspaceID, Role: iam.WorkspaceMember}},
	}
	if subject == "system:autopilot" {
		principal.PlatformRole = iam.PlatformRoleAdmin
	}
	return principal
}

func resolveBindingRuntimeServers(
	ctx context.Context,
	envSvc RuntimeEnvironmentResolver,
	principal iam.Principal,
	workspaceID, envID, sessionID, mcpID, assetID, version string,
	rules *managed.ToolPolicySet,
	larkCaller *api.LarkCallerIdentity,
	callerIdentity *api.VerifiedCallerIdentity,
) ([]managed.MCPServerSpec, error) {
	if envSvc == nil {
		return nil, nil
	}
	scope := api.ManagedToolScope{
		WorkspaceID:    workspaceID,
		SessionID:      sessionID,
		DefaultPolicy:  string(rules.Default),
		ToolPolicies:   make(map[string]string, len(rules.Tools)),
		LarkCaller:     larkCaller,
		CallerIdentity: callerIdentity,
	}
	for name, rule := range rules.Tools {
		if rule != rules.Default {
			scope.ToolPolicies[name] = string(rule)
		}
	}
	payload, err := envSvc.ResolveManagedMCP(ctx, principal, envID, artifactruntime.Binding{
		Kind: "mcp", ID: assetID, Version: version, TemplateVersion: version,
	}, scope)
	if err != nil {
		if errors.Is(err, artifactruntime.ErrCredentialsRequired) {
			return nil, &MCPAuthorizationRequiredError{
				WorkspaceID: workspaceID,
				AssetID:     assetID,
				MCPID:       mcpID,
				AuthType:    extractMCPAuthType(err),
				Err:         err,
			}
		}
		return nil, fmt.Errorf("%w: resolve managed mcp %s: %w", ErrUnavailable, assetID, err)
	}
	return extractManagedMCPServers(payload.Configurations), nil
}

func extractMCPAuthType(err error) string {
	if typed, ok := errors.AsType[interface {
		Error() string
		Unwrap() error
	}](err); ok {
		lower := strings.ToLower(typed.Error())
		switch {
		case strings.Contains(lower, api.AuthTypeEnterpriseConnector):
			return api.AuthTypeEnterpriseConnector
		case strings.Contains(lower, "oauth"):
			return "oauth"
		}
	}
	return ""
}

func formatWorkspaceMCPConfigBlocker(resolved assetlibrary.ResolvedCapability, err error) mcpBlockerError {
	name := strings.TrimSpace(resolved.Name)
	var keys string
	if errors.Is(err, artifactruntime.ErrCredentialsRequired) {
		_, after, ok := strings.Cut(err.Error(), ":")
		if ok {
			keys = strings.TrimSpace(after)
		}
	}
	code := "workspace_mcp_configuration_unavailable"
	if name != "" {
		code += ":" + name
		if keys != "" {
			code += ":" + keys
		}
	}
	return mcpBlockerError{code: code, err: ErrInvalid}
}

func extractManagedMCPServers(configs []artifactruntime.Configuration) []managed.MCPServerSpec {
	var servers []managed.MCPServerSpec
	for _, cfg := range configs {
		if cfg.Binding.Kind != "mcp" {
			continue
		}
		servers = append(servers, decodeSingleConfigServers(cfg.Content)...)
	}
	return servers
}

func decodeSingleConfigServers(raw json.RawMessage) []managed.MCPServerSpec {
	var decoded struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &decoded) != nil {
		return nil
	}
	var out []managed.MCPServerSpec
	for name, entry := range decoded.MCPServers {
		srvName := strings.TrimSpace(name)
		if srvName == "" {
			continue
		}
		if spec, ok := buildManagedServerSpec(srvName, entry.Command, entry.Args, entry.URL, entry.Headers); ok {
			out = append(out, spec)
		}
	}
	return out
}

func buildManagedServerSpec(name, command string, args []string, url string, headers map[string]string) (managed.MCPServerSpec, bool) {
	if command != "" {
		return managed.MCPServerSpec{Name: name, Type: "stdio", Command: command, Args: args}, true
	}
	if url != "" {
		return managed.MCPServerSpec{Name: name, Type: "http", URL: url, Headers: headers}, true
	}
	return managed.MCPServerSpec{}, false
}

func firstNonEmptyTrimmed(val, fallback string) string {
	if trimmed := strings.TrimSpace(val); trimmed != "" {
		return trimmed
	}
	return fallback
}

func checkOBOMCPContext(ctx context.Context, mode CredentialMode) error {
	if mode != CredentialModeOBO {
		return nil
	}
	if IsUnattendedGroupExecutionContext(ctx) {
		return ErrForbidden
	}
	if IsOpenGroupCallerContext(ctx) {
		return ErrOBOAccountLinkRequired
	}
	return nil
}

func applySessionMCPResolution(ctx context.Context, resolve SessionMCPResolver, workspaceID, actorID, sessionID string, snap ManagedAgent, spec *managed.RunSpec) error {
	if resolve == nil || len(snap.MCPBindings) == 0 || len(spec.Nodes) == 0 {
		return nil
	}
	for _, binding := range snap.MCPBindings {
		if err := checkOBOMCPContext(ctx, binding.CredentialMode); err != nil {
			return err
		}
	}
	mcpServers, mcpPolicies, err := resolve(ctx, workspaceID, actorID, snap.EnvironmentID, sessionID, snap.MCPBindings)
	if err != nil {
		return err
	}
	if len(mcpServers) > 0 {
		if spec.Nodes[0].Materialize == nil {
			spec.Nodes[0].Materialize = &managed.NodeMaterializationSpec{}
		}
		spec.Nodes[0].Materialize.MCPServers = append(spec.Nodes[0].Materialize.MCPServers, mcpServers...)
	}
	if mcpPolicies != nil {
		spec.Nodes[0].ToolPolicies = mcpPolicies
	}
	return nil
}

type (
	sessionBotContextKey struct{}
	larkCallerScopeKey   struct{}
)

type sessionBotContext struct {
	agentID, channel, actorID, callerID, audienceID string
	isMultiUser                                     bool
}

type larkBotCallScope struct {
	purpose string
	caller  *api.LarkCallerIdentity
}

func isEnterpriseConnectorMCP(resolved assetlibrary.ResolvedCapability) bool {
	return resolved.MCP != nil && strings.EqualFold(strings.TrimSpace(resolved.MCP.Source.Auth.Type), api.AuthTypeEnterpriseConnector)
}

func requiresBotMCPCredentialMode(resolved assetlibrary.ResolvedCapability) bool {
	return isEnterpriseConnectorMCP(resolved)
}

func requiresOBOMCPCredentialMode(resolved assetlibrary.ResolvedCapability) bool {
	return resolved.MCP != nil && strings.EqualFold(strings.TrimSpace(resolved.MCP.Source.Auth.Type), "oauth")
}

func isUsableLarkBotConnection(conn IMConnection, workspaceID, agentID string) bool {
	if !conn.Enabled || conn.RevokedAt != nil || conn.WorkspaceID != workspaceID || conn.AgentID != agentID {
		return false
	}
	return isLarkProviderName(conn.Provider)
}

func withSessionBotContext(ctx context.Context, info sessionBotContext) context.Context {
	return context.WithValue(ctx, sessionBotContextKey{}, info)
}

func sessionBotContextFromContext(ctx context.Context) (sessionBotContext, bool) {
	if ctx == nil {
		return sessionBotContext{}, false
	}
	v, ok := ctx.Value(sessionBotContextKey{}).(sessionBotContext)
	return v, ok && v.agentID != ""
}

func withLarkCallerScope(ctx context.Context, scope *larkBotCallScope) context.Context {
	if scope == nil {
		return ctx
	}
	return context.WithValue(ctx, larkCallerScopeKey{}, scope)
}

func larkCallerScopeFromContext(ctx context.Context) (*larkBotCallScope, bool) {
	if ctx == nil {
		return nil, false
	}
	v, ok := ctx.Value(larkCallerScopeKey{}).(*larkBotCallScope)
	return v, ok && v != nil
}

func resolveBoundChatID(info sessionBotContext, opt GroupExecutionOptions, hasOpt bool) string {
	if hasOpt && strings.TrimSpace(opt.ExternalChatID) != "" {
		return strings.TrimSpace(opt.ExternalChatID)
	}
	if info.isMultiUser && isLarkProviderName(info.channel) {
		return strings.TrimSpace(info.audienceID)
	}
	return ""
}

func isLarkProviderName(p string) bool {
	lower := strings.ToLower(strings.TrimSpace(p))
	return lower == "feishu" || lower == "lark"
}

func buildLarkCallerIdentity(info sessionBotContext, opt GroupExecutionOptions, hasOpt bool) *api.LarkCallerIdentity {
	triggerMode := "interactive"
	if hasOpt && strings.TrimSpace(opt.TriggerMode) != "" {
		triggerMode = strings.TrimSpace(opt.TriggerMode)
	} else if !isLarkProviderName(info.channel) && strings.TrimSpace(info.channel) != "" {
		triggerMode = strings.TrimSpace(info.channel)
	}
	actor := firstNonEmptyTrimmed(info.callerID, info.actorID)
	caller := &api.LarkCallerIdentity{ActorUserID: actor, TriggerMode: triggerMode}
	if hasOpt {
		caller.ExternalProvider = strings.TrimSpace(opt.ExternalProvider)
		caller.ExternalTenantKey = strings.TrimSpace(opt.ExternalTenantKey)
		caller.ExternalUnionID = strings.TrimSpace(opt.ExternalUnionID)
		caller.ExternalOpenID = strings.TrimSpace(opt.ExternalOpenID)
		caller.ScheduleID = strings.TrimSpace(opt.ScheduleID)
		caller.ScheduleRunID = strings.TrimSpace(opt.ScheduleRunID)
		caller.ProposerUserID = strings.TrimSpace(opt.ProposerUserID)
	}
	if caller.ExternalProvider == "" && isLarkProviderName(info.channel) {
		caller.ExternalProvider = strings.ToLower(strings.TrimSpace(info.channel))
	}
	return caller
}

func buildVerifiedCallerIdentity(ctx context.Context, principal iam.Principal, workspaceID, sessionID, credentialMode string) *api.VerifiedCallerIdentity {
	info, hasInfo := sessionBotContextFromContext(ctx)
	opt, hasOpt := groupOptionsFromContext(ctx)
	actor := firstNonEmptyTrimmed(info.callerID, firstNonEmptyTrimmed(principal.SubjectID, info.actorID))
	if actor == "" {
		return nil
	}
	caller := &api.VerifiedCallerIdentity{
		ActorUserID:    actor,
		DisplayName:    strings.TrimSpace(principal.DisplayName),
		Email:          strings.TrimSpace(principal.Email),
		WorkspaceID:    strings.TrimSpace(workspaceID),
		EmployeeID:     artifactruntime.EmployeeIDFromContext(ctx),
		SessionID:      strings.TrimSpace(sessionID),
		CredentialMode: strings.TrimSpace(credentialMode),
		TriggerMode:    resolveCallerTriggerMode(info, hasInfo, opt, hasOpt),
	}
	applyExternalCallerIdentity(caller, info, hasInfo, opt, hasOpt)
	if !caller.Valid() {
		return nil
	}
	return caller
}

func groupOptionsFromContext(ctx context.Context) (GroupExecutionOptions, bool) {
	if ctx == nil {
		return GroupExecutionOptions{}, false
	}
	opt, ok := ctx.Value(groupExecutionOptionsKey{}).(GroupExecutionOptions)
	return opt, ok
}

func resolveCallerTriggerMode(info sessionBotContext, hasInfo bool, opt GroupExecutionOptions, hasOpt bool) string {
	if hasOpt && strings.TrimSpace(opt.TriggerMode) != "" {
		return strings.TrimSpace(opt.TriggerMode)
	}
	if hasInfo && strings.TrimSpace(info.channel) != "" && !isLarkProviderName(info.channel) {
		return strings.TrimSpace(info.channel)
	}
	return "interactive"
}

func applyExternalCallerIdentity(caller *api.VerifiedCallerIdentity, info sessionBotContext, hasInfo bool, opt GroupExecutionOptions, hasOpt bool) {
	if hasOpt {
		caller.ExternalProvider = strings.TrimSpace(opt.ExternalProvider)
		caller.ExternalTenantKey = strings.TrimSpace(opt.ExternalTenantKey)
		caller.ExternalUnionID = strings.TrimSpace(opt.ExternalUnionID)
		caller.ExternalOpenID = strings.TrimSpace(opt.ExternalOpenID)
		caller.ExternalChatID = strings.TrimSpace(opt.ExternalChatID)
	}
	if caller.ExternalProvider == "" && hasInfo && isLarkProviderName(info.channel) {
		caller.ExternalProvider = strings.ToLower(strings.TrimSpace(info.channel))
	}
	if caller.ExternalChatID == "" && hasInfo {
		caller.ExternalChatID = resolveBoundChatID(info, opt, hasOpt)
	}
}
