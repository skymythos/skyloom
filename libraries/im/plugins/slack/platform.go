package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

func (a *Adapter) dispatchInbound(ctx context.Context, in imgateway.InboundEvent) error {
	if a.cfg.InboundHook != nil {
		original := in
		updated, handled, err := a.cfg.InboundHook(ctx, in)
		if err != nil {
			return err
		}
		if handled {
			return nil
		}
		if !sameSlackInboundRoute(original, updated) {
			return imgateway.ErrForbidden
		}
		in = updated
	}
	return a.cfg.HandleInbound(ctx, in)
}

func sameSlackInboundRoute(original, updated imgateway.InboundEvent) bool {
	return updated.Valid() &&
		updated.RoleIngress() == original.RoleIngress() &&
		updated.Provider == original.Provider &&
		updated.TenantID == original.TenantID &&
		updated.ExternalChatID == original.ExternalChatID &&
		updated.SenderExternalID == original.SenderExternalID &&
		updated.EventID == original.EventID
}

func (a *Adapter) handlePlatformCardAction(ctx context.Context, e slackInteractivePayload) int {
	if a.cfg.Actions == nil {
		return http.StatusForbidden
	}
	ev, ok := a.buildPlatformCardActionEvent(e)
	if !ok {
		return http.StatusBadRequest
	}
	if !a.gate() {
		return http.StatusServiceUnavailable
	}
	err := a.cfg.Actions.HandleCardAction(ctx, ev)
	if err == nil {
		return http.StatusOK
	}
	if msg, rejected := roleActionRejectionMessage(err); rejected {
		a.postEphemeralHint(ctx, e.Channel.ID, e.User.ID, msg)
		return http.StatusOK
	}
	return http.StatusServiceUnavailable
}

func (a *Adapter) buildPlatformCardActionEvent(e slackInteractivePayload) (imgateway.CardActionEvent, bool) {
	item := e.Actions[0]
	cardAction, ok := parseSlackCardAction(item, isAllowedSlackPlatformAction)
	if !ok {
		return imgateway.CardActionEvent{}, false
	}
	return imgateway.CardActionEvent{
		Provider:          "slack",
		TenantID:          a.cfg.TenantID,
		ExternalChatID:    e.Channel.ID,
		ExternalMessageID: e.Container.Message,
		SenderExternalID:  e.User.ID,
		EventID:           slackActionEventID(e.Container.Message, item.ActionTS),
		Action:            cardAction,
	}, true
}

func parseSlackCardAction(item slackInteractiveAction, allow func(string) bool) (imgateway.CardAction, bool) {
	if item.Type != "button" || strings.TrimSpace(item.Value) == "" {
		return imgateway.CardAction{}, false
	}
	var cardAction imgateway.CardAction
	if err := json.Unmarshal([]byte(item.Value), &cardAction); err != nil || !allow(cardAction.Action) {
		return imgateway.CardAction{}, false
	}
	return cardAction, true
}

func slackActionEventID(messageTS, actionTS string) string {
	if messageTS == "" || actionTS == "" {
		return ""
	}
	return messageTS + ":" + actionTS
}

func isAllowedSlackPlatformAction(action string) bool {
	if isAllowedSlackRoleAction(action) {
		return true
	}
	switch action {
	case "cancel", "retry", "permission", "answer", "decline", "control", "question_answer", "question_decline", "task_draft", "agent_run":
		return true
	default:
		return strings.TrimSpace(action) != ""
	}
}

type slackOutboxMessage struct {
	Channel  string `json:"channel"`
	Text     string `json:"text"`
	ThreadTS string `json:"thread_ts,omitempty"`
	TS       string `json:"ts,omitempty"`
}

type slackPostReceipt struct {
	Channel string `json:"channel"`
	TS      string `json:"ts"`
}

type slackOpenDMRequest struct {
	Users string `json:"users"`
}

type slackOpenDMResponse struct {
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
}

type slackReactionRequest struct {
	Channel   string `json:"channel"`
	Name      string `json:"name"`
	Timestamp string `json:"timestamp"`
}

// Acknowledge 为已受理消息添加 eyes 反应；失败不影响业务状态。
func (a *Adapter) Acknowledge(ctx context.Context, reply imgateway.Reply) error {
	if !a.gate() || strings.TrimSpace(reply.ChatID) == "" || strings.TrimSpace(reply.ReplyTo) == "" {
		return nil
	}
	if !a.tryAddEyesReaction(ctx, reply.ChatID, reply.ReplyTo) {
		return nil
	}
	return nil
}

func (a *Adapter) tryAddEyesReaction(ctx context.Context, chatID, replyTo string) bool {
	raw, err := json.Marshal(slackReactionRequest{Channel: chatID, Name: "eyes", Timestamp: replyTo})
	if err != nil {
		return false
	}
	var out struct {
		OK bool `json:"ok"`
	}
	return a.api(ctx, http.MethodPost, "reactions.add", raw, &out) == nil && out.OK
}

func (a *Adapter) sendPlatformOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	var payload imgateway.OutboxPayload
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil {
		return err
	}
	if strings.TrimSpace(payload.Provider) != "slack" || strings.TrimSpace(payload.TenantID) != a.cfg.TenantID {
		return imgateway.ErrInvalid
	}
	if a.cfg.AuthorizeDelivery == nil {
		return imgateway.ErrForbidden
	}
	if err := a.cfg.AuthorizeDelivery(ctx, outbox); err != nil {
		return err
	}
	if outbox.Kind == imgateway.OutboxKindProgress {
		return a.sendProgressOutbox(ctx, payload)
	}
	return a.sendTextOutbox(ctx, outbox.Kind, payload)
}

func (a *Adapter) sendTextOutbox(ctx context.Context, kind string, payload imgateway.OutboxPayload) error {
	text := strings.TrimSpace(payload.Text)
	switch kind {
	case imgateway.OutboxKindFlowCompleted:
	case imgateway.OutboxKindTurnAccepted:
		text = "已收到，正在处理。"
	case imgateway.OutboxKindAssistantReply, imgateway.OutboxKindTurnFailed, imgateway.OutboxKindTurnRejected:
	default:
		return imgateway.ErrInvalid
	}
	if text == "" {
		return imgateway.ErrInvalid
	}
	channelID, err := a.resolveOutboxChannel(ctx, payload)
	if err != nil {
		return err
	}
	msg := slackOutboxMessage{Channel: channelID, Text: text}
	if kind != imgateway.OutboxKindFlowCompleted {
		msg.ThreadTS = firstNonEmptyString(strings.TrimSpace(payload.ExternalMessageID), strings.TrimSpace(payload.ExternalThreadID))
	} else if payload.OriginGroup {
		msg.ThreadTS = strings.TrimSpace(payload.ExternalThreadID)
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return imgateway.ErrInvalid
	}
	var receipt slackPostReceipt
	return a.api(ctx, http.MethodPost, "chat.postMessage", raw, &receipt)
}

func (a *Adapter) sendProgressOutbox(ctx context.Context, payload imgateway.OutboxPayload) error {
	text := formatProgressCardText(payload.Card)
	if text == "" || strings.TrimSpace(payload.ExternalChatID) == "" || a.cfg.Cards == nil {
		return imgateway.ErrInvalid
	}
	key := imgateway.ProgressKey{Provider: payload.Provider, TenantID: payload.TenantID, TurnID: payload.TurnID}
	msgTS, err := a.cfg.Cards.ProgressCardMessageID(ctx, key)
	if err != nil && !errors.Is(err, imgateway.ErrNotFound) {
		return err
	}
	receiptTS, err := a.postOrUpdateProgress(ctx, payload, msgTS, text)
	if err != nil {
		return err
	}
	if strings.TrimSpace(msgTS) == "" && receiptTS != "" {
		return a.cfg.Cards.RecordProgressCardMessageID(ctx, key, receiptTS, a.now().UTC())
	}
	return nil
}

func (a *Adapter) postOrUpdateProgress(ctx context.Context, payload imgateway.OutboxPayload, msgTS, text string) (string, error) {
	msg := slackOutboxMessage{Channel: payload.ExternalChatID, Text: text}
	method := "chat.postMessage"
	if strings.TrimSpace(msgTS) != "" {
		method = "chat.update"
		msg.TS = msgTS
	} else {
		msg.ThreadTS = strings.TrimSpace(payload.ExternalThreadID)
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return "", imgateway.ErrInvalid
	}
	var receipt slackPostReceipt
	if err := a.api(ctx, http.MethodPost, method, raw, &receipt); err != nil {
		return "", err
	}
	return receipt.TS, nil
}

func (a *Adapter) resolveOutboxChannel(ctx context.Context, payload imgateway.OutboxPayload) (string, error) {
	if chatID := strings.TrimSpace(payload.ExternalChatID); chatID != "" {
		return chatID, nil
	}
	userID := strings.TrimSpace(payload.ExternalUserID)
	if userID == "" {
		return "", imgateway.ErrInvalid
	}
	return a.openDMChannel(ctx, userID)
}

func (a *Adapter) openDMChannel(ctx context.Context, userID string) (string, error) {
	raw, err := json.Marshal(slackOpenDMRequest{Users: strings.TrimSpace(userID)})
	if err != nil {
		return "", imgateway.ErrInvalid
	}
	var out slackOpenDMResponse
	if err := a.api(ctx, http.MethodPost, "conversations.open", raw, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.Channel.ID) == "" {
		return "", imgateway.ErrUnavailable
	}
	return strings.TrimSpace(out.Channel.ID), nil
}

func formatProgressCardText(card *imgateway.ProgressCard) string {
	if card == nil {
		return ""
	}
	parts := []string{}
	if status := strings.TrimSpace(card.TurnStatus); status != "" {
		parts = append(parts, "状态："+status)
	}
	if detail := firstNonEmptyString(strings.TrimSpace(card.Answer), strings.TrimSpace(card.FailureText), strings.TrimSpace(card.CurrentTool)); detail != "" {
		parts = append(parts, detail)
	}
	return strings.Join(parts, "\n")
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// SendDirectTextByUserID 通过 Bot Token 打开与指定 Slack 用户的私聊并发送单次文本消息。
func SendDirectTextByUserID(ctx context.Context, botToken, userID, text string) error {
	return sendDirectTextWithBase(ctx, defaultAPIBase, safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true), botToken, userID, text)
}

func sendDirectTextWithBase(ctx context.Context, apiBase string, client *http.Client, botToken, userID, text string) error {
	token := strings.TrimSpace(botToken)
	uid := strings.TrimSpace(userID)
	body := strings.TrimSpace(text)
	if token == "" || uid == "" || body == "" {
		return imgateway.ErrInvalid
	}
	if client == nil {
		client = safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true)
	}
	helper := &Adapter{cfg: imgateway.AdapterConfig{BotToken: token}, apiBase: apiBase, client: client}
	dmChannel, err := helper.openDMChannel(ctx, uid)
	if err != nil {
		return fmt.Errorf("open slack dm channel: %w", err)
	}
	raw, err := json.Marshal(slackOutboxMessage{Channel: dmChannel, Text: body})
	if err != nil {
		return imgateway.ErrInvalid
	}
	var receipt slackPostReceipt
	return helper.api(ctx, http.MethodPost, "chat.postMessage", raw, &receipt)
}

func (a *Adapter) saveDelivery(ctx context.Context, reply imgateway.Reply, checkpoint delivery) error {
	raw, _ := json.Marshal(checkpoint)
	return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, raw)
}

func validateDelivery(reply imgateway.Reply, digest string) (delivery, error) {
	var d delivery
	if len(reply.Delivery) == 0 {
		return d, nil
	}
	if json.Unmarshal(reply.Delivery, &d) != nil || !deliveryMatchesRoute(d, reply) {
		return d, imgateway.ErrInvalid
	}
	if adoptsGroupProgress(d, reply) {
		if d.Pending {
			// 未确认的进度可能迟到。最终答复使用独立消息，不重发进度，也不让迟到的更新覆盖结果。
			return delivery{}, nil
		}
		return d, nil
	}
	if err := checkDeliveryState(d, reply, digest); err != nil {
		return d, err
	}
	return d, nil
}

func checkDeliveryState(d delivery, reply imgateway.Reply, digest string) error {
	if d.Pending {
		return imgateway.ErrUnavailable
	}
	if !validDeliveryRevision(d, reply) {
		return imgateway.ErrInvalid
	}
	if reply.Revision == d.Revision && (reply.ID != d.ReplyID || digest != d.Digest) {
		return imgateway.ErrInvalid
	}
	return nil
}

// 最终 outbox 和进度分别计数。只有同路由进度才参与最终版本 1 的投递判断。
func adoptsGroupProgress(d delivery, reply imgateway.Reply) bool {
	return reply.ChatType == imgateway.ChatTypeGroup && !reply.Streaming && reply.Revision == 1 &&
		strings.HasPrefix(reply.ID, "groupchat:") && strings.HasPrefix(reply.ProgressReplyID, "group-progress:") &&
		d.ReplyID == reply.ProgressReplyID && (d.TS != "" || d.Pending)
}

func validDeliveryRevision(d delivery, reply imgateway.Reply) bool {
	return d.TS != "" && reply.Revision >= d.Revision && (d.ReplyID == reply.ID || sameSharedTopic(d.ReplyID, reply.ID))
}

func deliveryMatchesRoute(d delivery, reply imgateway.Reply) bool {
	return d.ReplyID != "" && d.Digest != "" && d.Chat == reply.ChatID && d.Role == reply.RoleIngress() && d.ReplyTo == reply.ReplyTo && d.Threaded == reply.Threaded && d.ChatType == reply.ChatType
}

// 共享 outbox 每次修订有独立 seq；前一检查点由共享服务按 messageId 查询。
// 不允许跨群/话题复用检查点；修改仍必须携带递增 revision 和已知供应商 ts。
func sameSharedTopic(previous, next string) bool {
	prevTopic, first, ok1 := parseSharedTopicSeq(previous)
	nextTopic, second, ok2 := parseSharedTopicSeq(next)
	return ok1 && ok2 && prevTopic == nextTopic && second > first
}

func parseSharedTopicSeq(id string) (string, int64, bool) {
	parts := strings.Split(id, ":")
	if len(parts) != 4 || parts[0] != "groupchat" || parts[1] == "" || parts[2] == "" {
		return "", 0, false
	}
	seq, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || seq <= 0 {
		return "", 0, false
	}
	return parts[1] + ":" + parts[2], seq, true
}
