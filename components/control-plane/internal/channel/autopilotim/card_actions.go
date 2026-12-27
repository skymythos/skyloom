package autopilotim

import (
	"context"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type cardActionSnapshot struct {
	chatID          string
	chatType        imgateway.ChatType
	threadKey       string
	threaded        bool
	replyToMsgID    string
	extMsgID        string
	originOpenID    string
	originUnionID   string
	originTenantKey string
	sessionID       string
	promptText      string
	approvalID      string
	cardVersion     uint64
}

// HandleRoleCardAction 处理来自飞书/Lark 角色 Bot 卡片的交互回调（审批确认/取消、继续追问、重新回答）。
func (b *Bridge) HandleRoleCardAction(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, event imgateway.RoleCardActionEvent) error {
	if !b.admitRoleCardAction(conn, event) {
		return imgateway.ErrForbidden
	}
	if fresh, err := b.dedupCardAction(ctx, conn.ID, event.EventID); err != nil || !fresh {
		return err
	}
	if isProposalCardAction(event.Action.Action) {
		return b.dispatchProposalCardAction(ctx, conn, sender, event)
	}
	rec := b.cards.getByReplyOrMessage(conn.ID, event.Action.ReplyID, event.ExternalMessageID)
	if rec == nil {
		return imgateway.ErrNotFound
	}
	snap, err := validateCardActionRecord(rec, event)
	if err != nil {
		return err
	}
	authCtx, actor, err := b.resolveCardActionPrincipal(ctx, conn, event, snap.originUnionID, snap.originTenantKey)
	if err != nil {
		return err
	}
	syntheticEv := buildSyntheticCardEvent(conn, snap, event)
	return b.dispatchCardAction(authCtx, conn, sender, rec, snap, syntheticEv, actor, event.Action)
}

func (b *Bridge) admitRoleCardAction(conn autopilot.IMConnection, event imgateway.RoleCardActionEvent) bool {
	if !event.Valid() || event.Role != expectedRoleIngress(conn) {
		return false
	}
	if isLarkFamily(conn.Provider) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(conn.Provider)) {
	case "slack", "dingtalk", "wecom":
		return true
	default:
		return false
	}
}

func isProposalCardAction(action string) bool {
	return action == "group_schedule_confirm" || action == "group_schedule_reject"
}

func (b *Bridge) dispatchProposalCardAction(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, event imgateway.RoleCardActionEvent) error {
	if fn := b.getProposalCardHandler(); fn != nil {
		return fn(ctx, conn, sender, event)
	}
	return imgateway.ErrForbidden
}

func (b *Bridge) dedupCardAction(ctx context.Context, connID, eventID string) (bool, error) {
	id := strings.TrimSpace(eventID)
	if id == "" {
		return true, nil
	}
	return b.dedupInbound(ctx, connID, "card:"+id)
}

func validateCardActionRecord(rec *cardRecord, event imgateway.RoleCardActionEvent) (cardActionSnapshot, error) {
	rec.mu.Lock()
	snap := cardActionSnapshot{
		chatID:          rec.ChatID,
		chatType:        rec.ChatType,
		threadKey:       rec.ThreadKey,
		threaded:        rec.Threaded,
		replyToMsgID:    rec.ReplyToMessageID,
		extMsgID:        rec.ExternalMessageID,
		originOpenID:    rec.OriginOpenID,
		originUnionID:   rec.OriginUnionID,
		originTenantKey: rec.OriginTenantKey,
		sessionID:       rec.SessionID,
		promptText:      rec.PromptText,
		approvalID:      rec.ApprovalID,
		cardVersion:     rec.AssistantVersion,
	}
	rec.mu.Unlock()

	if snap.chatID != event.ExternalChatID || (snap.extMsgID != "" && event.ExternalMessageID != snap.extMsgID) {
		return cardActionSnapshot{}, imgateway.ErrForbidden
	}
	if snap.originOpenID != "" && event.SenderExternalID != snap.originOpenID {
		return cardActionSnapshot{}, &imgateway.ActionRejection{Message: "仅发起该轮对话的用户可操作此卡片，请直接发送消息提问。"}
	}
	if snap.originTenantKey != "" && event.SenderTenantKey != "" && event.SenderTenantKey != snap.originTenantKey {
		return cardActionSnapshot{}, imgateway.ErrForbidden
	}
	return snap, nil
}

func buildSyntheticCardEvent(conn autopilot.IMConnection, snap cardActionSnapshot, event imgateway.RoleCardActionEvent) imgateway.InboundEvent {
	return imgateway.InboundEvent{
		Provider:              conn.Provider,
		TenantID:              conn.ExternalScope,
		ExternalChatID:        snap.chatID,
		EventID:               firstNonEmpty(event.EventID, newRuntimeToken("card")),
		ExternalMessageID:     firstNonEmpty(snap.replyToMsgID, snap.extMsgID),
		ExternalThreadID:      snap.threadKey,
		ReplyInThread:         snap.threaded,
		SenderExternalID:      event.SenderExternalID,
		SenderOpenID:          event.SenderExternalID,
		SenderUnionID:         snap.originUnionID,
		SenderTenantKey:       snap.originTenantKey,
		ChatType:              snap.chatType,
		MentionedBot:          true,
		ConnectionID:          conn.ID,
		ManagedAgentID:        conn.AgentID,
		ExternalScope:         conn.ExternalScope,
		ReceiverExternalBotID: conn.ExternalBotID,
		BindingGeneration:     1,
		SenderKind:            imgateway.SenderKindUser,
	}
}

func (b *Bridge) dispatchCardAction(
	ctx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	rec *cardRecord,
	snap cardActionSnapshot,
	syntheticEv imgateway.InboundEvent,
	actor string,
	action imgateway.CardAction,
) error {
	switch action.Action {
	case "assistant_confirm", "assistant_cancel":
		return b.handleCardApprovalAction(ctx, conn, sender, rec, syntheticEv, actor, snap.sessionID, snap.approvalID, snap.cardVersion, action)
	case "reply_followup":
		text := strings.TrimSpace(action.Answer)
		if text == "" {
			return imgateway.ErrInvalid
		}
		return b.handleCardPromptAction(ctx, conn, sender, syntheticEv, snap.threadKey, snap.sessionID, actor, text)
	case "reply_regenerate":
		text := strings.TrimSpace(snap.promptText)
		if text == "" {
			return imgateway.ErrConflict
		}
		return b.handleCardPromptAction(ctx, conn, sender, syntheticEv, snap.threadKey, snap.sessionID, actor, text)
	default:
		return imgateway.ErrForbidden
	}
}

func (b *Bridge) resolveCardActionPrincipal(ctx context.Context, conn autopilot.IMConnection, event imgateway.RoleCardActionEvent, originUnionID, originTenantKey string) (context.Context, string, error) {
	openID := event.SenderExternalID
	unionID, tenantKey := originUnionID, originTenantKey
	if b.identityResolver == nil {
		return ctx, imActorID(conn.Provider, openID), nil
	}
	if !isLarkFamily(conn.Provider) {
		return b.resolveNonLarkCardActionPrincipal(ctx, conn, event)
	}
	if strings.TrimSpace(unionID) == "" || strings.TrimSpace(tenantKey) == "" {
		return ctx, "", &imgateway.ActionRejection{Message: "无法验证你的平台账号身份，请重新发送消息提问。"}
	}
	p, err := b.identityResolver.ResolvePrincipalByUnionID(ctx, conn.Provider, tenantKey, unionID)
	if err != nil {
		if errors.Is(err, iam.ErrAuthenticationFailed) {
			return ctx, "", &imgateway.ActionRejection{Message: "你尚未完成 SkyMythos 平台账号绑定，请先绑定账号后再试。"}
		}
		b.logger.Warn("autopilot IM card action resolve union_id failed", "connection_id", conn.ID, "error", err)
		return ctx, "", err
	}
	if !p.CanAccessWorkspace(conn.WorkspaceID) {
		return ctx, "", &imgateway.ActionRejection{Message: "你尚未加入该托管 Agent 所属的工作区，请联系工作区管理员处理。"}
	}
	return iam.WithPrincipal(ctx, p), p.SubjectID, nil
}

func (b *Bridge) resolveNonLarkCardActionPrincipal(ctx context.Context, conn autopilot.IMConnection, event imgateway.RoleCardActionEvent) (context.Context, string, error) {
	subjectResolver, ok := b.identityResolver.(SubjectIdentityResolver)
	if !ok {
		return ctx, imActorID(conn.Provider, event.SenderExternalID), nil
	}
	orgTenant, loginEnabled, err := subjectResolver.ResolveOrganizationProviderTenant(ctx, conn.Provider)
	if err != nil {
		return ctx, "", err
	}
	if !loginEnabled {
		return ctx, imActorID(conn.Provider, event.SenderExternalID), nil
	}
	ev := imgateway.InboundEvent{Provider: conn.Provider, TenantID: event.TenantID, SenderTenantKey: event.SenderTenantKey}
	tenantID, mismatch := resolveNonLarkTenant(conn.Provider, orgTenant, ev)
	if mismatch {
		return ctx, "", &imgateway.ActionRejection{Message: "当前企业身份与组织配置不匹配，无法执行此操作。"}
	}
	if tenantID == "" {
		return ctx, imActorID(conn.Provider, event.SenderExternalID), nil
	}
	p, err := subjectResolver.ResolvePrincipalBySubject(ctx, conn.Provider, tenantID, event.SenderExternalID)
	if err != nil {
		if errors.Is(err, iam.ErrExternalIdentityNotBound) || errors.Is(err, iam.ErrAuthenticationFailed) {
			return ctx, "", &imgateway.ActionRejection{Message: "你尚未完成 SkyMythos 平台账号绑定，请先绑定账号后再试。"}
		}
		b.logger.Warn("autopilot IM card action resolve subject failed", "connection_id", conn.ID, "provider", conn.Provider, "error", err)
		return ctx, "", err
	}
	if !p.CanAccessWorkspace(conn.WorkspaceID) {
		return ctx, "", &imgateway.ActionRejection{Message: "你尚未加入该托管 Agent 所属的工作区，请联系工作区管理员处理。"}
	}
	return iam.WithPrincipal(ctx, p), p.SubjectID, nil
}

func (b *Bridge) handleCardApprovalAction(
	ctx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	rec *cardRecord,
	ev imgateway.InboundEvent,
	actor, sessionID, approvalID string,
	cardVersion uint64,
	action imgateway.CardAction,
) error {
	if action.Control == nil || approvalID == "" || action.Control.Value != approvalID || action.Control.Revision != cardVersion {
		return imgateway.ErrConflict
	}
	sess, ok := b.loadWaitingApprovalSession(ctx, conn.WorkspaceID, sessionID, approvalID)
	if !ok {
		return imgateway.ErrConflict
	}
	baseTurn, baseRev := sess.TurnCount, sess.WaitRevision
	baseCursorSeq, _, _ := b.currentRunCursorAndUsage(ctx, conn.WorkspaceID, sess.ManagedRunID)
	approved := action.Action == "assistant_confirm"
	updated, err := b.service.PostSessionEvent(ctx, conn.WorkspaceID, sess.ID, actor, autopilot.PostEventInput{
		Type:                 "tool.approval",
		ApprovalID:           approvalID,
		ExpectedWaitRevision: sess.WaitRevision,
		Approved:             &approved,
		Reason:               action.Action,
	})
	if err != nil {
		return b.mapCardApprovalError(ctx, conn, sender, ev, err)
	}
	b.resumeLarkCardWatcher(ctx, conn, sender, ev, rec, updated, baseTurn, baseRev, baseCursorSeq)
	return nil
}

func (b *Bridge) loadWaitingApprovalSession(ctx context.Context, workspaceID, sessionID, approvalID string) (autopilot.Session, bool) {
	sess, ok := b.loadRouteSession(ctx, workspaceID, sessionID)
	if !ok || sess.Status != "waiting_approval" || sess.PendingApproval == nil || sess.PendingApproval.ApprovalID != approvalID {
		return autopilot.Session{}, false
	}
	return sess, true
}

func (b *Bridge) mapCardApprovalError(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, err error) error {
	if mcpAuthErr, ok := errors.AsType[*autopilot.MCPAuthorizationRequiredError](err); ok {
		if notifyErr := b.notifyMCPAuthLink(ctx, conn, sender, ev, mcpAuthErr); notifyErr != nil {
			b.logger.Warn("autopilot IM card approval mcp auth notify failed", "connection_id", conn.ID, "error", notifyErr)
		}
		return &imgateway.ActionRejection{Message: "调用该工具前需要完成个人凭据授权，已为你发送授权链接。"}
	}
	if errors.Is(err, autopilot.ErrOBOAccountLinkRequired) {
		if notifyErr := b.notifyOBOAccountAndAuthGuide(ctx, conn, sender, ev); notifyErr != nil {
			b.logger.Warn("autopilot IM card approval obo guide notify failed", "connection_id", conn.ID, "error", notifyErr)
		}
		return &imgateway.ActionRejection{Message: "该智能体绑定的工具需要先绑定平台账号并完成个人授权，已为你发送引导链接。"}
	}
	if errors.Is(err, autopilot.ErrForbidden) {
		return &imgateway.ActionRejection{Message: "当前账号无权审批该工具调用。"}
	}
	return imgateway.ErrConflict
}

func (b *Bridge) handleCardPromptAction(
	ctx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	threadKey, sessionID, actor, text string,
) error {
	agent, err := b.service.Store.GetAgent(ctx, conn.WorkspaceID, conn.AgentID)
	if err != nil || agent.PublishedVersion == nil {
		return &imgateway.ActionRejection{Message: "当前托管 Agent 尚未发布，请先在控制台发布后再试。"}
	}
	policy := b.evaluateInboundPolicy(ctx, conn, ev, true)
	if sess, ok := b.loadRouteSession(ctx, conn.WorkspaceID, sessionID); ok {
		enriched := b.enrichGroupTurnText(ctx, conn, ev, sess.ID, text, policy)
		if handled, hErr := b.tryAppendCardPromptTurn(ctx, conn, agent, sender, ev, sess, actor, enriched); handled {
			return hErr
		}
	}
	if route, rErr := b.service.Store.GetIMRoute(ctx, conn.ID, ev.ExternalChatID, threadKey); rErr == nil && route.SessionID != sessionID {
		if sess, ok := b.loadRouteSession(ctx, conn.WorkspaceID, route.SessionID); ok {
			enriched := b.enrichGroupTurnText(ctx, conn, ev, sess.ID, text, policy)
			if handled, hErr := b.tryAppendCardPromptTurn(ctx, conn, agent, sender, ev, sess, actor, enriched); handled {
				return hErr
			}
		}
	}
	enriched := b.enrichGroupTurnText(ctx, conn, ev, "", text, policy)
	return b.startNewSessionForCardAction(ctx, conn, agent, sender, ev, threadKey, actor, enriched)
}

func (b *Bridge) tryAppendCardPromptTurn(
	ctx context.Context,
	conn autopilot.IMConnection,
	agent autopilot.ManagedAgent,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	sess autopilot.Session,
	actor, text string,
) (bool, error) {
	switch sess.Status {
	case "queued", "running":
		return true, &imgateway.ActionRejection{Message: "正在处理上一轮请求，请稍候片刻后再试。"}
	case "waiting_approval":
		return true, &imgateway.ActionRejection{Message: "当前有待审批的工具调用，请先完成审批后再继续。"}
	case "idle_warm", "idle_cold":
		if b.shouldSwitchSessionVersion(conn, agent, sess, "card_prompt") {
			return false, nil
		}
		baseTurn, baseRev := sess.TurnCount, sess.WaitRevision
		baseCursorSeq, baseUsage, baseActiveMs := b.currentRunCursorAndUsage(ctx, conn.WorkspaceID, sess.ManagedRunID)
		updated, postErr := b.service.PostSessionEvent(ctx, conn.WorkspaceID, sess.ID, actor, autopilot.PostEventInput{
			Type: "user.message",
			Text: text,
		})
		if postErr == nil {
			b.spawnLarkCardWatcher(ctx, conn, sender, ev, agent, updated, text, baseTurn, baseRev, baseCursorSeq, baseUsage, baseActiveMs)
			return true, nil
		}
		return true, b.mapPromptActionError(ctx, conn, sender, ev, postErr)
	default:
		return false, nil
	}
}

func (b *Bridge) startNewSessionForCardAction(
	ctx context.Context,
	conn autopilot.IMConnection,
	agent autopilot.ManagedAgent,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	threadKey, actor, text string,
) error {
	requestedVersion := requestedIMAgentVersion(agent)
	scopeKey := "im:" + conn.Provider + ":" + ev.ExternalChatID + ":" + threadKey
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
		AgentVersion:   requestedVersion,
		Channel:        conn.Provider,
		CallerID:       callerID,
		ScopeKey:       scopeKey,
		AudienceID:     audienceID,
		IsMultiUser:    isGroup,
		InitialMessage: text,
	})
	if err != nil {
		return b.mapPromptActionError(ctx, conn, sender, ev, err)
	}
	if routeErr := b.service.Store.SaveIMRoute(ctx, autopilot.IMRoute{
		ConnectionID: conn.ID,
		ChatID:       ev.ExternalChatID,
		ThreadKey:    threadKey,
		WorkspaceID:  conn.WorkspaceID,
		AgentID:      conn.AgentID,
		SessionID:    sess.ID,
		UpdatedAt:    b.now(),
	}); routeErr != nil {
		b.logger.Warn("autopilot IM save route after card action failed", "connection_id", conn.ID, "session_id", sess.ID, "error", routeErr)
	}
	b.spawnLarkCardWatcher(ctx, conn, sender, ev, agent, sess, text, 0, 0, 0, managed.ModelUsage{}, 0)
	return nil
}

func (b *Bridge) mapPromptActionError(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, ev imgateway.InboundEvent, err error) error {
	if errors.Is(err, autopilot.ErrConflict) {
		return &imgateway.ActionRejection{Message: "上一轮请求仍在处理中，请稍后再试。"}
	}
	if mcpAuthErr, ok := errors.AsType[*autopilot.MCPAuthorizationRequiredError](err); ok {
		if notifyErr := b.notifyMCPAuthLink(ctx, conn, sender, ev, mcpAuthErr); notifyErr != nil {
			b.logger.Warn("autopilot IM card prompt mcp auth notify failed", "connection_id", conn.ID, "error", notifyErr)
		}
		return &imgateway.ActionRejection{Message: "调用该工具前需要完成个人凭据授权，已为你发送授权链接。"}
	}
	if errors.Is(err, autopilot.ErrOBOAccountLinkRequired) {
		if notifyErr := b.notifyOBOAccountAndAuthGuide(ctx, conn, sender, ev); notifyErr != nil {
			b.logger.Warn("autopilot IM card prompt obo guide notify failed", "connection_id", conn.ID, "error", notifyErr)
		}
		return &imgateway.ActionRejection{Message: "该智能体绑定的工具需要先绑定平台账号并完成个人授权，已为你发送引导链接。"}
	}
	if errors.Is(err, autopilot.ErrForbidden) {
		return &imgateway.ActionRejection{Message: "当前账号暂无权使用该托管 Agent。"}
	}
	b.logger.Warn("autopilot IM card prompt action failed", "connection_id", conn.ID, "error", err)
	return err
}
