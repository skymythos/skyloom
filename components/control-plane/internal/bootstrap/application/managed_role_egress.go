package application

import (
	"context"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type cloneEnvironmentReader interface {
	Get(context.Context, identity.Principal) (developmentenvironment.Environment, error)
}

type managedRoleProxyIssuer interface {
	IssueManagedRoleEgress(context.Context, string, string, uint64, *url.URL) (remotetask.CloneEgressLease, error)
}

// Each MCP gets its own authority-scoped lease, delivered only to that MCP's
// loopback proxy. Agent CLI processes never receive the proxy credentials.
// 远端 MCP 的地址按 lease.mcpPolicy 检查：允许明文时可以是 HTTP 地址，零值只允许 HTTPS 公网地址。
func prepareManagedRoleEgress(ctx context.Context, principal identity.Principal, input managedruntime.StartRequest, result capabilityprovisioner.Result, environments cloneEnvironmentReader, proxy managedRoleProxyIssuer, instanceIP, listenAddress string, lease ownerConnectorLease) (_ capabilityprovisioner.Result, resultErr error) {
	needsEgress, err := managedRoleNeedsEgress(result)
	if err != nil {
		return capabilityprovisioner.Result{}, err
	}
	if !needsEgress {
		return result, nil
	}
	if environments == nil || proxy == nil {
		return capabilityprovisioner.Result{}, managedruntime.ErrUnavailable
	}
	environment, err := environments.Get(ctx, principal)
	if err != nil || !environment.Ready || environment.OwnerID != principal.SubjectID || environment.ID == "" || environment.Generation != input.Workspace.EnvironmentGeneration || environment.DeletedAt != nil {
		return capabilityprovisioner.Result{}, managedruntime.ErrUnavailable
	}
	ip := net.ParseIP(strings.TrimSpace(instanceIP))
	_, port, err := net.SplitHostPort(listenAddress)
	if ip == nil || err != nil || port == "" {
		return capabilityprovisioner.Result{}, managedruntime.ErrUnavailable
	}
	proxyURL := "http://" + net.JoinHostPort(ip.String(), port)
	leases := []remotetask.CloneEgressLease{}
	defer func() {
		if resultErr == nil {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		for _, lease := range leases {
			if lease.Release != nil {
				_ = lease.Release(cleanupCtx)
			}
		}
	}()
	if result.MCPSecrets == nil {
		result.MCPSecrets = make(map[string]sandbox.SecretMaterial)
	}
	for index := range result.Lock.RemoteMCP {
		remote := &result.Lock.RemoteMCP[index]
		if remote.MCPGateway {
			continue
		}
		upstream, parseErr := lease.mcpPolicy.Check(remote.URL)
		if parseErr != nil {
			return capabilityprovisioner.Result{}, managedruntime.ErrInvalid
		}
		if managedMCPNeedsConnector(*remote, result.MCPSecrets[remote.ID]) {
			lease.connectionRef, lease.revision = input.ConnectionRef, input.ConnectionRevision
			leased, _, leaseErr := leaseOwnerConnectorMaterial(ctx, principal, input.Workspace.WorkspaceID, input.InvocationID, remote.ID, remote.ConnectorSlots, remote.CredentialHeaders, &lease)
			if leaseErr != nil {
				return capabilityprovisioner.Result{}, leaseErr
			}
			if result.MCPSecrets[remote.ID] == nil {
				result.MCPSecrets[remote.ID] = make(sandbox.SecretMaterial)
			}
			for name, value := range leased {
				result.MCPSecrets[remote.ID][name] = value
			}
			result.Lock.ConnectorBindings = append(result.Lock.ConnectorBindings, lease.bindings...)
			lease.bindings = nil
		}
		// A lease grants an authority, not a URL containing request parameters.
		authority := &url.URL{Scheme: upstream.Scheme, Host: upstream.Host}
		lease, issueErr := proxy.IssueManagedRoleEgress(ctx, principal.SubjectID, environment.ID, environment.Generation, authority)
		if issueErr != nil {
			return capabilityprovisioner.Result{}, managedruntime.ErrUnavailable
		}
		leases = append(leases, lease)
		remote.EgressProxyURL, remote.EgressProxyTaskID, remote.EgressProxyTokenEnv = proxyURL, lease.Username, "FUSION_MCP_EGRESS_TOKEN"
		if result.MCPSecrets[remote.ID] == nil {
			result.MCPSecrets[remote.ID] = make(sandbox.SecretMaterial)
		}
		result.MCPSecrets[remote.ID][remote.EgressProxyTokenEnv] = []byte(lease.Token)
	}
	return result, nil
}
