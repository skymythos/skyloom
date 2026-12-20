package workspaceagent

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

// LarkCLIResolver 只签发当前 Turn 可用的官方 CLI 代理租约。
type LarkCLIResolver interface {
	OpenLarkCLI(context.Context, iam.Principal, Turn, func(context.Context) error) ([]agentbotv1.LarkCLIConnection, func(), error)
}

// TrustedLarkAudience 只在群上下文的冻结指令与入口证明一致时返回群 ID。
// 共享群轮次缺少证明时 ok=false，调用方不得退化为私人内容工具。
func TrustedLarkAudience(ctx context.Context, principal iam.Principal, turn Turn) (groupID, providerID, tenantID string, shared, ok bool) {
	shared = turn.PersonalMemorySnapshotID == SharedContextSnapshotID || hasGroupInstruction(turn.Instructions)
	groupID, _, proof := SharedGroupAudience(ctx)
	if !shared {
		return "", "", "", false, !proof
	}
	if !proof || !matchesSharedGroupContext(ctx, turn.Instructions) || validSharedGroupScope(ctx, principal, turn.WorkspaceID, turn.ConversationID) != nil {
		return "", "", "", true, false
	}
	group, _ := sharedGroupContext(ctx)
	providerID, tenantID, ok = larkGroupNamespace(group.Snapshot.Messages)
	return groupID, providerID, tenantID, true, ok && groupID != ""
}

func larkGroupNamespace(messages []gc.Event) (providerID, tenantID string, ok bool) {
	for _, message := range messages {
		if message.ExternalAuthor == nil {
			continue
		}
		author := message.ExternalAuthor
		if !larkProvider(author.Provider) || author.TenantID == "" || tenantID != "" && tenantID != author.TenantID || providerID != "" && providerID != author.Provider {
			return "", "", false
		}
		tenantID = author.TenantID
		providerID = author.Provider
	}
	return providerID, tenantID, providerID != "" && tenantID != ""
}

func larkProvider(provider string) bool { return provider == "lark" || provider == "feishu" }
