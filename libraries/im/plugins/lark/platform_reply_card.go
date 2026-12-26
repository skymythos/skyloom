package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

const platformCardLimitBytes = 30 * 1024

// renderPlatformReply 保持流式正文的固定元素 ID；终态回答才开放回复操作。
// 飞书 input 独立提交会把正文放在 action.input_value，折叠面板不能嵌 form。
func renderPlatformReply(reply imgateway.Reply) (string, error) {
	if reply.Setup != nil {
		return renderRoleSetup(reply)
	}
	if reply.Interaction != nil {
		return renderInteractionCard(reply)
	}
	if reply.ScheduleProposal != nil {
		return renderScheduleProposalCard(reply)
	}
	if reply.View != nil {
		if reply.View.Assistant != nil {
			return renderAssistantTurnCard(reply)
		}
		if reply.View.Control != nil {
			return renderSessionControlCard(reply)
		}
		if reply.View.Question != nil {
			return renderUserQuestionCard(reply)
		}
		if render := stateCardRenderer(*reply.View); render != nil {
			return render(reply)
		}
	}
	text := platformCardVisibleText(reply.Text)
	if strings.TrimSpace(text) == "" && !reply.Streaming {
		return "", imgateway.ErrInvalid
	}
	copyBudgets := []int{-1}
	if !reply.Streaming && reply.AnswerActions && strings.TrimSpace(reply.ID) != "" {
		// 复制辅助区让位于回答正文；长 Markdown 围栏可能显著放大编码体积。
		copyBudgets = []int{-1, 2048, 1024, 512, 0}
	}
	for _, copyBudget := range copyBudgets {
		elements := make([]any, 0, 5)
		if reply.View != nil && reply.View.Answer != nil {
			elements = append(elements, answerSummaryElement(*reply.View.Answer))
		}
		elements = append(elements, map[string]any{"tag": "markdown", "element_id": platformCardContentElementID, "content": text})
		if len(copyBudgets) > 1 {
			canRegenerate := reply.View == nil || reply.View.Answer == nil || reply.View.Answer.CanRegenerate
			elements = append(elements, platformAnswerElements(reply.ID, reply.Text, copyBudget, canRegenerate)...)
		}
		card := map[string]any{
			"schema": "2.0",
			"config": map[string]any{"update_multi": true, "streaming_mode": reply.Streaming},
			"body":   map[string]any{"elements": elements},
		}
		raw, err := json.Marshal(card)
		if err != nil {
			return "", imgateway.ErrInvalid
		}
		if len(raw) <= platformCardLimitBytes {
			return string(raw), nil
		}
	}
	return "", imgateway.ErrInvalid
}

func platformAnswerElements(replyID, fullText string, copyBudget int, canRegenerate bool) []any {
	regenerate := actionButton("重新回答", "default", map[string]any{"action": "reply_regenerate", "replyId": replyID})
	regenerate["confirm"] = map[string]any{
		"title": map[string]any{"tag": "plain_text", "content": "重新回答？"},
		"text":  map[string]any{"tag": "plain_text", "content": "将基于原问题重新生成一条回答。"},
	}
	followup := map[string]any{
		"tag": "collapsible_panel", "element_id": "reply_followup_panel", "expanded": false,
		"header": map[string]any{"title": map[string]any{"tag": "plain_text", "content": "继续追问"}},
		"elements": []any{map[string]any{
			"tag": "input", "element_id": "reply_followup_input", "input_type": "multiline_text",
			"rows": 3, "max_length": 1000, "width": "fill",
			"placeholder": map[string]any{"tag": "plain_text", "content": "输入追问，点击输入框内的提交图标"},
			"behaviors":   []any{map[string]any{"type": "callback", "value": map[string]any{"action": "reply_followup", "replyId": replyID}}},
		}},
	}
	copyText := fullText
	if copyBudget < 0 {
		if encoded, _ := json.Marshal(copyText); len(encoded) > 11*1024 {
			copyBudget = 2048
		}
	}
	if copyBudget >= 0 {
		copyText = platformCopyPreview(fullText, copyBudget)
	}
	copyHint := "展开后选择文本，使用飞书的复制操作。"
	if copyText != fullText {
		if copyText == "" {
			copyHint = "请在上方回答中选择文本，使用飞书的复制操作。"
		} else {
			copyHint += " 此处仅展示部分原文预览。"
		}
		_, answerTruncated := truncatePlatformCardText(fullText)
		if answerTruncated {
			copyHint += " 完整 Markdown 文件会在回复完成后发送。"
		} else {
			copyHint += " 上方回答可选择复制完整内容。"
		}
	}
	copy := map[string]any{
		"tag": "collapsible_panel", "element_id": "reply_copy_panel", "expanded": false,
		"header":   map[string]any{"title": map[string]any{"tag": "plain_text", "content": "复制文本"}},
		"elements": []any{map[string]any{"tag": "markdown", "content": copyHint}},
	}
	if copyText != "" {
		copy["elements"] = append(copy["elements"].([]any), map[string]any{"tag": "markdown", "content": platformCopyCodeBlock(copyText)})
	}
	elements := make([]any, 0, 3)
	if canRegenerate {
		elements = append(elements, map[string]any{"tag": "column_set", "columns": []any{map[string]any{"tag": "column", "width": "weighted", "weight": 1, "elements": []any{regenerate}}}})
	}
	return append(elements, followup, copy)
}

func answerSummaryElement(answer imgateway.AnswerView) map[string]any {
	parts := make([]string, 0, 3)
	if agent := strings.TrimSpace(answer.Agent); agent != "" {
		parts = append(parts, "**"+escapeCardText(agent)+"**")
	}
	if model := strings.TrimSpace(answer.Model); model != "" {
		parts = append(parts, "模型："+escapeCardText(model))
	}
	if state := strings.TrimSpace(answer.State); state != "" {
		parts = append(parts, "状态："+escapeCardText(conversationStateLabel(state)))
	}
	return markdownElement(strings.Join(parts, " · "))
}

func platformCopyPreview(text string, limit int) string {
	if limit == 0 {
		return ""
	}
	runes := []rune(text)
	low, high := 0, len(runes)
	for low < high {
		mid := (low + high + 1) / 2
		encoded, _ := json.Marshal(string(runes[:mid]))
		if len(encoded) <= limit {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return string(runes[:low])
}

func platformCopyCodeBlock(text string) string {
	longest, current := 0, 0
	for _, character := range text {
		if character == '`' {
			current++
			if current > longest {
				longest = current
			}
		} else {
			current = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + "text\n" + text + "\n" + fence
}

type chatCardCreator interface {
	CreateCardInChat(context.Context, string, string, string) (string, error)
}

type larkChatCardCreator struct{ client *lark.Client }

func (creator larkChatCardCreator) CreateCardInChat(ctx context.Context, chat, card, uuid string) (string, error) {
	if creator.client == nil || chat == "" || card == "" || uuid == "" {
		return "", imgateway.ErrInvalid
	}
	response, err := creator.client.Im.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().ReceiveIdType("chat_id").Body(larkim.NewCreateMessageReqBodyBuilder().ReceiveId(chat).MsgType("interactive").Content(card).Uuid(uuid).Build()).Build())
	if err != nil {
		return "", err
	}
	if !response.Success() || response.Data == nil || response.Data.MessageId == nil || strings.TrimSpace(*response.Data.MessageId) == "" {
		return "", fmt.Errorf("create Lark progress card: code %d", response.Code)
	}
	return *response.Data.MessageId, nil
}

func isCardKitPermissionError(err error) bool {
	var ckErr larkCardKitError
	return errors.As(err, &ckErr) && ckErr.operation == "create" && ckErr.code == 99991672
}

func buildStaticDelivery(delivery replyDelivery, reply imgateway.Reply, card, hash string) replyDelivery {
	next := delivery
	next.Pending = nil
	next.StaticCard = true
	next.Closed = true
	next.Mutable = true
	next.CardHash = hash
	if view := assistantTurn(reply); view != nil {
		next.AssistantTurnID = view.TurnID
		next.AssistantState = view.State
		next.AssistantVersion = view.Version
		next.AssistantText = assistantCardText(card)
	}
	return next
}
