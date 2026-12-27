package dingtalk

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// 本地回复上限沿用既有容量。整条正文超限时拒绝投递，避免把部分报告标记为已交付。
const maxReplyRunes = 20000

type delivery struct {
	ReplyID          string             `json:"replyId"`
	Chat             string             `json:"chat"`
	ChatType         imgateway.ChatType `json:"chatType"`
	ProcessKey       string             `json:"processQueryKey,omitempty"`
	OutTrackID       string             `json:"outTrackId,omitempty"`
	CardCreated      bool               `json:"cardCreated,omitempty"`
	FallbackMarkdown bool               `json:"fallbackMarkdown,omitempty"`
	AssistantVersion uint64             `json:"assistantVersion,omitempty"`
	AssistantState   string             `json:"assistantState,omitempty"`
	Revision         int64              `json:"revision"`
	Pending          bool               `json:"pending,omitempty"`
}

// SendBotReply 使用冻结目标主动投递；平台模式支持全部视图与卡片回执，
// 角色模式保持原有 AI 互动卡片与单次投递语义。
func (a *Adapter) SendBotReply(ctx context.Context, reply imgateway.Reply) error {
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	if !a.ownsReply(reply) {
		return imgateway.ErrForbidden
	}
	if a.cfg.RoleIngress.IsZero() {
		return a.sendPlatformReply(ctx, reply)
	}
	if reply.ScheduleProposal != nil && !reply.Threaded {
		return a.sendScheduleProposalReply(ctx, reply)
	}
	if reply.View != nil && reply.View.Assistant != nil && !reply.Threaded {
		return a.sendAssistantReply(ctx, reply)
	}
	text, err := validateReply(reply)
	if err != nil {
		return err
	}
	if len(reply.Delivery) > 0 {
		return a.replayDelivery(ctx, reply)
	}
	checkpoint := delivery{ReplyID: reply.ID, Chat: reply.ChatID, ChatType: reply.ChatType, Revision: reply.Revision, Pending: true}
	reply.ExternalMessageID, reply.DeliveryReceiptID = "", ""
	if err := a.saveDelivery(ctx, reply, checkpoint); err != nil {
		return err
	}
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	receipt, err := a.sendMessage(ctx, reply, text)
	if err != nil {
		return err
	}
	checkpoint.Pending, checkpoint.ProcessKey = false, receipt
	reply.DeliveryReceiptID = receipt
	return a.saveDelivery(ctx, reply, checkpoint)
}

func (a *Adapter) ownsReply(reply imgateway.Reply) bool {
	return reply.RoleIngress() == a.cfg.RoleIngress && reply.Provider == "dingtalk" && reply.TenantID == a.cfg.TenantID
}

// saveDelivery 先保存 pending 再发送；进程中断或发送结果未知时禁止重发。
func (a *Adapter) saveDelivery(ctx context.Context, reply imgateway.Reply, checkpoint delivery) error {
	raw, err := json.Marshal(checkpoint)
	if err != nil {
		return imgateway.ErrInvalid
	}
	return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, raw)
}

func validateReply(reply imgateway.Reply) (string, error) {
	if reply.ID == "" || reply.ChatID == "" || reply.Threaded || reply.Streaming {
		return "", imgateway.ErrInvalid
	}
	text, err := replyText(reply)
	if err != nil || utf8.RuneCountInString(text) > maxReplyRunes {
		return "", imgateway.ErrInvalid
	}
	if reply.ChatType != imgateway.ChatTypeGroup && reply.ChatType != imgateway.ChatTypeDirect {
		return "", imgateway.ErrInvalid
	}
	return text, nil
}

func (a *Adapter) replayDelivery(ctx context.Context, reply imgateway.Reply) error {
	var prev delivery
	if json.Unmarshal(reply.Delivery, &prev) != nil || prev.ReplyID != reply.ID || prev.Chat != reply.ChatID || prev.ChatType != reply.ChatType || prev.Revision != reply.Revision {
		return imgateway.ErrInvalid
	}
	if prev.Pending {
		return imgateway.ErrUnavailable
	}
	if prev.ProcessKey == "" {
		return imgateway.ErrInvalid
	}
	reply.DeliveryReceiptID = prev.ProcessKey
	return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, reply.Delivery)
}

func (a *Adapter) sendMessage(ctx context.Context, reply imgateway.Reply, text string) (string, error) {
	var access struct {
		Token string `json:"accessToken"`
	}
	if err := a.post(ctx, "/v1.0/oauth2/accessToken", "", map[string]string{"appKey": a.cfg.AppID, "appSecret": a.cfg.AppSecret}, &access); err != nil {
		return "", err
	}
	if access.Token == "" {
		return "", imgateway.ErrUnavailable
	}
	key, params := messageTemplate(reply, text)
	param, _ := json.Marshal(params)
	body := map[string]any{"robotCode": a.cfg.RobotCode, "msgKey": key, "msgParam": string(param)}
	path := "/v1.0/robot/groupMessages/send"
	if reply.ChatType == imgateway.ChatTypeDirect {
		path = "/v1.0/robot/oToMessages/batchSend"
		body["userIds"] = []string{reply.ChatID}
	} else {
		body["openConversationId"] = reply.ChatID
	}
	var receipt struct {
		ProcessKey string   `json:"processQueryKey"`
		Invalid    []string `json:"invalidStaffIdList"`
		Throttled  []string `json:"flowControlledStaffIdList"`
	}
	if err := a.post(ctx, path, access.Token, body, &receipt); err != nil {
		return "", err
	}
	if receipt.ProcessKey == "" || len(receipt.Invalid) != 0 || len(receipt.Throttled) != 0 {
		return "", imgateway.ErrUnavailable
	}
	return receipt.ProcessKey, nil
}

// 钉钉主动发送接口以 JSON 字符串承载模板参数。工作选择用纯文本保留可复制的命令，
// 其余回复用 Markdown 保留完整正文，例如 "## 结论\n- 完成" 原样进入 text。
func messageTemplate(reply imgateway.Reply, text string) (string, map[string]string) {
	if reply.PlainText || reply.Setup != nil {
		return "sampleText", map[string]string{"content": text}
	}
	return "sampleMarkdown", map[string]string{"title": "SkyMythos", "text": text}
}

// replyText 只降级无需交互的运行摘要；不能丢失等待用户操作的状态。
func replyText(reply imgateway.Reply) (string, error) {
	if reply.Interaction != nil || reply.AnswerActions || (reply.Setup != nil && reply.View != nil) {
		return "", imgateway.ErrInvalid
	}
	text := strings.TrimSpace(reply.Text)
	if reply.Setup != nil {
		setup, err := imgateway.RenderRoleSetupText(reply.Setup)
		if err != nil {
			return "", err
		}
		text = strings.TrimSpace(text + "\n\n" + setup)
	}
	if reply.View != nil {
		var err error
		text, err = renderAgentRun(text, reply.View)
		if err != nil {
			return "", err
		}
	}
	if text == "" {
		return "", imgateway.ErrInvalid
	}
	return text, nil
}

func renderAgentRun(text string, view *imgateway.ConversationView) (string, error) {
	if view.Control != nil || view.Question != nil || view.TaskDraft != nil || view.Answer != nil || view.Assistant != nil || view.AgentRun == nil || len(view.AgentRun.Waits) != 0 {
		return "", imgateway.ErrInvalid
	}
	parts := []string{text, view.AgentRun.Flow, view.AgentRun.StatusText, view.AgentRun.Notice}
	var nonempty []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			nonempty = append(nonempty, part)
		}
	}
	return strings.Join(nonempty, "\n"), nil
}
