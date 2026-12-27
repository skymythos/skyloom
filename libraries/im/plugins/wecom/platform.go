package wecom

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const defaultWeComAPIBase = "https://qyapi.weixin.qq.com"

func sameWeComInboundRoute(original, updated imgateway.InboundEvent) bool {
	return updated.Valid() &&
		updated.RoleIngress() == original.RoleIngress() &&
		updated.Provider == original.Provider &&
		updated.TenantID == original.TenantID &&
		updated.ExternalChatID == original.ExternalChatID &&
		updated.SenderExternalID == original.SenderExternalID &&
		updated.EventID == original.EventID
}

func (a *Adapter) handlePlatformActionEvent(ctx context.Context, f frame) error {
	ev, taskID, ok := a.parsePlatformActionEvent(f)
	if !ok {
		return nil
	}
	if err := a.cfg.Actions.HandleCardAction(ctx, ev); err != nil {
		if isBusinessRejection(err) {
			return nil
		}
		return err
	}
	a.respondUpdatedCard(ctx, f.Headers.RequestID, taskID, ev.Action.Action)
	return nil
}

func (a *Adapter) parsePlatformActionEvent(f frame) (imgateway.CardActionEvent, string, bool) {
	if a.cfg.Actions == nil || f.Headers.RequestID == "" {
		return imgateway.CardActionEvent{}, "", false
	}
	var e templateCardEvent
	if err := json.Unmarshal(f.Body, &e); err != nil || !a.trustedMessage(e.message) {
		return imgateway.CardActionEvent{}, "", false
	}
	sel, ok := e.selection()
	if !ok {
		return imgateway.CardActionEvent{}, "", false
	}
	card, exists := a.lookupActionCard(sel.TaskID)
	_, chat := e.target()
	if !exists || (card.chatID != "" && chat != card.chatID) {
		return imgateway.CardActionEvent{}, "", false
	}
	action, hasAction := card.actions[sel.EventKey]
	if !hasAction {
		return imgateway.CardActionEvent{}, "", false
	}
	return imgateway.CardActionEvent{
		Provider:          "wecom",
		TenantID:          a.cfg.TenantID,
		ExternalChatID:    chat,
		ExternalMessageID: sel.TaskID,
		SenderExternalID:  e.From.UserID,
		EventID:           f.Headers.RequestID,
		Action:            action,
	}, sel.TaskID, true
}

type wecomCardUpdateBody struct {
	ResponseType string              `json:"response_type"`
	TemplateCard wecomNoticeCardBody `json:"template_card"`
}

type wecomNoticeCardBody struct {
	TaskID    string            `json:"task_id"`
	CardType  string            `json:"card_type"`
	MainTitle map[string]string `json:"main_title"`
}

func actionUpdatedDesc(action string) string {
	switch action {
	case "assistant_cancel":
		return "已取消执行。"
	case "group_schedule_confirm":
		return "提案已确认生效。"
	case "group_schedule_reject":
		return "提案已拒绝。"
	default:
		return "操作已受理，正在处理。"
	}
}

func (a *Adapter) respondUpdatedCard(ctx context.Context, requestID, taskID, action string) {
	body := wecomCardUpdateBody{
		ResponseType: "update_template_card",
		TemplateCard: wecomNoticeCardBody{
			TaskID:    taskID,
			CardType:  "text_notice",
			MainTitle: map[string]string{"title": "已受理操作", "desc": actionUpdatedDesc(action)},
		},
	}
	if _, _, err := a.requestRaw(ctx, "aibot_respond_update_msg", requestID, body); err != nil {
		return
	}
}

func (a *Adapter) sendPlatformReply(ctx context.Context, reply imgateway.Reply) error {
	if reply.ChatType != imgateway.ChatTypeDirect && reply.ChatType != imgateway.ChatTypeGroup {
		reply.ChatType = imgateway.ChatTypeDirect
	}
	reply.Threaded = false
	if (reply.View != nil && reply.View.Assistant != nil) || reply.Interaction != nil || reply.ScheduleProposal != nil {
		return a.sendAssistantOrInteractionReply(ctx, reply)
	}
	text := renderWeComPlatformText(reply)
	chatType, err := validateTarget(reply, text)
	if err != nil {
		return err
	}
	return a.deliverPlatformText(ctx, reply, chatType, text)
}

func (a *Adapter) deliverPlatformText(ctx context.Context, reply imgateway.Reply, chatType int, text string) error {
	receipt, err := alreadyDelivered(reply)
	if err != nil {
		return err
	}
	if receipt != "" {
		reply.DeliveryReceiptID, reply.ExternalMessageID = receipt, receipt
		return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, reply.Delivery)
	}
	if err := a.savePending(ctx, reply); err != nil {
		return err
	}
	body := wecomSendMarkdownBody{ChatID: reply.ChatID, ChatType: chatType, MsgType: "markdown", Markdown: wecomMarkdownContent{Content: text}}
	receipt, err = a.requestWithReceipt(ctx, "aibot_send_msg", body)
	if err != nil {
		return err
	}
	reply.DeliveryReceiptID, reply.ExternalMessageID = receipt, receipt
	checkpoint, err := json.Marshal(delivery{ReplyID: reply.ID, ChatID: reply.ChatID, ChatType: reply.ChatType, Revision: reply.Revision, ReceiptID: receipt})
	if err != nil {
		return imgateway.ErrInvalid
	}
	return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, checkpoint)
}

type wecomSendMarkdownBody struct {
	ChatID   string               `json:"chatid"`
	ChatType int                  `json:"chat_type"`
	MsgType  string               `json:"msgtype"`
	Markdown wecomMarkdownContent `json:"markdown"`
}

type wecomMarkdownContent struct {
	Content string `json:"content"`
}

func renderWeComPlatformText(reply imgateway.Reply) string {
	parts := []string{strings.TrimSpace(reply.Text)}
	if v := reply.View; v != nil {
		if c := v.Control; c != nil {
			parts = append(parts, strings.Join(wecomNonEmpty("会话："+c.Mode, c.Target, c.Notice), "\n"))
		}
		if ans := v.Answer; ans != nil {
			parts = append(parts, strings.Join(wecomNonEmpty("回答状态："+ans.State, ans.Agent, ans.Model), "\n"))
		}
		if q := v.Question; q != nil {
			parts = append(parts, strings.Join(wecomNonEmpty("待确认："+q.Message, q.State, "请前往控制台处理。"), "\n"))
		}
		if d := v.TaskDraft; d != nil {
			lines := append([]string{"任务草稿：" + d.Title, d.State, d.Requirement, d.Notice}, d.Summary...)
			parts = append(parts, strings.Join(wecomNonEmpty(lines...), "\n"))
		}
		if r := v.AgentRun; r != nil {
			parts = append(parts, strings.Join(wecomNonEmpty("运行状态："+r.StatusText, r.Flow, r.Notice, r.Failure), "\n"))
		}
	}
	return strings.Join(wecomNonEmpty(parts...), "\n\n")
}

func wecomNonEmpty(lines ...string) []string {
	var out []string
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (a *Adapter) sendPlatformOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	if !a.reserveReadySend() {
		return imgateway.ErrIdentityUnverified
	}
	defer a.sends.Done()

	payload, err := a.authorizePlatformOutbox(ctx, outbox)
	if err != nil {
		return err
	}
	text := wecomOutboxText(outbox.Kind, payload)
	chatID, chatType := wecomOutboxTarget(payload)
	if text == "" || chatID == "" || len(text) > 20480 {
		return imgateway.ErrInvalid
	}
	body := wecomSendMarkdownBody{ChatID: chatID, ChatType: chatType, MsgType: "markdown", Markdown: wecomMarkdownContent{Content: text}}
	_, err = a.requestWithReceipt(ctx, "aibot_send_msg", body)
	return err
}

func (a *Adapter) reserveReadySend() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.ready || a.closed {
		return false
	}
	a.sends.Add(1)
	return true
}

func (a *Adapter) authorizePlatformOutbox(ctx context.Context, outbox imgateway.Outbox) (imgateway.OutboxPayload, error) {
	var payload imgateway.OutboxPayload
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil {
		return payload, err
	}
	if strings.TrimSpace(payload.Provider) != "wecom" || strings.TrimSpace(payload.TenantID) != a.cfg.TenantID {
		return payload, imgateway.ErrInvalid
	}
	if a.cfg.AuthorizeDelivery == nil {
		return payload, imgateway.ErrForbidden
	}
	if err := a.cfg.AuthorizeDelivery(ctx, outbox); err != nil {
		return payload, err
	}
	return payload, nil
}

func wecomOutboxText(kind string, payload imgateway.OutboxPayload) string {
	switch kind {
	case imgateway.OutboxKindTurnAccepted:
		return "已收到，正在处理。"
	case imgateway.OutboxKindProgress:
		if payload.Card == nil {
			return ""
		}
		return strings.Join(wecomNonEmpty("状态："+payload.Card.TurnStatus, payload.Card.Answer, payload.Card.FailureText, payload.Card.CurrentTool), "\n")
	case imgateway.OutboxKindFlowCompleted, imgateway.OutboxKindAssistantReply, imgateway.OutboxKindTurnFailed, imgateway.OutboxKindTurnRejected:
		return strings.TrimSpace(payload.Text)
	default:
		return ""
	}
}

func wecomOutboxTarget(payload imgateway.OutboxPayload) (string, int) {
	if userID := strings.TrimSpace(payload.ExternalUserID); userID != "" {
		return userID, 1
	}
	chatID := strings.TrimSpace(payload.ExternalChatID)
	if chatID == "" {
		return "", 0
	}
	return chatID, 2
}

// SendAppDirectMarkdownByUserID 通过企业微信自建应用消息 API 向指定 userid 发送主动 Markdown 私聊。
func SendAppDirectMarkdownByUserID(ctx context.Context, corpID, agentID, corpSecret, userID, markdown string) error {
	return sendAppDirectMarkdownWithBase(ctx, defaultWeComAPIBase, safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true), corpID, agentID, corpSecret, userID, markdown)
}

type wecomAppTarget struct {
	corpID, secret, userID, markdown, base string
	agentID                                int
}

func parseWeComAppTarget(apiBase, corpID, agentID, corpSecret, userID, markdown string) (wecomAppTarget, error) {
	t := wecomAppTarget{
		corpID:   strings.TrimSpace(corpID),
		secret:   strings.TrimSpace(corpSecret),
		userID:   strings.TrimSpace(userID),
		markdown: strings.TrimSpace(markdown),
		base:     strings.TrimRight(strings.TrimSpace(apiBase), "/"),
	}
	aid, err := strconv.Atoi(strings.TrimSpace(agentID))
	if t.corpID == "" || err != nil || aid <= 0 || t.secret == "" || t.userID == "" || t.markdown == "" {
		return wecomAppTarget{}, imgateway.ErrInvalid
	}
	t.agentID = aid
	if t.base == "" {
		t.base = defaultWeComAPIBase
	}
	return t, nil
}

func sendAppDirectMarkdownWithBase(ctx context.Context, apiBase string, client *http.Client, corpID, agentID, corpSecret, userID, markdown string) error {
	target, err := parseWeComAppTarget(apiBase, corpID, agentID, corpSecret, userID, markdown)
	if err != nil {
		return err
	}
	if client == nil {
		client = safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true)
	}
	token, err := fetchWeComAppToken(ctx, client, target.base, target.corpID, target.secret)
	if err != nil {
		return err
	}
	reqBody, err := json.Marshal(struct {
		ToUser   string               `json:"touser"`
		MsgType  string               `json:"msgtype"`
		AgentID  int                  `json:"agentid"`
		Markdown wecomMarkdownContent `json:"markdown"`
	}{ToUser: target.userID, MsgType: "markdown", AgentID: target.agentID, Markdown: wecomMarkdownContent{Content: target.markdown}})
	if err != nil {
		return imgateway.ErrInvalid
	}
	endpoint := target.base + "/cgi-bin/message/send?" + url.Values{"access_token": {token}}.Encode()
	var out struct {
		ErrCode int `json:"errcode"`
	}
	if err := doWeComAppJSON(ctx, client, http.MethodPost, endpoint, reqBody, &out); err != nil {
		return err
	}
	if out.ErrCode != 0 {
		return imgateway.ErrUnavailable
	}
	return nil
}

func fetchWeComAppToken(ctx context.Context, client *http.Client, base, corpID, corpSecret string) (string, error) {
	endpoint := base + "/cgi-bin/gettoken?" + url.Values{"corpid": {corpID}, "corpsecret": {corpSecret}}.Encode()
	var out struct {
		ErrCode     int    `json:"errcode"`
		AccessToken string `json:"access_token"`
	}
	if err := doWeComAppJSON(ctx, client, http.MethodGet, endpoint, nil, &out); err != nil {
		return "", err
	}
	if out.ErrCode != 0 || strings.TrimSpace(out.AccessToken) == "" {
		return "", imgateway.ErrUnavailable
	}
	return strings.TrimSpace(out.AccessToken), nil
}

func doWeComAppJSON(ctx context.Context, client *http.Client, method, endpoint string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return imgateway.ErrInvalid
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return imgateway.ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := safeio.ReadAllLimit(resp.Body, 256*1024)
	if err != nil || resp.StatusCode != http.StatusOK || json.Unmarshal(raw, out) != nil {
		return imgateway.ErrUnavailable
	}
	return nil
}
