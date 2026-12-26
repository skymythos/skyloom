package autopilotim

import (
	"context"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (b *Bridge) evaluateInboundPolicy(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent, hasMatchedRoute bool) GroupInboundPolicyDecision {
	if ev.ChatType != imgateway.ChatTypeGroup {
		return GroupInboundPolicyDecision{}
	}
	if fn := b.currentHooks().EvaluateGroupInbound; fn != nil {
		if dec, ok := fn(ctx, conn, ev, hasMatchedRoute); ok {
			return dec
		}
	}
	return GroupInboundPolicyDecision{
		Accept:              ev.MentionedBot || hasMatchedRoute,
		IsPlatformSharedBot: strings.HasPrefix(conn.ID, "platform-group:"),
	}
}

func (b *Bridge) acceptInboundWithPolicy(conn autopilot.IMConnection, ev imgateway.InboundEvent, hasMatchedRoute bool, policy GroupInboundPolicyDecision) bool {
	if ev.SenderKind != imgateway.SenderKindUser {
		return false
	}
	if !policy.IsPlatformSharedBot && ev.RoleIngress() != expectedRoleIngress(conn) {
		return false
	}
	if strings.TrimSpace(ev.ExternalChatID) == "" {
		return false
	}
	if ev.ChatType == imgateway.ChatTypeGroup {
		if b.currentHooks().EvaluateGroupInbound != nil {
			return policy.Accept
		}
		return ev.MentionedBot || hasMatchedRoute
	}
	return true
}

func applyPolicyToGroupContext(ctx context.Context, workspaceID string, conn autopilot.IMConnection, ev imgateway.InboundEvent, policy GroupInboundPolicyDecision, _ string, hasLinked bool) context.Context {
	opt, _ := autopilot.GroupExecutionOptionsFromContext(ctx)
	if opt.GroupID == "" && policy.GroupID != "" {
		opt.GroupID = policy.GroupID
	}
	if opt.TriggerMode == "" {
		opt.TriggerMode = "interactive"
	}
	if policy.CostAttribution != "" {
		opt.CostAttribution = policy.CostAttribution
	}
	populateGroupCallerFields(&opt, conn, ev)
	if policy.AccessMode == "open" {
		if !hasLinked {
			opt.OpenExternalCaller = true
		} else if p, ok := iam.PrincipalFromContext(ctx); ok && !p.CanAccessWorkspace(workspaceID) {
			opt.OpenWorkspaceGuest = true
		}
	}
	if opt.ResolvedAttribution == nil {
		opt.ResolvedAttribution = &autopilot.GroupCredentialAttribution{}
	}
	return autopilot.WithGroupExecutionOptions(ctx, opt)
}

func populateGroupCallerFields(opt *autopilot.GroupExecutionOptions, conn autopilot.IMConnection, ev imgateway.InboundEvent) {
	if opt.ExternalChatID == "" {
		opt.ExternalChatID = strings.TrimSpace(ev.ExternalChatID)
	}
	if opt.ExternalProvider == "" {
		opt.ExternalProvider = strings.ToLower(strings.TrimSpace(conn.Provider))
	}
	if opt.ExternalTenantKey == "" {
		opt.ExternalTenantKey = strings.TrimSpace(ev.SenderTenantKey)
	}
	if opt.ExternalUnionID == "" {
		opt.ExternalUnionID = strings.TrimSpace(ev.SenderUnionID)
	}
	if opt.ExternalOpenID == "" {
		opt.ExternalOpenID = strings.TrimSpace(ev.SenderExternalID)
	}
}

func subtractModelUsage(cur, base managed.ModelUsage) managed.ModelUsage {
	sub := func(a, b uint64) uint64 {
		if a <= b {
			return 0
		}
		return a - b
	}
	return managed.ModelUsage{
		InputTokens:      sub(cur.InputTokens, base.InputTokens),
		OutputTokens:     sub(cur.OutputTokens, base.OutputTokens),
		CacheReadTokens:  sub(cur.CacheReadTokens, base.CacheReadTokens),
		CacheWriteTokens: sub(cur.CacheWriteTokens, base.CacheWriteTokens),
	}
}

func (b *Bridge) settleGroupTurnIfNeeded(
	ctx context.Context,
	conn autopilot.IMConnection,
	chatType imgateway.ChatType,
	groupID, sessionID, managedRunID string,
	turnSeq int,
	actorID string,
	curUsage, baseUsage managed.ModelUsage,
	attribution *autopilot.GroupCredentialAttribution,
) {
	if chatType != imgateway.ChatTypeGroup {
		return
	}
	fn := b.currentHooks().SettleGroupTurn
	if fn == nil {
		return
	}
	delta := subtractModelUsage(curUsage, baseUsage)
	fn(ctx, conn, groupID, sessionID, managedRunID, turnSeq, actorID, delta, attribution)
}

func (b *Bridge) extractGroupMeta(ctx context.Context, policy GroupInboundPolicyDecision) (string, *autopilot.GroupCredentialAttribution) {
	opt, _ := autopilot.GroupExecutionOptionsFromContext(ctx)
	gid := policy.GroupID
	if gid == "" {
		gid = opt.GroupID
	}
	return gid, opt.ResolvedAttribution
}

// DeliveryStore 暴露卡片检查点存储，供平台共享 Bot 投递通道按 reply_ 前缀转发保存。
func (s *Supervisor) DeliveryStore() imgateway.ReplyDeliveryStore {
	if s == nil || s.bridge == nil {
		return noopReplyDeliveryStore{}
	}
	return s.bridge.deliveryStore()
}

// HandlePlatformGroupInbound 由平台级飞书共享 Bot 在按群指派 ManagedAgent 后调用。
func (s *Supervisor) HandlePlatformGroupInbound(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent) error {
	if s == nil || s.bridge == nil {
		return autopilot.ErrUnavailable
	}
	return s.bridge.HandleInbound(ctx, conn, sender, ev)
}

// HandlePlatformCardAction 处理平台共享 Bot 转发的 ManagedAgent 卡片审批/控制动作。
func (s *Supervisor) HandlePlatformCardAction(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.RoleCardActionEvent) error {
	if s == nil || s.bridge == nil {
		return autopilot.ErrUnavailable
	}
	return s.bridge.HandleRoleCardAction(ctx, conn, sender, ev)
}
