package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const (
	actionCardPrefix     = "skyact_"
	maxTrackedActionCard = 512
)

type wecomActionCard struct {
	chatID  string
	title   string
	actions map[string]imgateway.CardAction
}

func (a *Adapter) recordActionCard(taskID, chatID, title string, actions map[string]imgateway.CardAction) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.actionCards == nil {
		a.actionCards = make(map[string]wecomActionCard)
	}
	if _, exists := a.actionCards[taskID]; !exists {
		if len(a.actionCards) >= maxTrackedActionCard && len(a.actionOrder) > 0 {
			delete(a.actionCards, a.actionOrder[0])
			a.actionOrder = a.actionOrder[1:]
		}
		a.actionOrder = append(a.actionOrder, taskID)
	}
	a.actionCards[taskID] = wecomActionCard{chatID: chatID, title: title, actions: actions}
}

func (a *Adapter) lookupActionCard(taskID string) (wecomActionCard, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	card, ok := a.actionCards[taskID]
	return card, ok
}

func (a *Adapter) sendAssistantOrInteractionReply(ctx context.Context, reply imgateway.Reply) error {
	chatType, err := validateTarget(reply, reply.Text)
	if err != nil {
		return err
	}
	var prev delivery
	if len(reply.Delivery) > 0 {
		if json.Unmarshal(reply.Delivery, &prev) != nil || prev.ReplyID != reply.ID || prev.ChatID != reply.ChatID {
			return imgateway.ErrInvalid
		}
	}
	if reply.ScheduleProposal != nil {
		return a.sendScheduleProposalCard(ctx, reply, chatType, prev)
	}
	if reply.Interaction != nil {
		return a.sendInteractionCard(ctx, reply, chatType, prev)
	}
	return a.sendAssistantStreamOrCard(ctx, reply, chatType, prev)
}

func (a *Adapter) sendAssistantStreamOrCard(ctx context.Context, reply imgateway.Reply, chatType int, prev delivery) error {
	view := reply.View.Assistant
	if view == nil || view.Version == 0 {
		return imgateway.ErrInvalid
	}
	if prev.AssistantVersion == view.Version && prev.AssistantState == view.State && !prev.Pending {
		return nil
	}
	md := boundedAssistantMarkdown(reply)
	streamID := prev.StreamID
	if streamID == "" {
		streamID = "skystream_" + sanitizeWeComID(reply.ID)
	}
	if !reply.Streaming && view.State == "confirmation_required" && view.Confirmation != nil {
		return a.finishStreamAndSendConfirmCard(ctx, reply, chatType, prev, streamID, md)
	}
	return a.dispatchAssistantStream(ctx, reply, chatType, prev, streamID, md)
}

func boundedAssistantMarkdown(reply imgateway.Reply) string {
	md := renderWeComAssistantMarkdown(reply)
	if utf8.RuneCountInString(md) > 20480 {
		return truncateRunes(md, 20480)
	}
	return md
}

func (a *Adapter) dispatchAssistantStream(ctx context.Context, reply imgateway.Reply, chatType int, prev delivery, streamID, md string) error {
	if strings.TrimSpace(reply.InboundRequestID) != "" && !prev.FallbackActive && !prev.StreamFinished {
		if err := a.tryPassiveStreamReply(ctx, reply, prev, streamID, md); err == nil {
			return nil
		}
		prev.FallbackActive = true
	}
	return a.deliverWeComMarkdownFallback(ctx, reply, chatType, prev, streamID, md)
}

func (a *Adapter) tryPassiveStreamReply(ctx context.Context, reply imgateway.Reply, prev delivery, streamID, md string) error {
	body := map[string]any{
		"msgtype": "stream",
		"stream": map[string]any{
			"id":      streamID,
			"finish":  !reply.Streaming,
			"content": md,
		},
	}
	if _, _, err := a.requestRaw(ctx, "aibot_respond_msg", reply.InboundRequestID, body); err != nil {
		return err
	}
	reply.ExternalMessageID = streamID
	return a.saveAssistantCheckpoint(ctx, reply, prev, streamID, !reply.Streaming, false, "")
}

func (a *Adapter) deliverWeComMarkdownFallback(ctx context.Context, reply imgateway.Reply, chatType int, prev delivery, streamID, md string) error {
	if reply.Streaming {
		return a.saveAssistantCheckpoint(ctx, reply, prev, streamID, false, true, "")
	}
	body := map[string]any{
		"chatid":    reply.ChatID,
		"chat_type": chatType,
		"msgtype":   "markdown",
		"markdown":  map[string]string{"content": md},
	}
	receipt, err := a.requestWithReceipt(ctx, "aibot_send_msg", body)
	if err != nil {
		return err
	}
	reply.DeliveryReceiptID = receipt
	return a.saveAssistantCheckpoint(ctx, reply, prev, streamID, true, true, receipt)
}

func (a *Adapter) finishStreamAndSendConfirmCard(ctx context.Context, reply imgateway.Reply, chatType int, prev delivery, streamID, md string) error {
	if strings.TrimSpace(reply.InboundRequestID) != "" && !prev.FallbackActive && !prev.StreamFinished {
		finishBody := map[string]any{
			"msgtype": "stream",
			"stream":  map[string]any{"id": streamID, "finish": true, "content": md},
		}
		_, _, _ = a.requestRaw(ctx, "aibot_respond_msg", reply.InboundRequestID, finishBody)
	}
	view := reply.View.Assistant
	taskID := actionCardPrefix + sanitizeWeComID(reply.ID) + "_" + fmt.Sprint(view.Version)
	summary := truncateRunes(strings.TrimSpace(view.Confirmation.Summary), 108)
	if summary == "" {
		summary = "操作需要你的确认。"
	}
	card := &templateCard{
		Type:      setupCardType,
		TaskID:    taskID,
		MainTitle: map[string]string{"title": "需要你的确认", "desc": "点击按钮处理或回复同意/拒绝"},
		Subtitle:  summary,
		Buttons: []map[string]string{
			{"text": "确认执行", "style": "1", "key": "confirm"},
			{"text": "取消", "style": "2", "key": "cancel"},
		},
	}
	actions := map[string]imgateway.CardAction{
		"confirm": {Action: "assistant_confirm", ReplyID: reply.ID, Control: &imgateway.ControlAction{Value: view.Confirmation.ID, Revision: view.Version}},
		"cancel":  {Action: "assistant_cancel", ReplyID: reply.ID, Control: &imgateway.ControlAction{Value: view.Confirmation.ID, Revision: view.Version}},
	}
	a.recordActionCard(taskID, reply.ChatID, "需要你的确认", actions)
	body := map[string]any{"chatid": reply.ChatID, "chat_type": chatType, "msgtype": "template_card", "template_card": card}
	receipt, err := a.requestWithReceipt(ctx, "aibot_send_msg", body)
	if err != nil {
		return err
	}
	reply.DeliveryReceiptID = receipt
	return a.saveAssistantCheckpoint(ctx, reply, prev, streamID, true, prev.FallbackActive, receipt)
}

func (a *Adapter) sendInteractionCard(ctx context.Context, reply imgateway.Reply, chatType int, prev delivery) error {
	v := reply.Interaction
	taskID := actionCardPrefix + sanitizeWeComID(reply.ID)
	card := &templateCard{
		Type:      setupCardType,
		TaskID:    taskID,
		MainTitle: map[string]string{"title": truncateRunes(v.Title, 26), "desc": truncateRunes(v.State, 30)},
		Subtitle:  truncateRunes(strings.TrimSpace(v.Result), 108),
	}
	actions := make(map[string]imgateway.CardAction)
	for i, btn := range v.Actions {
		if btn.RequiresReason || len(card.Buttons) >= 6 || strings.TrimSpace(btn.ActionToken) == "" {
			continue
		}
		key := fmt.Sprintf("act_%d", i)
		card.Buttons = append(card.Buttons, map[string]string{"text": truncateRunes(btn.Label, 10), "key": key})
		actions[key] = imgateway.CardAction{Action: "interaction", ActionToken: btn.ActionToken}
	}
	if len(card.Buttons) == 0 {
		return imgateway.ErrInvalid
	}
	a.recordActionCard(taskID, reply.ChatID, v.Title, actions)
	body := map[string]any{"chatid": reply.ChatID, "chat_type": chatType, "msgtype": "template_card", "template_card": card}
	receipt, err := a.requestWithReceipt(ctx, "aibot_send_msg", body)
	if err != nil {
		return err
	}
	reply.DeliveryReceiptID = receipt
	reply.ExternalMessageID = taskID
	return a.saveAssistantCheckpoint(ctx, reply, prev, prev.StreamID, true, false, receipt)
}

func (a *Adapter) saveAssistantCheckpoint(ctx context.Context, reply imgateway.Reply, prev delivery, streamID string, finished, fallback bool, receipt string) error {
	cp := delivery{
		ReplyID:          reply.ID,
		ChatID:           reply.ChatID,
		ChatType:         reply.ChatType,
		Revision:         reply.Revision,
		ReceiptID:        receipt,
		StreamID:         streamID,
		StreamFinished:   finished,
		FallbackActive:   fallback,
		AssistantVersion: prev.AssistantVersion,
		AssistantState:   prev.AssistantState,
		Pending:          false,
	}
	if reply.View != nil && reply.View.Assistant != nil {
		cp.AssistantVersion = reply.View.Assistant.Version
		cp.AssistantState = reply.View.Assistant.State
	}
	raw, err := json.Marshal(cp)
	if err != nil {
		return imgateway.ErrInvalid
	}
	return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, raw)
}

func isRoleActionCardFrame(f frame) bool {
	var e templateCardEvent
	if json.Unmarshal(f.Body, &e) != nil || e.Type != "event" || e.Event.Type != "template_card_event" {
		return false
	}
	sel, ok := e.selection()
	return ok && strings.HasPrefix(sel.TaskID, actionCardPrefix)
}

func (a *Adapter) handleRoleActionEvent(ctx context.Context, f frame) error {
	if a.cfg.RoleIngress.IsZero() {
		return a.handlePlatformActionEvent(ctx, f)
	}
	roleEvent, taskID, ok := a.parseRoleActionEvent(f)
	if !ok {
		return nil
	}
	if err := a.cfg.RoleActions.HandleRoleCardAction(ctx, roleEvent); err != nil {
		if isBusinessRejection(err) {
			return nil
		}
		return err
	}
	desc := actionUpdatedDesc(roleEvent.Action.Action)
	updateBody := map[string]any{
		"response_type": "update_template_card",
		"template_card": map[string]any{
			"task_id":    taskID,
			"card_type":  "text_notice",
			"main_title": map[string]string{"title": "已受理操作", "desc": desc},
		},
	}
	_, _, _ = a.requestRaw(ctx, "aibot_respond_update_msg", f.Headers.RequestID, updateBody)
	return nil
}

func (a *Adapter) parseRoleActionEvent(f frame) (imgateway.RoleCardActionEvent, string, bool) {
	if a.cfg.RoleActions == nil || f.Headers.RequestID == "" {
		return imgateway.RoleCardActionEvent{}, "", false
	}
	var e templateCardEvent
	if json.Unmarshal(f.Body, &e) != nil || !a.trustedMessage(e.message) {
		return imgateway.RoleCardActionEvent{}, "", false
	}
	sel, ok := e.selection()
	if !ok {
		return imgateway.RoleCardActionEvent{}, "", false
	}
	card, exists := a.lookupActionCard(sel.TaskID)
	if !exists {
		return imgateway.RoleCardActionEvent{}, "", false
	}
	_, chat := e.target()
	if card.chatID != "" && chat != card.chatID {
		return imgateway.RoleCardActionEvent{}, "", false
	}
	action, hasAction := card.actions[sel.EventKey]
	if !hasAction {
		return imgateway.RoleCardActionEvent{}, "", false
	}
	roleEvent := imgateway.RoleCardActionEvent{
		Role:              a.cfg.RoleIngress,
		Provider:          "wecom",
		TenantID:          a.cfg.TenantID,
		ExternalChatID:    chat,
		ExternalMessageID: e.ID,
		SenderExternalID:  e.From.UserID,
		SenderUserID:      e.From.UserID,
		EventID:           f.Headers.RequestID,
		Action:            action,
	}
	return roleEvent, sel.TaskID, roleEvent.Valid()
}

func isBusinessRejection(err error) bool {
	var rej *imgateway.ActionRejection
	return errors.As(err, &rej) ||
		errors.Is(err, imgateway.ErrInvalid) ||
		errors.Is(err, imgateway.ErrForbidden) ||
		errors.Is(err, imgateway.ErrConflict) ||
		errors.Is(err, imgateway.ErrNotFound)
}

func renderWeComAssistantMarkdown(reply imgateway.Reply) string {
	text := strings.TrimSpace(reply.Text)
	if text == "" {
		text = "正在思考…"
	}
	view := reply.View.Assistant
	if view == nil {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	if meta := wecomAssistantMeta(view); meta != "" {
		b.WriteString("\n\n> ")
		b.WriteString(meta)
	}
	return b.String()
}

func wecomAssistantMeta(view *imgateway.AssistantTurnView) string {
	parts := []string{wecomStateLabel(view.State)}
	if ins := view.Insights; ins != nil {
		if m := strings.TrimSpace(ins.Model); m != "" {
			parts = append(parts, m)
		}
		if ins.ElapsedMillis != nil {
			parts = append(parts, fmt.Sprintf("%.2fs", float64(*ins.ElapsedMillis)/1000))
		}
		if len(ins.Activities) > 0 {
			parts = append(parts, fmt.Sprintf("工具 %d", len(ins.Activities)))
		}
	}
	return strings.Join(parts, " · ")
}

func wecomStateLabel(state string) string {
	switch state {
	case "running":
		return "生成中"
	case "confirmation_required":
		return "等待确认"
	case "executing":
		return "执行中"
	case "completed":
		return "已完成"
	case "cancelled":
		return "已取消"
	case "failed":
		return "执行失败"
	case "unknown":
		return "结果待确认"
	default:
		return strings.TrimSpace(state)
	}
}

func sanitizeWeComID(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if isWeComIDRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	if b.Len() == 0 {
		return "turn"
	}
	return b.String()
}

func isWeComIDRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if maxRunes <= 0 || len(runes) <= maxRunes {
		return s
	}
	return string(runes[:max(0, maxRunes-1)]) + "…"
}

func wecomProposalStateMeta(rawTitle, rawState string) (string, string, bool, bool) {
	title := strings.TrimSpace(rawTitle)
	if title == "" {
		title = "群定时任务变更提案"
	}
	switch strings.TrimSpace(rawState) {
	case "", "pending":
		return title, "待管理员确认", true, true
	case "confirmed":
		return title, "已确认", false, true
	case "rejected":
		return title, "已拒绝", false, true
	case "expired":
		return title, "已过期", false, true
	default:
		return "", "", false, false
	}
}

func isExclusiveProposalReply(reply imgateway.Reply) bool {
	return reply.ScheduleProposal != nil && !reply.Streaming && reply.Setup == nil && reply.Interaction == nil && reply.View == nil
}

func (a *Adapter) validateScheduleProposal(reply imgateway.Reply) (string, string, string, bool, error) {
	if !isExclusiveProposalReply(reply) {
		return "", "", "", false, imgateway.ErrInvalid
	}
	if !a.cfg.RoleIngress.IsZero() && a.cfg.RoleActions == nil {
		return "", "", "", false, imgateway.ErrForbidden
	}
	id := strings.TrimSpace(reply.ScheduleProposal.ProposalID)
	if id == "" || strings.TrimSpace(reply.Text) == "" {
		return "", "", "", false, imgateway.ErrInvalid
	}
	title, label, pending, ok := wecomProposalStateMeta(reply.ScheduleProposal.Title, reply.ScheduleProposal.State)
	if !ok {
		return "", "", "", false, imgateway.ErrInvalid
	}
	return id, title, label, pending, nil
}

func (a *Adapter) sendScheduleProposalCard(ctx context.Context, reply imgateway.Reply, chatType int, prev delivery) error {
	id, title, label, pending, err := a.validateScheduleProposal(reply)
	if err != nil {
		return err
	}
	taskID := actionCardPrefix + "prop_" + sanitizeWeComID(id)
	if prev.Revision == reply.Revision && !prev.Pending && prev.ReceiptID != "" {
		reply.DeliveryReceiptID, reply.ExternalMessageID = prev.ReceiptID, taskID
		return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, reply.Delivery)
	}
	var body map[string]any
	if pending {
		card := &templateCard{
			Type:      setupCardType,
			TaskID:    taskID,
			MainTitle: map[string]string{"title": truncateRunes(title, 26), "desc": label},
			Subtitle:  truncateRunes(strings.TrimSpace(reply.Text), 108),
			Buttons:   []map[string]string{{"text": "确认生效", "style": "1", "key": "confirm"}, {"text": "拒绝", "style": "2", "key": "reject"}},
		}
		a.recordActionCard(taskID, reply.ChatID, title, map[string]imgateway.CardAction{
			"confirm": {Action: "group_schedule_confirm", RequestID: id},
			"reject":  {Action: "group_schedule_reject", RequestID: id},
		})
		body = map[string]any{"chatid": reply.ChatID, "chat_type": chatType, "msgtype": "template_card", "template_card": card}
	} else {
		md := "**" + title + " · " + label + "**\n" + strings.TrimSpace(reply.Text)
		body = map[string]any{"chatid": reply.ChatID, "chat_type": chatType, "msgtype": "markdown", "markdown": map[string]string{"content": md}}
	}
	receipt, err := a.requestWithReceipt(ctx, "aibot_send_msg", body)
	if err != nil {
		return err
	}
	reply.DeliveryReceiptID, reply.ExternalMessageID = receipt, taskID
	return a.saveAssistantCheckpoint(ctx, reply, prev, prev.StreamID, true, false, receipt)
}
