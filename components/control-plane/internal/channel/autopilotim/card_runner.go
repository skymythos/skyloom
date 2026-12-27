package autopilotim

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const streamThrottleInterval = 400 * time.Millisecond

func (b *Bridge) spawnLarkCardWatcher(
	ctx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	agent autopilot.ManagedAgent,
	sess autopilot.Session,
	promptText string,
	baseTurn int,
	baseRev uint64,
	baseCursorSeq uint64,
	baseUsage managed.ModelUsage,
	baseActiveMs int64,
) {
	if sender == nil {
		return
	}
	replyID := newRuntimeToken("reply")
	groupID, attribution := b.extractGroupMeta(ctx, GroupInboundPolicyDecision{})
	rec := &cardRecord{
		ReplyID:             replyID,
		ConnectionID:        conn.ID,
		Provider:            conn.Provider,
		ExternalScope:       conn.ExternalScope,
		ExternalBotID:       conn.ExternalBotID,
		WorkspaceID:         conn.WorkspaceID,
		AgentID:             conn.AgentID,
		SessionID:           sess.ID,
		ChatID:              ev.ExternalChatID,
		ChatType:            ev.ChatType,
		ThreadKey:           resolveEffectiveThreadKey(ev, autopilot.IMRoute{}, false),
		ReplyToMessageID:    ev.ExternalMessageID,
		Threaded:            ev.ReplyInThread,
		CallbackRequestID:   strings.TrimSpace(ev.CallbackRequestID),
		PromptText:          promptText,
		OriginOpenID:        strings.TrimSpace(ev.SenderExternalID),
		OriginUnionID:       strings.TrimSpace(ev.SenderUnionID),
		OriginTenantKey:     strings.TrimSpace(ev.SenderTenantKey),
		AgentName:           firstNonEmpty(sess.AgentName, agent.Name),
		Model:               firstNonEmpty(sess.Model, agent.Model),
		TurnID:              replyID,
		GroupID:             groupID,
		ManagedRunID:        sess.ManagedRunID,
		TurnSeq:             baseTurn + 1,
		ActorID:             firstNonEmpty(sess.CreatedBy, ev.SenderExternalID),
		Attribution:         attribution,
		BaseUsage:           baseUsage,
		BaseActiveElapsedMs: baseActiveMs,
		Tracker:             newACPStreamTracker(baseCursorSeq),
		Active:              true,
		UpdatedAt:           b.now(),
	}
	b.cards.put(rec)
	b.runCardWatcher(ctx, conn, sender, ev, rec, sess, baseTurn, baseRev, baseCursorSeq)
}

func (b *Bridge) resumeLarkCardWatcher(
	ctx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	rec *cardRecord,
	sess autopilot.Session,
	baseTurn int,
	baseRev uint64,
	baseCursorSeq uint64,
) {
	if sender == nil || rec == nil {
		return
	}
	rec.clearApproval()
	b.runCardWatcher(ctx, conn, sender, ev, rec, sess, baseTurn, baseRev, baseCursorSeq)
}

func (b *Bridge) runCardWatcher(
	ctx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	rec *cardRecord,
	sess autopilot.Session,
	baseTurn int,
	baseRev uint64,
	baseCursorSeq uint64,
) {
	watchBase := context.WithoutCancel(ctx)
	timeout := b.effectiveTurnTimeout(watchBase)
	b.wg.Go(func() {
		watchCtx, cancel := context.WithTimeout(watchBase, timeout)
		defer cancel()
		rec.beginPhase(b.now())
		if outcome := b.checkRunOutcomeDetailed(watchCtx, sess, baseTurn, baseRev); outcome.kind != runOutcomePending {
			b.deliverOutcomeCard(watchCtx, conn, sender, ev, rec, outcome)
			return
		}
		b.runCardStreamLoop(watchCtx, watchBase, conn, sender, ev, rec, sess, baseTurn, baseRev, baseCursorSeq)
	})
}

type streamLoopState struct {
	lastStreamAt time.Time
	hadRealText  bool
}

func (b *Bridge) runCardStreamLoop(
	watchCtx context.Context,
	watchBase context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	rec *cardRecord,
	sess autopilot.Session,
	baseTurn int,
	baseRev uint64,
	baseCursorSeq uint64,
) {
	liveEvents, cancelSub := b.subscribeLiveEventsFrom(watchCtx, sess, baseCursorSeq)
	defer cancelSub()

	initInsights := rec.Tracker.BuildInsights(rec.Model, rec.activeElapsedMs(b.now(), 0), rec.BaseUsage, rec.BaseUsage, "")
	if err := b.sendCardReply(watchCtx, sender, rec, rec.Tracker.StreamingText(), true, "running", false, nil, initInsights); err != nil {
		b.logger.Warn("autopilot IM send initial card failed", "connection_id", conn.ID, "session_id", sess.ID, "error", err)
	}

	ticker := time.NewTicker(b.pollInterval)
	defer ticker.Stop()
	state := &streamLoopState{lastStreamAt: b.now()}

	for {
		select {
		case <-b.done:
			b.finalizeAbortedCard(watchBase, conn, sender, rec, "连接正在关闭，请稍后重新提问。")
			return
		case <-watchCtx.Done():
			b.finalizeAbortedCard(watchBase, conn, sender, rec, "等待响应超时，请稍后重试或输入 /new 开启新会话。")
			return
		case liveEv, open := <-liveEvents:
			if !open {
				liveEvents = nil
			}
			if b.handleStreamEvent(watchCtx, conn, sender, ev, rec, sess, baseTurn, baseRev, liveEv, open, liveEvents, state) {
				return
			}
		case <-ticker.C:
			if outcome := b.checkRunOutcomeDetailed(watchCtx, sess, baseTurn, baseRev); outcome.kind != runOutcomePending {
				drainLiveEvents(rec.Tracker, liveEvents, b.now())
				b.deliverOutcomeCard(watchCtx, conn, sender, ev, rec, outcome)
				return
			}
		}
	}
}

func (b *Bridge) handleStreamEvent(
	watchCtx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	rec *cardRecord,
	sess autopilot.Session,
	baseTurn int,
	baseRev uint64,
	liveEv managed.LiveEvent,
	open bool,
	liveEvents <-chan managed.LiveEvent,
	state *streamLoopState,
) bool {
	if !open {
		if outcome := b.checkRunOutcomeDetailed(watchCtx, sess, baseTurn, baseRev); outcome.kind != runOutcomePending {
			b.deliverOutcomeCard(watchCtx, conn, sender, ev, rec, outcome)
			return true
		}
		return false
	}
	changed, actChanged, sawTerminal := b.consumeLiveEventBatch(rec.Tracker, liveEv, liveEvents)
	if sawTerminal {
		if outcome := b.checkRunOutcomeDetailed(watchCtx, sess, baseTurn, baseRev); outcome.kind != runOutcomePending {
			b.deliverOutcomeCard(watchCtx, conn, sender, ev, rec, outcome)
			return true
		}
	}
	if changed {
		b.maybeSendStreamFrame(watchCtx, conn, sender, rec, sess.ID, actChanged, state)
	}
	return false
}

func (b *Bridge) maybeSendStreamFrame(
	watchCtx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	rec *cardRecord,
	sessionID string,
	actChanged bool,
	state *streamLoopState,
) {
	streamText := rec.Tracker.StreamingText()
	realText := !isStreamPlaceholder(streamText)
	firstText := realText && !state.hadRealText
	if realText {
		state.hadRealText = true
	}
	now := b.now()
	if !actChanged && !firstText && now.Sub(state.lastStreamAt) < streamThrottleInterval {
		return
	}
	insights := rec.Tracker.BuildInsights(rec.Model, rec.activeElapsedMs(now, 0), rec.BaseUsage, rec.BaseUsage, "")
	if err := b.sendCardReply(watchCtx, sender, rec, streamText, true, "running", false, nil, insights); err != nil {
		b.logger.Warn("autopilot IM stream card update failed", "connection_id", conn.ID, "session_id", sessionID, "error", err)
		return
	}
	state.lastStreamAt = now
}

func (b *Bridge) consumeLiveEventBatch(tracker *acpStreamTracker, first managed.LiveEvent, ch <-chan managed.LiveEvent) (changed, actChanged, sawTerminal bool) {
	now := b.now()
	apply := func(ev managed.LiveEvent) {
		if ev.Kind == "run.terminal" {
			sawTerminal = true
		}
		c, a := tracker.Accept(ev, now)
		changed = changed || c
		actChanged = actChanged || a
	}
	apply(first)
	for range 64 {
		select {
		case next, open := <-ch:
			if !open {
				return changed, actChanged, true
			}
			apply(next)
		default:
			return changed, actChanged, sawTerminal
		}
	}
	return changed, actChanged, sawTerminal
}

func drainLiveEvents(tracker *acpStreamTracker, ch <-chan managed.LiveEvent, now time.Time) {
	if ch == nil {
		return
	}
	for range 128 {
		select {
		case ev, open := <-ch:
			if !open {
				return
			}
			tracker.Accept(ev, now)
		default:
			return
		}
	}
}

func (b *Bridge) deliverOutcomeCard(
	ctx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	rec *cardRecord,
	outcome runOutcome,
) {
	now := b.now()
	elapsedMs := rec.activeElapsedMs(now, outcome.activeMs)
	switch outcome.kind {
	case runOutcomePending:
		return
	case runOutcomeApproval:
		rec.freezePhase(now)
		rec.setApproval(outcome.approval.ApprovalID, outcome.waitRev)
		bodyText := rec.Tracker.StreamingText()
		if isStreamPlaceholder(bodyText) {
			bodyText = outcome.text
		}
		insights := rec.Tracker.BuildInsights(rec.Model, elapsedMs, outcome.usage, rec.BaseUsage, "")
		conf := &imgateway.AssistantConfirmationView{
			ID:          outcome.approval.ApprovalID,
			OperationID: outcome.approval.ToolName,
			Summary:     formatApprovalCardSummary(outcome.approval),
		}
		b.sendCardWithTextFallback(ctx, conn, sender, ev, rec, bodyText, outcome.text, "confirmation_required", false, conf, insights)
	case runOutcomeCompleted:
		finalText, processNotes := rec.Tracker.FinalTextAndNotes(outcome.text)
		if strings.TrimSpace(finalText) == "" {
			finalText = outcome.text
		}
		insights := rec.Tracker.BuildInsights(rec.Model, elapsedMs, outcome.usage, rec.BaseUsage, processNotes)
		b.sendCardWithTextFallback(ctx, conn, sender, ev, rec, finalText, finalText, "completed", true, nil, insights)
		b.settleGroupTurnIfNeeded(ctx, conn, ev.ChatType, rec.GroupID, rec.SessionID, rec.ManagedRunID, rec.TurnSeq, rec.ActorID, outcome.usage, rec.BaseUsage, rec.Attribution)
		if sentMsgID := rec.externalMessageID(); sentMsgID != "" {
			b.recordSentGroupReply(ctx, conn, ev.ChatType, ev.ExternalChatID, rec.SessionID, sentMsgID, finalText)
		}
		deliverTurnOutboundMedia(ctx, b.sessionFileReader, sender, conn, rec, finalText, b.logger)
		rec.markInactive(now)
	case runOutcomeCanceled, runOutcomeFailed:
		state := "failed"
		if outcome.kind == runOutcomeCanceled {
			state = "cancelled"
		}
		insights := rec.Tracker.BuildInsights(rec.Model, elapsedMs, outcome.usage, rec.BaseUsage, "")
		b.sendCardWithTextFallback(ctx, conn, sender, ev, rec, outcome.text, outcome.text, state, false, nil, insights)
		rec.markInactive(now)
	}
}

func (b *Bridge) sendCardWithTextFallback(
	ctx context.Context,
	conn autopilot.IMConnection,
	sender imgateway.ReplySender,
	ev imgateway.InboundEvent,
	rec *cardRecord,
	cardText, fallbackText, state string,
	answerActions bool,
	conf *imgateway.AssistantConfirmationView,
	insights *imgateway.AssistantInsights,
) {
	err := b.sendCardReply(ctx, sender, rec, cardText, false, state, answerActions, conf, insights)
	if err == nil {
		return
	}
	b.logger.Warn("autopilot IM send card failed", "connection_id", conn.ID, "session_id", rec.SessionID, "state", state, "error", err)
	isTerminal := state == "completed" || state == "cancelled" || state == "failed" || state == "unknown"
	if rec.hasExternalMessage() && !isTerminal {
		return
	}
	if fbErr := b.sendTextReply(ctx, conn, sender, ev, fallbackText); fbErr != nil {
		b.logger.Warn("autopilot IM send fallback text failed", "connection_id", conn.ID, "session_id", rec.SessionID, "error", fbErr)
	}
}

func (b *Bridge) finalizeAbortedCard(ctx context.Context, conn autopilot.IMConnection, sender imgateway.ReplySender, rec *cardRecord, notice string) {
	if rec == nil || !rec.hasExternalMessage() {
		return
	}
	now := b.now()
	elapsedMs := rec.activeElapsedMs(now, 0)
	insights := rec.Tracker.BuildInsights(rec.Model, elapsedMs, rec.BaseUsage, rec.BaseUsage, "")
	text := rec.Tracker.StreamingText()
	if isStreamPlaceholder(text) {
		text = notice
	} else {
		text += "\n\n> " + notice
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := b.sendCardReply(cleanupCtx, sender, rec, text, false, "unknown", false, nil, insights); err != nil {
		b.logger.Warn("autopilot IM finalize aborted card failed", "connection_id", conn.ID, "session_id", rec.SessionID, "error", err)
	}
	rec.markInactive(now)
}

func classifyManagedFailureMessage(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" {
		return ""
	}
	switch {
	case containsAny(lower, "deadline exceeded", "timeout", "timed out"):
		return "执行超时"
	case containsAny(lower, "oauth", "credential", "missing keys", "unauthorized", "mcp"):
		return "MCP 工具授权或凭据不可用"
	case containsAny(lower, "rate limit", "quota", "429", "model", "gateway"):
		return "模型服务异常或限流"
	case containsAny(lower, "e2bclient", "e2b", "sandbox", "dial tcp", "connection refused", "no healthy"):
		return "运行环境暂不可用"
	case containsAny(lower, "forbidden", "status=403", "permission"):
		return "权限校验未通过"
	default:
		return "运行异常"
	}
}

func containsAny(value string, patterns ...string) bool {
	for _, p := range patterns {
		if strings.Contains(value, p) {
			return true
		}
	}
	return false
}

func (b *Bridge) sendCardReply(
	ctx context.Context,
	sender imgateway.ReplySender,
	rec *cardRecord,
	text string,
	streaming bool,
	state string,
	answerActions bool,
	confirmation *imgateway.AssistantConfirmationView,
	insights *imgateway.AssistantInsights,
) error {
	if sender == nil || rec == nil {
		return nil
	}
	rec.sendMu.Lock()
	defer rec.sendMu.Unlock()
	rec.nextVersion()
	reply := rec.buildReply(text, streaming, state, answerActions, confirmation, insights)
	return sender.SendBotReply(ctx, reply)
}

func isStreamPlaceholder(text string) bool {
	trimmed := strings.TrimSpace(text)
	return trimmed == "" || trimmed == "正在思考…" || trimmed == "正在调用工具…"
}

func formatApprovalCardSummary(req *managed.ToolApprovalRequest) string {
	if req == nil {
		return "操作需要你的确认。"
	}
	tool := strings.TrimSpace(req.ToolName)
	if tool == "" {
		tool = "敏感工具"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "工具：`%s`", tool)
	if args := strings.TrimSpace(req.ArgumentsJSON); args != "" && args != "{}" && args != "null" {
		b.WriteString("\n参数：")
		b.WriteString(truncateUTF8Bytes(args, 512))
	}
	b.WriteString("\n请点击下方按钮确认或取消，也可以直接回复「同意」/「拒绝」。")
	return b.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
