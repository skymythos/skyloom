package wecom

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type delivery struct {
	ReplyID          string             `json:"replyId"`
	ChatID           string             `json:"chatId"`
	ChatType         imgateway.ChatType `json:"chatType"`
	Revision         int64              `json:"revision"`
	ReceiptID        string             `json:"receiptId,omitempty"`
	SetupTaskID      string             `json:"setupTaskId,omitempty"`
	StreamID         string             `json:"streamId,omitempty"`
	StreamFinished   bool               `json:"streamFinished,omitempty"`
	FallbackActive   bool               `json:"fallbackActive,omitempty"`
	AssistantVersion uint64             `json:"assistantVersion,omitempty"`
	AssistantState   string             `json:"assistantState,omitempty"`
	Pending          bool               `json:"pending"`
}

// SendBotReply 发送前持久化 pending；只有明确 ACK 才记录受理回执。
// 助手流式/交互卡片回合走原生流式回复与模板卡片；普通消息保持原有单次投递 semantics。
func (a *Adapter) SendBotReply(ctx context.Context, reply imgateway.Reply) error {
	a.mu.Lock()
	if !a.ready || a.closed {
		a.mu.Unlock()
		return imgateway.ErrIdentityUnverified
	}
	a.sends.Add(1)
	a.mu.Unlock()
	defer a.sends.Done()
	a.deliveryMu.Lock()
	defer a.deliveryMu.Unlock()
	if !a.isReplyOwner(reply) {
		return imgateway.ErrForbidden
	}
	if a.cfg.RoleIngress.IsZero() {
		return a.sendPlatformReply(ctx, reply)
	}
	if (reply.View != nil && reply.View.Assistant != nil) || reply.Interaction != nil || reply.ScheduleProposal != nil {
		return a.sendAssistantOrInteractionReply(ctx, reply)
	}
	text, err := replyText(reply)
	if err != nil {
		return err
	}
	chatType, err := validateTarget(reply, text)
	if err != nil {
		return err
	}
	receipt, err := alreadyDelivered(reply)
	if err != nil {
		return err
	}
	if receipt != "" {
		reply.DeliveryReceiptID, reply.ExternalMessageID = receipt, ""
		return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, reply.Delivery)
	}
	if err := a.savePending(ctx, reply); err != nil {
		return err
	}
	body, taskID := a.replyBody(reply, chatType, text)
	receipt, err = a.requestWithReceipt(ctx, "aibot_send_msg", body)
	if err != nil {
		return err
	}
	return a.saveConfirmed(ctx, reply, receipt, taskID)
}

func (a *Adapter) replyBody(reply imgateway.Reply, chatType int, text string) (map[string]any, string) {
	if a.cfg.RoleSetup != nil {
		if card := renderSetupCard(reply); card != nil {
			return map[string]any{"chatid": reply.ChatID, "chat_type": chatType, "msgtype": "template_card", "template_card": card}, card.TaskID
		}
	}
	return map[string]any{"chatid": reply.ChatID, "chat_type": chatType, "msgtype": "markdown", "markdown": map[string]string{"content": text}}, ""
}

func (a *Adapter) saveConfirmed(ctx context.Context, reply imgateway.Reply, receipt, taskID string) error {
	reply.DeliveryReceiptID, reply.ExternalMessageID = receipt, ""
	checkpoint, err := json.Marshal(delivery{ReplyID: reply.ID, ChatID: reply.ChatID, ChatType: reply.ChatType, Revision: reply.Revision, ReceiptID: receipt, SetupTaskID: taskID})
	if err != nil {
		return imgateway.ErrInvalid
	}
	return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, checkpoint)
}

func (a *Adapter) savePending(ctx context.Context, reply imgateway.Reply) error {
	checkpoint, err := json.Marshal(delivery{ReplyID: reply.ID, ChatID: reply.ChatID, ChatType: reply.ChatType, Revision: reply.Revision, Pending: true})
	if err != nil {
		return imgateway.ErrInvalid
	}
	reply.DeliveryReceiptID, reply.ExternalMessageID = "", ""
	return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, checkpoint)
}

func (a *Adapter) isReplyOwner(reply imgateway.Reply) bool {
	return reply.RoleIngress() == a.cfg.RoleIngress && reply.Provider == "wecom" && reply.TenantID == a.cfg.TenantID
}

func validateTarget(reply imgateway.Reply, text string) (int, error) {
	if reply.ID == "" || reply.ChatID == "" || reply.Threaded || len(text) > 20480 {
		return 0, imgateway.ErrInvalid
	}
	switch reply.ChatType {
	case imgateway.ChatTypeDirect:
		return 1, nil
	case imgateway.ChatTypeGroup:
		return 2, nil
	default:
		return 0, imgateway.ErrInvalid
	}
}

func alreadyDelivered(reply imgateway.Reply) (string, error) {
	if len(reply.Delivery) == 0 {
		return "", nil
	}
	var previous delivery
	if json.Unmarshal(reply.Delivery, &previous) != nil || previous.ReplyID != reply.ID || previous.ChatID != reply.ChatID || previous.ChatType != reply.ChatType || reply.Revision < previous.Revision {
		return "", imgateway.ErrInvalid
	}
	if previous.Pending || previous.ReceiptID == "" {
		return "", imgateway.ErrUnavailable
	}
	if reply.Revision == previous.Revision {
		return previous.ReceiptID, nil
	}
	return "", nil
}

func unsupportedView(v *imgateway.ConversationView) bool {
	return v.Control != nil || v.Question != nil || v.TaskDraft != nil || v.Answer != nil || v.Assistant != nil || v.AgentRun == nil || len(v.AgentRun.Waits) != 0
}

func appendSetup(text string, card *imgateway.RoleSetupCard) (string, error) {
	setup, err := imgateway.RenderRoleSetupText(card)
	if err != nil {
		return "", err
	}
	if text != "" {
		text += "\n\n"
	}
	return text + setup, nil
}

func agentRunSummary(text string, run *imgateway.AgentRunView) string {
	parts := []string{text, run.Flow, run.StatusText, run.Notice}
	var nonempty []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			nonempty = append(nonempty, strings.TrimSpace(part))
		}
	}
	return strings.Join(nonempty, "\n")
}

func replyText(reply imgateway.Reply) (string, error) {
	if reply.Interaction != nil || reply.AnswerActions || (reply.Setup != nil && reply.View != nil) {
		return "", imgateway.ErrInvalid
	}
	text := strings.TrimSpace(reply.Text)
	if reply.Setup != nil {
		var err error
		text, err = appendSetup(text, reply.Setup)
		if err != nil {
			return "", err
		}
	}
	if reply.View != nil {
		v := reply.View
		if unsupportedView(v) {
			return "", imgateway.ErrInvalid
		}
		text = agentRunSummary(text, v.AgentRun)
	}
	if text == "" {
		return "", imgateway.ErrInvalid
	}
	return text, nil
}
