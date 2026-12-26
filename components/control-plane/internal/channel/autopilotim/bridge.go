// Package autopilotim 运行托管 Agent（Managed Agent）的企业 IM 机器人渠道连接与消息桥接。
package autopilotim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const (
	defaultTurnTimeout       = 15 * time.Minute
	defaultReplyPollInterval = 250 * time.Millisecond
)

type noopReplyDeliveryStore struct{}

func (noopReplyDeliveryStore) SaveReplyDelivery(context.Context, imgateway.Reply, json.RawMessage) error {
	return nil
}

// Bridge 负责将已验真的 IM 入站消息路由到 Managed Agent Session 并异步回传回复。
type Bridge struct {
	service              *autopilot.Service
	identityResolver     ExternalIdentityResolver
	authNotifier         AuthLinkNotifier
	attachmentDownloader AttachmentDownloader
	cards                *cardStore
	turnTimeout          time.Duration
	turnTimeoutProvider  TurnTimeoutProvider
	pollInterval         time.Duration
	logger               *slog.Logger
	now                  func() time.Time

	hooksMu sync.RWMutex
	hooks   GroupCollaborationHooks

	closeOnce sync.Once
	done      chan struct{}
	wg        sync.WaitGroup
}

func newBridge(service *autopilot.Service, identityResolver ExternalIdentityResolver, authNotifier AuthLinkNotifier, turnTimeout time.Duration, turnTimeoutProvider TurnTimeoutProvider, pollInterval time.Duration, logger *slog.Logger, now func() time.Time) *Bridge {
	if turnTimeout <= 0 {
		turnTimeout = defaultTurnTimeout
	}
	if pollInterval <= 0 {
		pollInterval = defaultReplyPollInterval
	}
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Bridge{
		service:             service,
		identityResolver:    identityResolver,
		authNotifier:        authNotifier,
		cards:               newCardStore(),
		turnTimeout:         turnTimeout,
		turnTimeoutProvider: turnTimeoutProvider,
		pollInterval:        pollInterval,
		logger:              logger,
		now:                 now,
		done:                make(chan struct{}),
	}
}

func (b *Bridge) deliveryStore() imgateway.ReplyDeliveryStore {
	if b == nil || b.cards == nil {
		return noopReplyDeliveryStore{}
	}
	return b.cards
}

func (b *Bridge) effectiveTurnTimeout(ctx context.Context) time.Duration {
	if b.turnTimeoutProvider != nil {
		if d, err := b.turnTimeoutProvider.EffectiveTurnTimeout(ctx); err == nil && d > 0 {
			return d
		}
	}
	return b.turnTimeout
}

// Close 取消所有等待中的回复协程并等待退出。
func (b *Bridge) Close() {
	b.closeOnce.Do(func() { close(b.done) })
	b.wg.Wait()
}

// HandleInbound 处理一条来自 imgateway 适配器的角色模式入站事件。
func (b *Bridge) HandleInbound(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent) error {
	matchedRoute, hasMatchedRoute := b.lookupInboundRoute(ctx, conn, ev)
	policy := b.evaluateInboundPolicy(ctx, conn, ev, hasMatchedRoute)
	if !b.acceptInboundWithPolicy(conn, ev, hasMatchedRoute, policy) {
		return nil
	}
	fresh, err := b.dedupInbound(ctx, conn.ID, ev.EventID)
	if err != nil || !fresh {
		return err
	}
	if ev.ChatType == imgateway.ChatTypeGroup && ev.MentionedBot {
		if claimFn := b.currentHooks().ClaimGroupMention; claimFn != nil {
			claimFn(ctx, conn, ev)
		}
	}
	rawText, unsupportedMedia := b.inspectInboundPrompt(conn, ev)
	if rawText == "" && len(ev.Attachments) == 0 && len(unsupportedMedia) == 0 {
		return b.sendTextReply(ctx, conn, sender, ev, "请直接发送你的问题，或输入 /new 开启新会话。")
	}
	if policy.ContextMode == "none" {
		hasMatchedRoute = false
		matchedRoute = autopilot.IMRoute{}
	}
	threadKey := resolveEffectiveThreadKey(ev, matchedRoute, hasMatchedRoute)
	if isResetCommand(rawText) && len(ev.Attachments) == 0 {
		_ = b.service.Store.DeleteIMRoute(ctx, conn.ID, ev.ExternalChatID, threadKey)
		return b.sendTextReply(ctx, conn, sender, ev, "已开启新会话，请直接发送你的问题。")
	}
	return b.dispatchToSession(ctx, conn, sender, ev, threadKey, matchedRoute, hasMatchedRoute, rawText, unsupportedMedia, policy)
}

func (b *Bridge) dedupInbound(ctx context.Context, connectionID, eventID string) (bool, error) {
	key := strings.TrimSpace(eventID)
	if key == "" {
		return true, nil
	}
	return b.service.Store.RecordIMInboundEvent(ctx, connectionID, key, b.now())
}

func (b *Bridge) dispatchToSession(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, threadKey string, matchedRoute autopilot.IMRoute, hasMatchedRoute bool, rawText string, unsupported []string, policy GroupInboundPolicyDecision) error {
	agent, err := b.service.Store.GetAgent(ctx, conn.WorkspaceID, conn.AgentID)
	if err != nil || agent.PublishedVersion == nil {
		return b.sendTextReply(ctx, conn, sender, ev, "当前托管 Agent 尚未发布，请先在控制台发布后再通过 IM 对话。")
	}
	authCtx, actor, hasLinked, handled, rErr := b.resolveInboundPrincipal(ctx, conn, sender, ev, policy)
	if handled || rErr != nil {
		return rErr
	}
	var quotaMsg string
	if ev.ChatType == imgateway.ChatTypeGroup {
		authCtx, quotaMsg = b.prepareGroupDispatchContext(authCtx, conn, ev, policy, actor, hasLinked)
		if quotaMsg != "" {
			return b.sendTextReply(ctx, conn, sender, ev, quotaMsg)
		}
	}
	if hasMatchedRoute {
		if handled, hErr := b.continueExistingSession(authCtx, conn, agent, sender, ev, matchedRoute, actor, rawText, unsupported, policy); handled || hErr != nil {
			return hErr
		}
	}
	att := b.prepareTurnAttachments(authCtx, conn, ev, rawText, unsupported)
	enriched := b.enrichGroupTurnText(authCtx, conn, ev, "", att.promptText, policy)
	return b.startNewSession(authCtx, conn, agent, sender, ev, threadKey, actor, enriched, att.attachments, policy)
}

func (b *Bridge) prepareGroupDispatchContext(authCtx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent, policy GroupInboundPolicyDecision, actor string, hasLinked bool) (context.Context, string) {
	if checkFn := b.currentHooks().CheckGroupQuota; checkFn != nil && policy.GroupID != "" {
		if allowed, msg := checkFn(authCtx, conn, policy.GroupID, actor, hasLinked); !allowed {
			return authCtx, msg
		}
	}
	if wrap := b.currentHooks().WrapGroupSessionContext; wrap != nil {
		authCtx = wrap(authCtx, conn, ev.ExternalChatID, actor)
	}
	return applyPolicyToGroupContext(authCtx, conn.WorkspaceID, conn, ev, policy, actor, hasLinked), ""
}

func (b *Bridge) enrichGroupTurnText(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent, sessionID, text string, policy GroupInboundPolicyDecision) string {
	if ev.ChatType != imgateway.ChatTypeGroup {
		return text
	}
	if policy.ContextMode == "none" || policy.ContextMode == "current_thread" {
		return text
	}
	if fn := b.currentHooks().EnrichGroupPrompt; fn != nil {
		if out := strings.TrimSpace(fn(ctx, conn, ev.ExternalChatID, sessionID, text)); out != "" {
			return out
		}
	}
	return text
}

func (b *Bridge) continueExistingSession(ctx context.Context, conn autopilot.IMConnection, agent autopilot.ManagedAgent, sender imgateway.ReplySender, ev imgateway.InboundEvent, route autopilot.IMRoute, actor, rawText string, unsupported []string, policy GroupInboundPolicyDecision) (bool, error) {
	sess, ok := b.loadRouteSession(ctx, conn.WorkspaceID, route.SessionID)
	if !ok {
		return false, nil
	}
	if policy.CostAttribution == "prefer_member" && sess.CreatedBy != "" && sess.CreatedBy != actor {
		return false, nil
	}
	switch sess.Status {
	case "waiting_approval":
		return true, b.handleApprovalReply(ctx, conn, agent, sender, ev, sess, actor, b.enrichGroupTurnText(ctx, conn, ev, route.SessionID, rawText, policy))
	case "idle_warm", "idle_cold":
		if b.shouldSwitchSessionVersion(conn, agent, sess, "inbound") {
			return false, nil
		}
		att := b.prepareTurnAttachments(ctx, conn, ev, rawText, unsupported)
		return b.appendExistingTurn(ctx, conn, agent, sender, ev, sess, actor, b.enrichGroupTurnText(ctx, conn, ev, route.SessionID, att.promptText, policy), att.attachments)
	case "queued", "running":
		return true, b.sendTextReply(ctx, conn, sender, ev, "正在处理上一轮请求，请稍候片刻后再发送新消息。")
	default:
		return false, nil
	}
}

func (b *Bridge) loadRouteSession(ctx context.Context, workspaceID, sessionID string) (autopilot.Session, bool) {
	sess, _, err := b.service.GetSession(ctx, workspaceID, sessionID)
	if err != nil {
		return autopilot.Session{}, false
	}
	return sess, true
}

func (b *Bridge) appendExistingTurn(ctx context.Context, conn autopilot.IMConnection, agent autopilot.ManagedAgent, sender imgateway.ReplySender, ev imgateway.InboundEvent, sess autopilot.Session, actor, text string, attachments []autopilot.SessionInputAttachment) (bool, error) {
	baseTurn, baseRev := sess.TurnCount, sess.WaitRevision
	baseCursorSeq, baseUsage, baseActiveMs := b.currentRunCursorAndUsage(ctx, conn.WorkspaceID, sess.ManagedRunID)
	updated, err := b.service.PostSessionEvent(ctx, conn.WorkspaceID, sess.ID, actor, autopilot.PostEventInput{Type: "user.message", Text: text, Attachments: attachments})
	if err == nil {
		if isLarkFamily(conn.Provider) {
			b.spawnLarkCardWatcher(ctx, conn, sender, ev, agent, updated, text, baseTurn, baseRev, baseCursorSeq, baseUsage, baseActiveMs)
		} else {
			b.spawnReplyWatcher(ctx, conn, sender, ev, updated, baseTurn, baseRev, baseUsage)
		}
		return true, nil
	}
	if errors.Is(err, autopilot.ErrConflict) {
		return true, b.sendTextReply(ctx, conn, sender, ev, "上一轮请求仍在处理中，请稍后再试。")
	}
	if handled, accessErr := b.handleSessionAccessError(ctx, conn, sender, ev, err); handled {
		return true, accessErr
	}
	return false, nil
}

func (b *Bridge) handleApprovalReply(ctx context.Context, conn autopilot.IMConnection, agent autopilot.ManagedAgent, sender imgateway.ReplySender, ev imgateway.InboundEvent, sess autopilot.Session, actor, text string) error {
	if sess.PendingApproval == nil {
		return b.sendTextReply(ctx, conn, sender, ev, "当前暂无待审批的工具调用，请发送新问题。")
	}
	approved, ok := parseApprovalCommand(text)
	if !ok {
		return b.sendTextReply(ctx, conn, sender, ev, formatApprovalPrompt(sess.PendingApproval))
	}
	baseTurn, baseRev := sess.TurnCount, sess.WaitRevision
	baseCursorSeq, baseUsage, baseActiveMs := b.currentRunCursorAndUsage(ctx, conn.WorkspaceID, sess.ManagedRunID)
	existingCard := b.cards.findPendingApproval(conn.ID, sess.ID, sess.PendingApproval.ApprovalID)
	if !b.checkTextApprovalAuthority(ctx, conn, sess, existingCard, ev, actor) {
		return b.sendTextReply(ctx, conn, sender, ev, "仅发起该轮请求的用户本人可审批此操作。")
	}
	updated, err := b.service.PostSessionEvent(ctx, conn.WorkspaceID, sess.ID, actor, autopilot.PostEventInput{
		Type:                 "tool.approval",
		ApprovalID:           sess.PendingApproval.ApprovalID,
		ExpectedWaitRevision: sess.WaitRevision,
		Approved:             &approved,
		Reason:               text,
	})
	if handled, accessErr := b.handleSessionAccessError(ctx, conn, sender, ev, err); handled {
		return accessErr
	}
	if err != nil {
		return b.sendTextReply(ctx, conn, sender, ev, "审批状态已变更，请稍后重试。")
	}
	if isLarkFamily(conn.Provider) {
		if existingCard != nil {
			b.resumeLarkCardWatcher(ctx, conn, sender, ev, existingCard, updated, baseTurn, baseRev, baseCursorSeq)
		} else {
			b.spawnLarkCardWatcher(ctx, conn, sender, ev, agent, updated, "", baseTurn, baseRev, baseCursorSeq, baseUsage, baseActiveMs)
		}
		return nil
	}
	b.spawnReplyWatcher(ctx, conn, sender, ev, updated, baseTurn, baseRev, baseUsage)
	return nil
}

func (b *Bridge) startNewSession(ctx context.Context, conn autopilot.IMConnection, agent autopilot.ManagedAgent, sender imgateway.ReplySender, ev imgateway.InboundEvent, threadKey, actor, text string, attachments []autopilot.SessionInputAttachment, policy GroupInboundPolicyDecision) error {
	requestedVersion := requestedIMAgentVersion(agent)
	scopeKey := fmt.Sprintf("im:%s:%s:%s", conn.Provider, ev.ExternalChatID, threadKey)
	isGroup := ev.ChatType == imgateway.ChatTypeGroup
	callerID := strings.TrimSpace(actor)
	if callerID == "" {
		callerID = strings.TrimSpace(ev.SenderExternalID)
	}
	audienceID := callerID
	if isGroup {
		audienceID = strings.TrimSpace(ev.ExternalChatID)
	}
	sess, err := b.service.CreateSession(ctx, conn.WorkspaceID, conn.AgentID, actor, autopilot.CreateSessionInput{
		AgentVersion: requestedVersion, Channel: conn.Provider, CallerID: callerID,
		ScopeKey: scopeKey, AudienceID: audienceID, IsMultiUser: isGroup,
		InitialMessage: text, Attachments: attachments,
	})
	if err != nil {
		if handled, accessErr := b.handleSessionAccessError(ctx, conn, sender, ev, err); handled {
			return accessErr
		}
		b.logger.Warn("autopilot IM create session failed", "connection_id", conn.ID, "agent_id", conn.AgentID, "error", err)
		return b.sendTextReply(ctx, conn, sender, ev, "当前无法启动托管会话，请稍后再试。")
	}
	if policy.ContextMode != "none" {
		_ = b.service.Store.SaveIMRoute(ctx, autopilot.IMRoute{
			ConnectionID: conn.ID,
			ChatID:       ev.ExternalChatID,
			ThreadKey:    threadKey,
			WorkspaceID:  conn.WorkspaceID,
			AgentID:      conn.AgentID,
			SessionID:    sess.ID,
			UpdatedAt:    b.now(),
		})
	}
	if isLarkFamily(conn.Provider) {
		b.spawnLarkCardWatcher(ctx, conn, sender, ev, agent, sess, text, 0, 0, 0, managed.ModelUsage{}, 0)
	} else {
		b.spawnReplyWatcher(ctx, conn, sender, ev, sess, 0, 0, managed.ModelUsage{})
	}
	return nil
}

func (b *Bridge) spawnReplyWatcher(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, sess autopilot.Session, baseTurn int, baseRev uint64, baseUsage managed.ModelUsage) {
	watchBase := context.WithoutCancel(ctx)
	timeout := b.effectiveTurnTimeout(watchBase)
	groupID, attribution := b.extractGroupMeta(ctx, GroupInboundPolicyDecision{})
	actorID := firstNonEmpty(sess.CreatedBy, ev.SenderExternalID)
	b.wg.Go(func() {
		watchCtx, cancel := context.WithTimeout(watchBase, timeout)
		defer cancel()
		replyText, ok := b.waitForTurnOutcome(watchCtx, sess, baseTurn, baseRev)
		if !ok {
			return
		}
		_, curUsage, _ := b.currentRunCursorAndUsage(watchCtx, conn.WorkspaceID, sess.ManagedRunID)
		b.settleGroupTurnIfNeeded(watchCtx, conn, ev.ChatType, groupID, sess.ID, sess.ManagedRunID, baseTurn+1, actorID, curUsage, baseUsage, attribution)
		if err := b.sendTextReply(watchCtx, conn, sender, ev, replyText); err != nil {
			b.logger.Warn("autopilot IM send reply failed", "connection_id", conn.ID, "session_id", sess.ID, "error", err)
		}
	})
}

func (b *Bridge) waitForTurnOutcome(ctx context.Context, sess autopilot.Session, baseTurn int, baseRev uint64) (string, bool) {
	liveEvents, cancelSub := b.subscribeLiveEvents(ctx, sess)
	defer cancelSub()
	ticker := time.NewTicker(b.pollInterval)
	defer ticker.Stop()
	for {
		if text, done := b.checkRunOutcome(ctx, sess, baseTurn, baseRev); done {
			return text, true
		}
		select {
		case <-b.done:
			return "", false
		case <-ctx.Done():
			return "", false
		case _, open := <-liveEvents:
			if !open {
				liveEvents = nil
			}
		case <-ticker.C:
		}
	}
}

func (b *Bridge) subscribeLiveEvents(ctx context.Context, sess autopilot.Session) (<-chan managed.LiveEvent, func()) {
	sub, err := b.service.SubscribeSession(ctx, sess.WorkspaceID, sess.ID, 0)
	if err != nil {
		return nil, func() {}
	}
	return sub.Events, sub.Cancel
}

func (b *Bridge) checkRunOutcome(ctx context.Context, sess autopilot.Session, baseTurn int, baseRev uint64) (string, bool) {
	if b.service == nil || b.service.Orch == nil {
		return "", false
	}
	rec, err := b.service.Orch.GetRun(ctx, sess.WorkspaceID, sess.ManagedRunID)
	if err != nil {
		return "", false
	}
	if rec.State == managed.StateWaiting {
		return evalWaitingRun(rec, baseTurn, baseRev)
	}
	if rec.State.Terminal() {
		return evalTerminalRun(rec), true
	}
	return "", false
}

func evalWaitingRun(rec managed.RunRecord, baseTurn int, baseRev uint64) (string, bool) {
	if rec.WaitKind == managed.WaitKindApproval && rec.PendingApproval != nil && rec.WaitRevision > baseRev {
		return formatApprovalPrompt(rec.PendingApproval), true
	}
	isIdle := rec.WaitKind == managed.WaitKindIdleWarm || rec.WaitKind == managed.WaitKindIdleCold
	if isIdle && (rec.Result.TurnCount > baseTurn || rec.WaitRevision > baseRev) {
		return extractAgentOutput(rec), true
	}
	return "", false
}

func evalTerminalRun(rec managed.RunRecord) string {
	if rec.State == managed.StateCompleted {
		return extractAgentOutput(rec)
	}
	if rec.State == managed.StateCanceled {
		return "当前会话已终止。发送新消息可开启新会话。"
	}
	if reason := classifyManagedFailureMessage(rec.ErrorMessage); reason != "" {
		return fmt.Sprintf("执行未能完成（%s），请稍后重试或输入 /new 开启新会话。", reason)
	}
	return "执行未能完成，请稍后重试或输入 /new 开启新会话。"
}

func extractAgentOutput(rec managed.RunRecord) string {
	if node, ok := rec.Result.Nodes["agent"]; ok {
		if text := strings.TrimSpace(node.OutputText); text != "" {
			return text
		}
	}
	return "已完成处理。"
}

func formatApprovalPrompt(req *managed.ToolApprovalRequest) string {
	tool := strings.TrimSpace(req.ToolName)
	if tool == "" {
		tool = "敏感工具"
	}
	return fmt.Sprintf("操作需要你的审批：%s。\n请直接回复「同意」继续执行，或回复「拒绝」取消。", tool)
}

func (b *Bridge) sendForbiddenReply(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent) error {
	msg := "当前账号暂无权使用该托管 Agent 或其绑定的能力/工具，请联系工作区管理员确认权限后再试。"
	if !isLarkFamily(conn.Provider) {
		msg = "当前 IM 渠道暂未绑定平台用户身份，无法调用需要个人或工作区身份授权的托管 Agent 或工具；请改用飞书/Lark 渠道或前往 SkyMythos 控制台使用。"
	}
	return b.sendTextReply(ctx, conn, sender, ev, msg)
}

func (b *Bridge) sendTextReply(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, text string) error {
	if sender == nil {
		return nil
	}
	return sender.SendBotReply(ctx, imgateway.Reply{
		PlainText:         true,
		ID:                newRuntimeToken("reply"),
		Provider:          conn.Provider,
		TenantID:          conn.ExternalScope,
		ChatID:            ev.ExternalChatID,
		ChatType:          ev.ChatType,
		ReplyTo:           ev.ExternalMessageID,
		Threaded:          ev.ReplyInThread,
		Text:              text,
		ConnectionID:      conn.ID,
		ManagedAgentID:    conn.AgentID,
		ExternalScope:     conn.ExternalScope,
		ExternalBotID:     conn.ExternalBotID,
		BindingGeneration: 1,
	})
}

func expectedRoleIngress(conn autopilot.IMConnection) imgateway.RoleIngress {
	return imgateway.RoleIngress{
		ConnectionID:      conn.ID,
		ManagedAgentID:    conn.AgentID,
		ExternalScope:     conn.ExternalScope,
		ExternalBotID:     conn.ExternalBotID,
		BindingGeneration: 1,
	}
}
