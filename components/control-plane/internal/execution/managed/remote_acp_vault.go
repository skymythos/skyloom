package managed

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/security/egressauth"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/secretstorage"
)

const (
	defaultVaultLeaseTTL   = 2 * time.Hour
	defaultSandboxNoProxy  = "127.0.0.1,localhost,::1,.svc,.svc.cluster.local"
	proxyAuthPasswordValue = "fusion"
)

type SandboxPlaceholderVault interface {
	IssueSandboxPlaceholderValues(ctx context.Context, sandboxID string, scope secretstorage.Scope, entryIDs []string, ttl time.Duration) ([]string, error)
	RevokeSandboxLeasesCtx(ctx context.Context, sandboxID string)
}

func stageVaultPlaceholders(ctx context.Context, opts RemoteACPOptions, envs map[string]string) error {
	if opts.SandboxID != "" {
		envs["FUSION_SANDBOX_ID"] = opts.SandboxID
	}
	if opts.EgressProxyURL != "" {
		applyEgressProxyEnv(opts.EgressProxyURL, opts.SandboxID, opts.Node.Model.BaseURL, envs)
	}
	if opts.SecretVault == nil || len(opts.Node.VaultSecrets) == 0 {
		return nil
	}
	if strings.TrimSpace(opts.SandboxID) == "" {
		return fmt.Errorf("%w: sandbox id is required for vault placeholders", ErrInvalidSpec)
	}
	for _, b := range opts.Node.VaultSecrets {
		scope := secretstorage.Scope{
			OrgID:       b.OrgID,
			WorkspaceID: b.WorkspaceID,
			OwnerID:     b.OwnerID,
			Purpose:     b.Purpose,
		}
		issued, err := opts.SecretVault.IssueSandboxPlaceholderValues(ctx, opts.SandboxID, scope, []string{b.EntryID}, defaultVaultLeaseTTL)
		if err != nil {
			return fmt.Errorf("issue vault placeholder for %s: %w", b.EnvName, err)
		}
		if len(issued) > 0 {
			envs[b.EnvName] = issued[0]
		}
	}
	return nil
}

func applyEgressProxyEnv(rawProxyURL, sandboxID, modelBaseURL string, envs map[string]string) {
	trimmed := strings.TrimSpace(rawProxyURL)
	if trimmed == "" {
		return
	}
	// 多副本逗号列表取首个地址作为出网代理入口。
	if first, _, ok := strings.Cut(trimmed, ","); ok {
		trimmed = strings.TrimSpace(first)
	}
	proxyURL := attachSandboxProxyUserinfo(trimmed, sandboxID)
	envs["FUSION_EGRESS_PROXY_URL"] = proxyURL
	envs["HTTP_PROXY"] = proxyURL
	envs["http_proxy"] = proxyURL
	noProxy := buildSandboxNoProxy(envs["NO_PROXY"], modelBaseURL)
	envs["NO_PROXY"] = noProxy
	envs["no_proxy"] = noProxy
}

func attachSandboxProxyUserinfo(rawURL, sandboxID string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return rawURL
	}
	sbID := strings.TrimSpace(sandboxID)
	if sbID != "" && u.User == nil {
		password := proxyAuthPasswordValue
		if derived := egressauth.DeriveProxyPassword(os.Getenv("FUSION_GATEWAY_SERVICE_TOKEN"), sbID); derived != "" {
			password = derived
		}
		u.User = url.UserPassword(sbID, password)
	}
	return u.String()
}

func buildSandboxNoProxy(existing, modelBaseURL string) string {
	parts := []string{defaultSandboxNoProxy}
	if trimmed := strings.TrimSpace(existing); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if u, err := url.Parse(strings.TrimSpace(modelBaseURL)); err == nil && u.Hostname() != "" {
		parts = append(parts, u.Hostname())
	}
	return strings.Join(parts, ",")
}
