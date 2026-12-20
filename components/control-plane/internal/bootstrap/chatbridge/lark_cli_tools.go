package chatbridge

import (
	"context"
	"errors"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise/larkcli"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type larkResolver interface {
	Open(context.Context, identity.Principal, larkcli.Scope, func(context.Context) error) ([]agentbotv1.LarkCLIConnection, func(), error)
}

type LarkConversationCLI struct{ resolver larkResolver }

func NewLarkConversationCLI(resolver larkResolver) workspaceagent.LarkCLIResolver {
	if resolver == nil {
		return nil
	}
	return LarkConversationCLI{resolver: resolver}
}

func (t LarkConversationCLI) OpenLarkCLI(ctx context.Context, principal identity.Principal, turn workspaceagent.Turn, authorize func(context.Context) error) ([]agentbotv1.LarkCLIConnection, func(), error) {
	groupID, providerID, tenantID, shared, ok := workspaceagent.TrustedLarkAudience(ctx, principal, turn)
	if !ok {
		return nil, func() {}, nil
	}
	return t.resolver.Open(ctx, principal, larkcli.Scope{WorkspaceID: turn.WorkspaceID, ExecutionID: turn.ID, GroupChatID: groupID, ProviderID: providerID, ExternalTenantID: tenantID, Shared: shared, OnAuthorizationRequired: workspaceagent.LarkAuthorizationReporter(ctx)}, authorize)
}

// LarkWorkspaceAccess 用绑定上保存的 Fusion 用户复核工作区权限。
type LarkWorkspaceAccess struct{ Identity *identity.Service }

func (access LarkWorkspaceAccess) CanAccess(ctx context.Context, userID, workspaceID string) (bool, error) {
	if access.Identity == nil {
		return false, nil
	}
	principal, err := access.Identity.ResolveActivePrincipal(ctx, userID)
	if errors.Is(err, identity.ErrAuthenticationFailed) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return principal.CanAccessWorkspace(workspaceID), nil
}
