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
	return resolveSessionMCPForPrincipal(ctx, envSvc, assets, sessionMCPPrincipal(workspaceID, actorID), workspaceID, environmentID, sessionID, bindings, false)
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
		resolvedServers, err := resolveSingleBindingServers(ctx, envSvc, assets, principal, workspaceID, envID, sessionID, binding, requirePolicy, baseline, serverOwners)
		if err != nil {
			return nil, nil, err
		}
		servers = append(servers, resolvedServers...)
	}
	policies, err := finalizeSessionMCPPolicies(ctx, bindings, baseline, serverOwners)
	if err != nil {
		return nil, nil, err
	}
	return servers, policies, nil
}

func resolveSingleBindingServers(
	ctx context.Context,
	envSvc RuntimeEnvironmentResolver,
	assets MarketplacePolicyLookup,
	principal iam.Principal,
	workspaceID, envID, sessionID string,
	binding MCPBinding,
	requirePolicy bool,
	baseline map[string]assetlibrary.MCPAssetPolicy,
	serverOwners map[string]string,
) ([]managed.MCPServerSpec, error) {
	assetID, version := ParseMCPBindingAssetRef(binding.MCPID)
	if assetID == "" {
		return nil, nil
	}
	if err := recordSessionMCPPolicy(ctx, assets, assetID, baseline); err != nil {
		return nil, err
	}
	rules, _ := buildBindingToolPolicySet(binding, baseline[assetID], true)
	if IsUnattendedScheduledContext(ctx) || isOpenExternalGroupContext(ctx) {
		rules = DowngradeAskPoliciesToDeny(rules)
	}
	bindingEnvID := envID
	if binding.CredentialMode == CredentialModeOBO {
		bindingEnvID = artifactruntime.DefaultEnvironmentID
	}
	resolvedServers, err := resolveBindingRuntimeServers(ctx, envSvc, principal, workspaceID, bindingEnvID, sessionID, binding.MCPID, assetID, version, rules)
	if err != nil {
		return nil, err
	}
	if err := claimResolvedServerNames(resolvedServers, binding.MCPID, requirePolicy, serverOwners); err != nil {
		return nil, err
	}
	return resolvedServers, nil
}

func claimResolvedServerNames(resolvedServers []managed.MCPServerSpec, mcpID string, requirePolicy bool, serverOwners map[string]string) error {
	if requirePolicy && len(resolvedServers) == 0 {
		return ErrReleaseUnavailable
	}
	for _, server := range resolvedServers {
		if _, duplicate := serverOwners[server.Name]; duplicate || server.Name == "fusion-managed" {
			return ErrReleaseUnavailable
		}
		serverOwners[server.Name] = mcpID
	}
	return nil
}

func finalizeSessionMCPPolicies(
	ctx context.Context,
	bindings []MCPBinding,
	baseline map[string]assetlibrary.MCPAssetPolicy,
	serverOwners map[string]string,
) (*managed.ToolPolicySet, error) {
	policies := MergeToolPoliciesWithBaseline(bindings, nil, baseline)
	if IsUnattendedScheduledContext(ctx) || isOpenExternalGroupContext(ctx) {
		policies = DowngradeAskPoliciesToDeny(policies)
	}
	if policies == nil {
		return nil, nil
	}
	for name, id := range serverOwners {
		if _, conflict := policies.Servers[name]; conflict && name != id {
			return nil, ErrReleaseUnavailable
		}
		if rules := policies.Servers[id]; rules != nil {
			policies.Servers[name] = rules
		}
	}
	return policies, nil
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
) ([]managed.MCPServerSpec, error) {
	if envSvc == nil {
		return nil, nil
	}
	scope := api.ManagedToolScope{
		WorkspaceID: workspaceID, SessionID: sessionID, DefaultPolicy: string(rules.Default),
		ToolPolicies: make(map[string]string, len(rules.Tools)),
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

func requiresOBOMCPCredentialMode(resolved assetlibrary.ResolvedCapability) bool {
	if resolved.MCP == nil {
		return false
	}
	authType := strings.ToLower(strings.TrimSpace(resolved.MCP.Source.Auth.Type))
	return authType == "oauth" || authType == api.AuthTypeEnterpriseConnector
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
