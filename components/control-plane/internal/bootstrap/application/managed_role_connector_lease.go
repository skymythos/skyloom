package application

import (
	"context"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// ownerConnectorLease 用本人连接解析凭据，再经 SecretLease 交给这一次执行。
// 角色、Profile、Root 和会话里只保留连接引用，不保留密钥字节。
type ownerConnectorLease struct {
	resolve       func(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error)
	connectionRef string
	revision      uint64
	bindings      []sandbox.ConnectorBindingLock
	broker        sandbox.SecretLeaseBroker
	// mcpPolicy 是远端 MCP 地址的平台策略。零值只允许 HTTPS 公网地址。
	mcpPolicy mcpendpoint.Policy
}

func leaseOwnerConnectorMaterial(ctx context.Context, principal identity.Principal, workspaceID, taskID, mcpID string, slots []string, headers map[string]string, lease *ownerConnectorLease) (sandbox.SecretMaterial, sandbox.SecretLeaseRef, error) {
	if len(slots) == 0 && len(headers) == 0 {
		return nil, sandbox.SecretLeaseRef{}, nil
	}
	if lease == nil || lease.resolve == nil || lease.broker == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) || strings.TrimSpace(taskID) == "" || strings.TrimSpace(mcpID) == "" {
		return nil, sandbox.SecretLeaseRef{}, ErrManagedRoleMCPAuthenticationUnsupported
	}
	ctx = identity.WithPrincipal(ctx, principal)
	if lease.connectionRef == "" {
		return nil, sandbox.SecretLeaseRef{}, collaboration.ErrForbidden
	}
	connection, material, err := lease.resolve(ctx, principal.SubjectID, workspaceID, lease.connectionRef)
	defer func() {
		for _, value := range material {
			clear(value)
		}
	}()
	if err != nil {
		return nil, sandbox.SecretLeaseRef{}, err
	}
	if len(material) == 0 || connection.ID != lease.connectionRef || connection.Revision == 0 || lease.revision != 0 && connection.Revision != lease.revision {
		return nil, sandbox.SecretLeaseRef{}, collaboration.ErrForbidden
	}
	selected := sandbox.SecretMaterial{}
	defer func() {
		for _, value := range selected {
			clear(value)
		}
	}()
	value, ok := material[connection.EnvironmentName]
	if !ok || len(value) == 0 || connection.EnvironmentName == "" {
		return nil, sandbox.SecretLeaseRef{}, collaboration.ErrForbidden
	}
	selected[connection.EnvironmentName] = append([]byte(nil), value...)
	for _, slot := range slots {
		if strings.TrimSpace(slot) == "" {
			return nil, sandbox.SecretLeaseRef{}, collaboration.ErrInvalid
		}
		lease.bindings = append(lease.bindings, sandbox.ConnectorBindingLock{CapabilityID: mcpID, Slot: slot, ConnectorID: connection.ID, Revision: connection.Revision})
	}
	for header, env := range headers {
		header, env = strings.TrimSpace(header), strings.TrimSpace(env)
		if header == "" || env == "" || env != connection.EnvironmentName {
			return nil, sandbox.SecretLeaseRef{}, collaboration.ErrInvalid
		}
		value, ok := material[env]
		if !ok || len(value) == 0 {
			return nil, sandbox.SecretLeaseRef{}, collaboration.ErrForbidden
		}
		selected[env] = append([]byte(nil), value...)
	}
	audience := "managed-role:" + taskID + ":" + mcpID + ":" + principal.SubjectID
	ref, err := lease.broker.Issue(ctx, audience, time.Minute, true, selected)
	for _, value := range selected {
		clear(value)
	}
	if err != nil {
		return nil, sandbox.SecretLeaseRef{}, err
	}
	exchanged, err := lease.broker.Exchange(ctx, ref, audience)
	if err != nil {
		_ = lease.broker.Revoke(ctx, ref.LeaseID)
		return nil, sandbox.SecretLeaseRef{}, err
	}
	return exchanged, ref, nil
}
