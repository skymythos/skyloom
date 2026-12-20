package workspaceagent

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// MemberMCPUsageAuthorizer 按当前调用用户的权限核验历史 MCP 发布，返回可见的资产名称；不读取凭据。
type MemberMCPUsageAuthorizer interface {
	AuthorizeMemberMCPUsage(context.Context, iam.Principal, string, string, string) (string, error)
}

// SetMemberMCPUsageAuthorizer 配置成员 MCP 使用记录的当前可见性边界。
func (a *Application) SetMemberMCPUsageAuthorizer(authorizer MemberMCPUsageAuthorizer) error {
	if authorizer == nil {
		return ErrInvalid
	}
	a.memberMCPAccess = authorizer
	return nil
}

func (a *Application) projectMemberMCP(ctx context.Context, principal iam.Principal, detail ConversationDetail, event Event, record native.RuntimeUsageEvent, access map[string]string, projection *runtimeMCPProjection) {
	status := nativeMCPStatus(record.Status)
	if a.memberMCPAccess == nil || record.ID == "" || record.Version == "" || record.CallID == "" || status == "" {
		return
	}
	if _, exists := projection.turns[event.TurnID]; !exists {
		return
	}
	key := record.ID + "\x00" + record.Version
	name, checked := access[key]
	if !checked {
		resolved, err := a.memberMCPAccess.AuthorizeMemberMCPUsage(ctx, principal, detail.Conversation.WorkspaceID, record.ID, record.Version)
		if err == nil {
			name = resolved
		}
		access[key] = name
	}
	if name != "" {
		projection.observe(event.TurnID+":member:"+record.CallID, event.TurnID, record.ID, name, record.Version, status)
	}
}
