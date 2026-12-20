package autopilotim

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// GroupInboundPolicyDecision 描述治理服务对某条群消息的评估结果。
type GroupInboundPolicyDecision struct {
	GroupID             string
	Accept              bool
	ReplyMode           string
	ContextMode         string
	AccessMode          string
	CostAttribution     string
	IsPlatformSharedBot bool
}

type GroupCollaborationHooks struct {
	ObserveGroupInbound     func(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent) error
	ClaimGroupMention       func(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent)
	EvaluateGroupInbound    func(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent, hasMatchedRoute bool) (GroupInboundPolicyDecision, bool)
	CheckGroupQuota         func(ctx context.Context, conn autopilot.IMConnection, groupID, actorID string, hasLinkedPrincipal bool) (bool, string)
	WrapGroupSessionContext func(ctx context.Context, conn autopilot.IMConnection, externalChatID, actorID string) context.Context
	EnrichGroupPrompt       func(ctx context.Context, conn autopilot.IMConnection, externalChatID, sessionID, text string) string
	RecordGroupReply        func(ctx context.Context, conn autopilot.IMConnection, externalChatID, externalMessageID, text string)
	SettleGroupTurn         func(ctx context.Context, conn autopilot.IMConnection, groupID, sessionID, managedRunID string, turnSeq int, actorID string, deltaUsage managed.ModelUsage, attribution *autopilot.GroupCredentialAttribution)
	HandleProposalCard      func(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.RoleCardActionEvent) error
	OnGroupLifecycle        func(ctx context.Context, conn autopilot.IMConnection, ev imgateway.GroupLifecycleEvent) error
	OnMessageLifecycle      func(ctx context.Context, conn autopilot.IMConnection, ev imgateway.MessageLifecycleEvent) error
}

func (b *Bridge) setHooks(hooks GroupCollaborationHooks) {
	if b == nil {
		return
	}
	b.hooksMu.Lock()
	b.hooks = hooks
	b.hooksMu.Unlock()
}

func (b *Bridge) currentHooks() GroupCollaborationHooks {
	if b == nil {
		return GroupCollaborationHooks{}
	}
	b.hooksMu.RLock()
	defer b.hooksMu.RUnlock()
	return b.hooks
}

func (b *Bridge) getProposalCardHandler() func(context.Context, autopilot.IMConnection, imgateway.ReplySender, imgateway.RoleCardActionEvent) error {
	return b.currentHooks().HandleProposalCard
}

func (b *Bridge) recordSentGroupReply(ctx context.Context, conn autopilot.IMConnection, chatType imgateway.ChatType, chatID, sessionID, sentMsgID, text string) {
	if chatType != imgateway.ChatTypeGroup || strings.TrimSpace(chatID) == "" || strings.TrimSpace(sentMsgID) == "" {
		return
	}
	if strings.TrimSpace(sessionID) != "" {
		if err := b.service.Store.SaveIMRoute(ctx, autopilot.IMRoute{
			ConnectionID: conn.ID,
			ChatID:       chatID,
			ThreadKey:    sentMsgID,
			WorkspaceID:  conn.WorkspaceID,
			AgentID:      conn.AgentID,
			SessionID:    sessionID,
			UpdatedAt:    b.now(),
		}); err != nil {
			b.logger.Warn("save sent group reply IM route failed", "connection_id", conn.ID, "error", err)
		}
	}
	if fn := b.currentHooks().RecordGroupReply; fn != nil {
		fn(ctx, conn, chatID, sentMsgID, text)
	}
}

func (b *Bridge) lookupInboundRoute(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent) (autopilot.IMRoute, bool) {
	if b == nil || b.service == nil || b.service.Store == nil || strings.TrimSpace(ev.ExternalChatID) == "" {
		return autopilot.IMRoute{}, false
	}
	for _, key := range candidateRouteKeys(ev) {
		route, err := b.service.Store.GetIMRoute(ctx, conn.ID, ev.ExternalChatID, key)
		if err == nil {
			return route, true
		}
	}
	return autopilot.IMRoute{}, false
}

func candidateRouteKeys(ev imgateway.InboundEvent) []string {
	var keys []string
	addKey := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" || slices.Contains(keys, k) {
			return
		}
		keys = append(keys, k)
	}
	if ev.ReplyInThread {
		addKey(ev.ExternalThreadID)
	}
	addKey(ev.RootMessageID)
	addKey(ev.ParentMessageID)
	if ev.ChatType == imgateway.ChatTypeGroup {
		addKey(ev.ExternalMessageID)
		return keys
	}
	if !ev.ReplyInThread {
		keys = append(keys, "")
	}
	return keys
}

func resolveEffectiveThreadKey(ev imgateway.InboundEvent, matchedRoute autopilot.IMRoute, hasMatchedRoute bool) string {
	if hasMatchedRoute {
		return matchedRoute.ThreadKey
	}
	if k := resolveThreadKey(ev); k != "" {
		return k
	}
	if ev.ChatType == imgateway.ChatTypeGroup {
		if root := strings.TrimSpace(ev.RootMessageID); root != "" {
			return root
		}
		if parent := strings.TrimSpace(ev.ParentMessageID); parent != "" {
			return parent
		}
		return strings.TrimSpace(ev.ExternalMessageID)
	}
	return ""
}

func cleanInboundTextForConn(conn autopilot.IMConnection, ev imgateway.InboundEvent) string {
	text := ev.Text
	selfBotID := strings.TrimSpace(conn.ExternalBotID)
	if selfBotID == "" {
		selfBotID = strings.TrimSpace(ev.ReceiverExternalBotID)
	}
	for _, m := range ev.Mentions {
		key := strings.TrimSpace(m.Key)
		if key == "" {
			continue
		}
		isSelf := m.IsBot || (selfBotID != "" && strings.TrimSpace(m.ExternalID) == selfBotID)
		if isSelf {
			text = replaceMentionToken(text, key, " ")
			continue
		}
		if name := strings.TrimSpace(m.Name); name != "" {
			text = replaceMentionToken(text, key, "@"+name)
		} else {
			text = replaceMentionToken(text, key, " ")
		}
	}
	return strings.TrimSpace(text)
}

func replaceMentionToken(text, key, replacement string) string {
	if key == "" {
		return text
	}
	var out strings.Builder
	for {
		idx := strings.Index(text, key)
		if idx < 0 {
			out.WriteString(text)
			return out.String()
		}
		end := idx + len(key)
		if end < len(text) && text[end] >= '0' && text[end] <= '9' {
			out.WriteString(text[:end])
		} else {
			out.WriteString(text[:idx])
			out.WriteString(replacement)
		}
		text = text[end:]
	}
}

func appendAttachmentSummary(text string, ev imgateway.InboundEvent) string {
	if len(ev.Attachments) == 0 {
		return text
	}
	names := make([]string, 0, len(ev.Attachments))
	for _, a := range ev.Attachments {
		label := strings.TrimSpace(a.Name)
		if label == "" {
			label = a.Kind
		}
		names = append(names, fmt.Sprintf("%s(id=%s,kind=%s)", label, a.ID, a.Kind))
	}
	summary := "[附件: " + strings.Join(names, ", ") + "]"
	if strings.TrimSpace(text) == "" {
		return summary
	}
	return text + "\n" + summary
}

func resolveThreadKey(ev imgateway.InboundEvent) string {
	if ev.ReplyInThread && strings.TrimSpace(ev.ExternalThreadID) != "" {
		return strings.TrimSpace(ev.ExternalThreadID)
	}
	return ""
}

func isResetCommand(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	return lower == "/new" || lower == "/reset"
}

func parseApprovalCommand(text string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "同意", "批准", "确认", "approve", "yes", "y":
		return true, true
	case "拒绝", "取消", "不同意", "deny", "reject", "no", "n":
		return false, true
	default:
		return false, false
	}
}

func imActorID(provider, senderExternalID string) string {
	sender := strings.TrimSpace(senderExternalID)
	if sender == "" {
		sender = "anonymous"
	}
	return "im:" + provider + ":" + sender
}

func newRuntimeToken(prefix string) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return prefix + "_fallback"
	}
	return prefix + "_" + hex.EncodeToString(raw[:])
}
