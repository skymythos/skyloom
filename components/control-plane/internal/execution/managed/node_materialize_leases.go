package managed

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func prependEnvPATH(envs map[string]string, binDir string) {
	cur := strings.TrimSpace(envs["PATH"])
	if cur == "" {
		cur = defaultSandboxPath
	}
	envs["PATH"] = binDir + ":" + cur
}

func markDirectoryExecutable(ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, dir string) error {
	_, _, _, err := RunSandboxCommand(ctx, client, target, "/tmp", map[string]string{"FUSION_BIN_DIR": dir}, "sh", "-c", `chmod +x "$FUSION_BIN_DIR"/* 2>/dev/null || true`)
	return err
}

func cleanupSandboxConfigDir(ctx context.Context, opts RemoteACPOptions, configDir string) {
	if opts.Client == nil || !strings.HasPrefix(configDir, sandboxConfigBaseDir+"/") {
		return
	}
	_, _, _, _ = RunSandboxCommand(ctx, opts.Client, opts.Target, "/tmp", map[string]string{"FUSION_CFG_DIR": configDir}, "sh", "-c", `rm -rf "$FUSION_CFG_DIR"`)
}

func setupNodeLeases(opts *RemoteACPOptions) (string, func() ModelUsage, error) {
	if opts.domain == DomainSession && opts.Node.Materialize != nil && slices.ContainsFunc(opts.Node.Materialize.MCPServers, hasLegacyGatewayLease) {
		return "", nil, fmt.Errorf("%w: legacy MCP Gateway credential, start a new managed session", ErrInvalidSpec)
	}
	mcpToken, revokeMCP, err := applyMCPBridgeLease(opts)
	if err != nil {
		return "", nil, err
	}
	opts.Sanitize = wrapMaterializationSanitizer(opts.Sanitize, *opts)
	revokeLease, err := applyModelProxyLease(opts)
	if err != nil {
		revokeMCP()
		return "", nil, err
	}
	return mcpToken, func() ModelUsage {
		usage := revokeLease()
		revokeMCP()
		return usage
	}, nil
}

func hasLegacyGatewayLease(server MCPServerSpec) bool {
	u, err := url.Parse(server.URL)
	if err != nil || !strings.HasSuffix(path.Dir(u.Path), "/mcp") {
		return false
	}
	id, err := hex.DecodeString(path.Base(u.Path))
	if err != nil || len(id) != 32 {
		return false
	}
	for name, value := range server.Headers {
		if strings.EqualFold(name, "Authorization") && !strings.HasPrefix(value, "Bearer v4.") {
			return true
		}
	}
	return false
}

func applyMCPBridgeLease(opts *RemoteACPOptions) (string, func(), error) {
	if opts == nil || opts.MCPBridge == nil || !opts.MCPBridge.Enabled() {
		return "", func() {}, nil
	}
	var approved *toolApprovalGrant
	if grant := opts.approvalGrant; grant.ServerName == "fusion-managed" {
		grant.Confirmed = true
		approved = &grant
	}
	mcpURL, token, err := opts.MCPBridge.mintLeaseWithApproval(
		opts.WorkspaceID, opts.RunID, opts.Node.ID, opts.Attempt, opts.Node.ToolPolicies, approved,
	)
	if err != nil {
		return "", func() {}, err
	}
	var cloned NodeMaterializationSpec
	if opts.Node.Materialize != nil {
		cloned = *opts.Node.Materialize
		cloned.MCPServers = append([]MCPServerSpec(nil), opts.Node.Materialize.MCPServers...)
	}
	cloned.MCPServers = append(cloned.MCPServers, MCPServerSpec{
		Name: "fusion-managed", Type: "http", URL: mcpURL, Headers: map[string]string{"Authorization": "Bearer " + token},
	})
	opts.Node.Materialize = &cloned
	return token, func() { opts.MCPBridge.RevokeLease(token) }, nil
}

func markWaitingIfMCPParked(opts RemoteACPOptions, mcpToken string, out *NodeResult, finalErr error) {
	if finalErr != nil || mcpToken == "" || !opts.MCPBridge.TakeParkSignal(mcpToken) {
		return
	}
	out.State = string(StateWaiting)
	if req := opts.MCPBridge.TakePendingApproval(mcpToken); req != nil {
		out.PendingApproval = req
	} else {
		out.WaitingForChildTasks = true
	}
}

func cleanupNodeConfigIfNeeded(ctx context.Context, opts RemoteACPOptions) {
	if shouldCleanupMaterializedDir(opts) {
		cleanupSandboxConfigDir(context.WithoutCancel(ctx), opts, nodeConfigDir(opts))
	}
}

func nodeConfigDir(opts RemoteACPOptions) string {
	return path.Join(sandboxConfigBaseDir, opts.RunID, opts.Node.ID)
}

func shouldCleanupMaterializedDir(opts RemoteACPOptions) bool {
	mat := opts.Node.Materialize
	return mat != nil && (mat.TaskRequirement != "" || len(mat.MCPServers) > 0 || len(mat.Packages) > 0 || len(mat.LarkCLI) > 0 || len(mat.GitCredentials) > 0 || mat.PlatformCLI != nil)
}

func safeRelativeToken(tok string) bool {
	t := strings.TrimSpace(tok)
	return t != "" && t != "." && t != ".." && !strings.Contains(t, "/") && !strings.Contains(t, "\\")
}

func validateManagedMCPHeaders(servers []MCPServerSpec, bridge *MCPBridge, strict bool) error {
	if !strict {
		return nil
	}
	internalPrefix := ""
	if bridge != nil && bridge.baseURL != "" {
		internalPrefix = bridge.baseURL + managedMCPRoutePrefix
	}
	for _, srv := range servers {
		if internalPrefix != "" && strings.HasPrefix(strings.TrimSpace(srv.URL), internalPrefix) {
			continue
		}
		if isMCPGatewayLeaseServer(srv) {
			continue
		}
		for k, v := range srv.Headers {
			if isSensitiveAuthHeader(k) && !isPlaceholderAuthValue(v) {
				return fmt.Errorf("%w: unmanaged auth header %q on external MCP %q is forbidden", ErrInvalidSpec, k, srv.Name)
			}
		}
	}
	return nil
}

func isMCPGatewayLeaseServer(srv MCPServerSpec) bool {
	return isMCPGatewayLeaseURL(srv.URL) && hasValidMCPGatewayLeaseHeaders(srv.Headers)
}

func isMCPGatewayLeaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return isMCPGatewayLeasePath(u.Path)
}

func isMCPGatewayLeasePath(urlPath string) bool {
	if !strings.HasSuffix(path.Dir(urlPath), "/mcp") {
		return false
	}
	base := path.Base(urlPath)
	decoded, err := hex.DecodeString(base)
	return err == nil && len(decoded) == 32 && strings.ToLower(base) == base
}

func hasValidMCPGatewayLeaseHeaders(headers map[string]string) bool {
	for k, v := range headers {
		if !isSensitiveAuthHeader(k) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(k), "Authorization") {
			return false
		}
		trimmed := strings.TrimSpace(v)
		if !strings.HasPrefix(trimmed, "Bearer v4.") && !strings.HasPrefix(trimmed, "Bearer v3.") && !isPlaceholderAuthValue(trimmed) {
			return false
		}
	}
	return true
}

func isSensitiveAuthHeader(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "authorization", "x-api-key", "cookie", "proxy-authorization":
		return true
	default:
		return false
	}
}

func isPlaceholderAuthValue(val string) bool {
	trimmed := strings.TrimSpace(val)
	if strings.HasPrefix(trimmed, "fph_") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "bearer ") {
		return strings.HasPrefix(strings.TrimSpace(trimmed[7:]), "fph_")
	}
	return false
}

func (p *ModelProxy) OpenSessionLease(slotKey string, spec ModelLeaseSpec) (string, string, func() ModelUsage, error) {
	if slotKey == "" {
		return "", "", nil, fmt.Errorf("%w: session slot key is required", ErrInvalidSpec)
	}
	now := p.now().UTC()
	grant, err := p.newGrant(spec, now)
	if err != nil {
		return "", "", nil, err
	}
	p.mu.Lock()
	p.sweepExpiredLocked(now)
	token := p.slotTokens[slotKey]
	if token == "" {
		if len(p.slotTokens) >= maxIdleSessionSlots {
			for k, tok := range p.slotTokens {
				if len(p.grants[tok]) == 0 {
					delete(p.slotTokens, k)
				}
			}
		}
		tok, tokErr := newLeaseToken()
		if tokErr != nil {
			p.mu.Unlock()
			return "", "", nil, tokErr
		}
		token = tok
		p.slotTokens[slotKey] = token
	}
	grant.token = token
	p.grants[token] = append(p.grants[token], grant)
	p.mu.Unlock()
	var once sync.Once
	var usage ModelUsage
	return token, p.leaseURL(token), func() ModelUsage {
		once.Do(func() { usage = p.revokeSessionGrant(token, grant) })
		return usage
	}, nil
}

func (p *ModelProxy) revokeSessionGrant(token string, target *modelLease) ModelUsage {
	if p == nil || target == nil {
		return ModelUsage{}
	}
	p.mu.Lock()
	list := p.grants[token]
	kept := list[:0]
	for _, g := range list {
		if g != target {
			kept = append(kept, g)
		}
	}
	if len(kept) == 0 {
		delete(p.grants, token)
	} else {
		p.grants[token] = kept
	}
	p.mu.Unlock()
	return target.usage()
}
