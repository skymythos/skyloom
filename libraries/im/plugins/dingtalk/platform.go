package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

func matchesDingTalkCorp(expectedCorp, senderCorp, chatbotCorp string) bool {
	exp := strings.TrimSpace(expectedCorp)
	if exp == "" {
		return false
	}
	if sc := strings.TrimSpace(senderCorp); sc != "" && sc != exp {
		return false
	}
	if cc := strings.TrimSpace(chatbotCorp); cc != "" && cc != exp {
		return false
	}
	return true
}

func (a *Adapter) handlePlatformCardCallback(ctx context.Context, msg streamMessage) (string, error) {
	if a.cfg.Actions == nil {
		return "", imgateway.ErrForbidden
	}
	var payload cardCallbackPayload
	if json.Unmarshal([]byte(msg.Data), &payload) != nil {
		return "", imgateway.ErrInvalid
	}
	if !matchesDingTalkCorp(a.cfg.TenantID, payload.CorpID, "") {
		return "", imgateway.ErrForbidden
	}
	params := extractCardCallbackParams(payload)
	action, err := decodeCardActionFromParams(params)
	if err != nil {
		return "", err
	}
	ev := imgateway.CardActionEvent{
		Provider:          "dingtalk",
		TenantID:          a.cfg.TenantID,
		ExternalChatID:    extractChatIDFromSpace(payload.SpaceID, payload.UserID),
		ExternalMessageID: strings.TrimSpace(payload.OutTrackID),
		SenderExternalID:  strings.TrimSpace(payload.UserID),
		EventID:           strings.TrimSpace(msg.Headers.MessageID),
		Action:            action,
	}
	if err := a.cfg.Actions.HandleCardAction(ctx, ev); err != nil {
		if rej, ok := errors.AsType[*imgateway.ActionRejection](err); ok {
			return marshalCallbackToast(rej.Message), nil
		}
		return "", err
	}
	return marshalCallbackToast("操作已受理，正在处理。"), nil
}

func (a *Adapter) sendPlatformReply(ctx context.Context, reply imgateway.Reply) error {
	if reply.ID == "" || reply.ChatID == "" {
		return imgateway.ErrInvalid
	}
	reply.ChatType = normalizeDingTalkChatType(reply.ChatType)
	if reply.ScheduleProposal != nil && !reply.Threaded {
		return a.sendScheduleProposalReply(ctx, reply)
	}
	if reply.View != nil && reply.View.Assistant != nil {
		reply.Threaded = false
		return a.sendAssistantReply(ctx, reply)
	}
	text := renderPlatformReplyText(reply)
	if text == "" || utf8.RuneCountInString(text) > maxReplyRunes {
		return imgateway.ErrInvalid
	}
	if len(reply.Delivery) > 0 {
		return a.replayPlatformDelivery(ctx, reply)
	}
	return a.deliverNewPlatformReply(ctx, reply, text)
}

func normalizeDingTalkChatType(ct imgateway.ChatType) imgateway.ChatType {
	if ct == imgateway.ChatTypeGroup || ct == imgateway.ChatTypeDirect {
		return ct
	}
	return imgateway.ChatTypeDirect
}

func (a *Adapter) deliverNewPlatformReply(ctx context.Context, reply imgateway.Reply, text string) error {
	checkpoint := delivery{ReplyID: reply.ID, Chat: reply.ChatID, ChatType: reply.ChatType, Revision: reply.Revision, Pending: true}
	if err := a.saveDelivery(ctx, reply, checkpoint); err != nil {
		return err
	}
	receipt, err := a.sendMessage(ctx, reply, text)
	if err != nil {
		return err
	}
	checkpoint.Pending, checkpoint.ProcessKey = false, receipt
	reply.DeliveryReceiptID, reply.ExternalMessageID = receipt, receipt
	return a.saveDelivery(ctx, reply, checkpoint)
}

func (a *Adapter) replayPlatformDelivery(ctx context.Context, reply imgateway.Reply) error {
	var prev delivery
	if json.Unmarshal(reply.Delivery, &prev) != nil || prev.ReplyID != reply.ID || prev.Chat != reply.ChatID || prev.Revision > reply.Revision {
		return imgateway.ErrInvalid
	}
	if prev.Pending {
		return imgateway.ErrUnavailable
	}
	if prev.Revision == reply.Revision && prev.ProcessKey != "" {
		reply.DeliveryReceiptID, reply.ExternalMessageID = prev.ProcessKey, prev.ProcessKey
		return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, reply.Delivery)
	}
	text := renderPlatformReplyText(reply)
	if text == "" {
		return imgateway.ErrInvalid
	}
	receipt, err := a.sendMessage(ctx, reply, text)
	if err != nil {
		return err
	}
	prev.Revision, prev.ProcessKey, prev.Pending = reply.Revision, receipt, false
	reply.DeliveryReceiptID, reply.ExternalMessageID = receipt, receipt
	return a.saveDelivery(ctx, reply, prev)
}

func renderPlatformReplyText(reply imgateway.Reply) string {
	parts := []string{strings.TrimSpace(reply.Text)}
	if v := reply.Interaction; v != nil {
		parts = append(parts, formatInteractionText(v))
	}
	if v := reply.View; v != nil {
		parts = append(parts, formatPlatformViewText(v)...)
	}
	var out []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, "\n\n")
}

func formatInteractionText(v *imgateway.InteractionView) string {
	lines := []string{}
	if t := strings.TrimSpace(v.Title); t != "" {
		lines = append(lines, "**"+t+"**")
	}
	if s := strings.TrimSpace(v.State); s != "" {
		lines = append(lines, "状态："+s)
	}
	if r := strings.TrimSpace(v.Result); r != "" {
		lines = append(lines, r)
	}
	if len(v.Actions) > 0 {
		lines = append(lines, "请在控制台处理此审批事项。")
	}
	return strings.Join(lines, "\n")
}

func formatPlatformViewText(v *imgateway.ConversationView) []string {
	var parts []string
	if c := v.Control; c != nil {
		parts = append(parts, strings.Join(nonEmptyLines("会话："+c.Mode, c.Target, c.Notice), "\n"))
	}
	if a := v.Answer; a != nil {
		parts = append(parts, strings.Join(nonEmptyLines("回答状态："+a.State, a.Agent, a.Model), "\n"))
	}
	if q := v.Question; q != nil {
		parts = append(parts, strings.Join(nonEmptyLines("待确认："+q.Message, q.State, "请直接回复或前往控制台处理。"), "\n"))
	}
	if d := v.TaskDraft; d != nil {
		lines := append([]string{"任务草稿：" + d.Title, d.State, d.Requirement, d.Notice}, d.Summary...)
		parts = append(parts, strings.Join(nonEmptyLines(lines...), "\n"))
	}
	if r := v.AgentRun; r != nil {
		parts = append(parts, strings.Join(nonEmptyLines("运行状态："+r.StatusText, r.Flow, r.Notice, r.Failure), "\n"))
	}
	return parts
}

func nonEmptyLines(lines ...string) []string {
	var out []string
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (a *Adapter) sendPlatformOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	var payload imgateway.OutboxPayload
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil {
		return err
	}
	if strings.TrimSpace(payload.Provider) != "dingtalk" || strings.TrimSpace(payload.TenantID) != a.cfg.TenantID {
		return imgateway.ErrInvalid
	}
	if a.cfg.AuthorizeDelivery == nil {
		return imgateway.ErrForbidden
	}
	if err := a.cfg.AuthorizeDelivery(ctx, outbox); err != nil {
		return err
	}
	text := dingTalkOutboxText(outbox.Kind, payload)
	if text == "" {
		return imgateway.ErrInvalid
	}
	targetChat, chatType := dingTalkOutboxTarget(payload)
	if targetChat == "" {
		return imgateway.ErrInvalid
	}
	_, err := a.sendMessage(ctx, imgateway.Reply{ChatID: targetChat, ChatType: chatType}, text)
	return err
}

func dingTalkOutboxText(kind string, payload imgateway.OutboxPayload) string {
	switch kind {
	case imgateway.OutboxKindTurnAccepted:
		return "已收到，正在处理。"
	case imgateway.OutboxKindProgress:
		if payload.Card == nil {
			return ""
		}
		return strings.Join(nonEmptyLines("状态："+payload.Card.TurnStatus, payload.Card.Answer, payload.Card.FailureText, payload.Card.CurrentTool), "\n")
	case imgateway.OutboxKindFlowCompleted, imgateway.OutboxKindAssistantReply, imgateway.OutboxKindTurnFailed, imgateway.OutboxKindTurnRejected:
		return strings.TrimSpace(payload.Text)
	default:
		return ""
	}
}

func dingTalkOutboxTarget(payload imgateway.OutboxPayload) (string, imgateway.ChatType) {
	if userID := strings.TrimSpace(payload.ExternalUserID); userID != "" {
		return userID, imgateway.ChatTypeDirect
	}
	chatID := strings.TrimSpace(payload.ExternalChatID)
	if chatID == "" {
		return "", ""
	}
	if strings.HasPrefix(chatID, "cid") || payload.OriginGroup {
		return chatID, imgateway.ChatTypeGroup
	}
	return chatID, imgateway.ChatTypeDirect
}

// SendDirectMarkdownByUserID 通过钉钉机器人单聊接口主动向指定 staffId 发送 Markdown 消息。
func SendDirectMarkdownByUserID(ctx context.Context, appKey, appSecret, robotCode, userID, title, markdown string) error {
	return sendDirectMarkdownWithBase(ctx, defaultAPIBase, safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true), appKey, appSecret, robotCode, userID, title, markdown)
}

func sendDirectMarkdownWithBase(ctx context.Context, apiBase string, client *http.Client, appKey, appSecret, robotCode, userID, title, markdown string) error {
	key, secret, code, uid, body, title := normalizeDingTalkDirectArgs(appKey, appSecret, robotCode, userID, title, markdown)
	if key == "" || secret == "" || code == "" || uid == "" || body == "" {
		return imgateway.ErrInvalid
	}
	if client == nil {
		client = safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true)
	}
	helper := &Adapter{cfg: imgateway.AdapterConfig{AppID: key, AppSecret: secret, RobotCode: code}, apiBase: apiBase, client: client}
	token, err := helper.fetchAccessToken(ctx)
	if err != nil {
		return err
	}
	return postDingTalkDirectMarkdown(ctx, helper, token, code, uid, title, body)
}

func normalizeDingTalkDirectArgs(appKey, appSecret, robotCode, userID, title, markdown string) (key, secret, code, uid, body, normTitle string) {
	key, secret, code = strings.TrimSpace(appKey), strings.TrimSpace(appSecret), strings.TrimSpace(robotCode)
	uid, body, normTitle = strings.TrimSpace(userID), strings.TrimSpace(markdown), strings.TrimSpace(title)
	if code == "" {
		code = key
	}
	if normTitle == "" {
		normTitle = "SkyMythos"
	}
	return key, secret, code, uid, body, normTitle
}

func postDingTalkDirectMarkdown(ctx context.Context, helper *Adapter, token, code, uid, title, body string) error {
	param, err := json.Marshal(struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}{Title: title, Text: body})
	if err != nil {
		return imgateway.ErrInvalid
	}
	req := struct {
		RobotCode string   `json:"robotCode"`
		UserIDs   []string `json:"userIds"`
		MsgKey    string   `json:"msgKey"`
		MsgParam  string   `json:"msgParam"`
	}{RobotCode: code, UserIDs: []string{uid}, MsgKey: "sampleMarkdown", MsgParam: string(param)}
	var receipt struct {
		ProcessKey string   `json:"processQueryKey"`
		Invalid    []string `json:"invalidStaffIdList"`
		Throttled  []string `json:"flowControlledStaffIdList"`
	}
	if err := helper.post(ctx, "/v1.0/robot/oToMessages/batchSend", token, req, &receipt); err != nil {
		return err
	}
	if receipt.ProcessKey == "" || len(receipt.Invalid) != 0 || len(receipt.Throttled) != 0 {
		return imgateway.ErrUnavailable
	}
	return nil
}
