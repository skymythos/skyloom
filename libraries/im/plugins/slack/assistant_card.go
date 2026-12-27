package slack

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const (
	slackSectionMaxRunes = 2800
	slackMaxTextBlocks   = 12
)

func renderReplyBlocks(reply imgateway.Reply) []any {
	if reply.Setup != nil {
		return setupBlocks(reply)
	}
	if reply.ScheduleProposal != nil {
		return scheduleProposalBlocks(reply)
	}
	if reply.View != nil && reply.View.Assistant != nil {
		return assistantBlocks(reply)
	}
	if reply.Interaction != nil {
		return interactionBlocks(reply.Interaction)
	}
	if reply.View != nil {
		return platformConversationBlocks(reply)
	}
	return nil
}

func platformConversationBlocks(reply imgateway.Reply) []any {
	v := reply.View
	if v.TaskDraft != nil {
		return taskDraftBlocks(reply.Text, v.TaskDraft)
	}
	if v.Question != nil {
		return questionBlocks(reply.Text, v.Question)
	}
	if v.AgentRun != nil {
		return agentRunBlocks(reply.Text, v.AgentRun)
	}
	return nil
}

func taskDraftBlocks(text string, d *imgateway.TaskDraftView) []any {
	header := strings.TrimSpace(d.Title)
	if header == "" {
		header = "任务草稿"
	}
	body := truncateRunes(strings.TrimSpace(strings.Join([]string{"*" + header + "*", d.Requirement, text, d.Notice}, "\n")), slackSectionMaxRunes)
	blocks := []any{slackSectionBlock(body)}
	if d.State == imgateway.TaskDraftConfirming || d.State == imgateway.TaskDraftEditing {
		confirmVal := marshalCardAction(imgateway.CardAction{Action: "task_draft", Control: &imgateway.ControlAction{DraftID: d.DraftID, Field: "confirm", Revision: d.Revision, ViewVersion: d.Version}})
		cancelVal := marshalCardAction(imgateway.CardAction{Action: "task_draft", Control: &imgateway.ControlAction{DraftID: d.DraftID, Field: "discard", Revision: d.Revision, ViewVersion: d.Version}})
		blocks = append(blocks, map[string]any{"type": "actions", "elements": []any{
			slackButton("fusion_role:task_draft:confirm", "确认创建", confirmVal, "primary"),
			slackButton("fusion_role:task_draft:discard", "取消", cancelVal, ""),
		}})
	}
	return blocks
}

func questionBlocks(text string, q *imgateway.UserQuestionView) []any {
	msg := truncateRunes(strings.TrimSpace(strings.Join([]string{text, q.Message}, "\n")), slackSectionMaxRunes)
	if msg == "" {
		msg = "请确认以下问题"
	}
	blocks := []any{slackSectionBlock(msg)}
	if q.CanDecline {
		val := marshalCardAction(imgateway.CardAction{Action: "question_decline", Control: &imgateway.ControlAction{QuestionID: q.ID, QuestionRevision: q.Revision}})
		blocks = append(blocks, map[string]any{"type": "actions", "elements": []any{
			slackButton("fusion_role:question:decline", "跳过此问题", val, ""),
		}})
	}
	blocks = append(blocks, slackContextBlock("请前往控制台回答此问题以继续执行。"))
	return blocks
}

func agentRunBlocks(text string, r *imgateway.AgentRunView) []any {
	parts := []string{text}
	if s := strings.TrimSpace(r.Flow); s != "" {
		parts = append(parts, "*"+s+"*")
	}
	if s := strings.TrimSpace(r.StatusText); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(r.Notice); s != "" {
		parts = append(parts, s)
	}
	body := truncateRunes(strings.TrimSpace(strings.Join(parts, "\n")), slackSectionMaxRunes)
	if body == "" {
		return nil
	}
	blocks := []any{slackSectionBlock(body)}
	if len(r.Waits) > 0 {
		blocks = append(blocks, slackContextBlock("有待处理的审批事项，请前往 Console 处理。"))
	}
	return blocks
}

func assistantBlocks(reply imgateway.Reply) []any {
	view := reply.View.Assistant
	text := strings.TrimSpace(reply.Text)
	if text == "" {
		text = "正在思考…"
	}
	blocks := splitSlackMarkdownBlocks(text)
	if ctxText := formatAssistantContext(view); ctxText != "" {
		blocks = append(blocks, slackContextBlock(ctxText))
	}
	if !reply.Streaming && view.State == "confirmation_required" && view.Confirmation != nil {
		blocks = append(blocks, assistantConfirmationBlocks(reply.ID, view)...)
	}
	if shouldShowRegenerate(reply, view) {
		blocks = append(blocks, assistantRegenerateBlock(reply.ID))
	}
	return blocks
}

func shouldShowRegenerate(reply imgateway.Reply, view *imgateway.AssistantTurnView) bool {
	if reply.Streaming || !reply.AnswerActions || view.State != "completed" {
		return false
	}
	return reply.View.Answer == nil || reply.View.Answer.CanRegenerate
}

func splitSlackMarkdownBlocks(text string) []any {
	chunks := chunkRunes(text, slackSectionMaxRunes, slackMaxTextBlocks)
	blocks := make([]any, 0, len(chunks))
	for _, chunk := range chunks {
		blocks = append(blocks, slackSectionBlock(chunk))
	}
	return blocks
}

func chunkRunes(text string, limit, maxChunks int) []string {
	runes := []rune(text)
	if len(runes) == 0 {
		return []string{"正在思考…"}
	}
	var chunks []string
	for len(runes) > 0 && len(chunks) < maxChunks {
		if len(runes) <= limit {
			chunks = append(chunks, string(runes))
			runes = nil
			break
		}
		cut := findChunkBreak(runes[:limit])
		chunks = append(chunks, string(runes[:cut]))
		runes = runes[cut:]
	}
	if len(runes) > 0 && len(chunks) > 0 {
		last := []rune(chunks[len(chunks)-1])
		suffix := []rune("\n…（内容较长，已截断）")
		if len(last)+len(suffix) > limit {
			last = last[:max(0, limit-len(suffix))]
		}
		chunks[len(chunks)-1] = string(last) + string(suffix)
	}
	return chunks
}

func findChunkBreak(window []rune) int {
	for i := len(window) - 1; i >= len(window)/2; i-- {
		if window[i] == '\n' {
			return i + 1
		}
	}
	return len(window)
}

func assistantConfirmationBlocks(replyID string, view *imgateway.AssistantTurnView) []any {
	conf := view.Confirmation
	summary := strings.TrimSpace(conf.Summary)
	if summary == "" {
		summary = "操作需要你的确认。"
	}
	summary = truncateRunes(summary, slackSectionMaxRunes-64)
	confirmVal := marshalCardAction(imgateway.CardAction{
		Action:  "assistant_confirm",
		ReplyID: replyID,
		Control: &imgateway.ControlAction{Value: conf.ID, Revision: view.Version},
	})
	cancelVal := marshalCardAction(imgateway.CardAction{
		Action:  "assistant_cancel",
		ReplyID: replyID,
		Control: &imgateway.ControlAction{Value: conf.ID, Revision: view.Version},
	})
	return []any{
		slackSectionBlock("*需要你的确认*\n" + summary),
		map[string]any{
			"type": "actions",
			"elements": []any{
				slackButton("fusion_role:assistant_confirm", "确认执行", confirmVal, "primary"),
				slackButton("fusion_role:assistant_cancel", "取消", cancelVal, ""),
			},
		},
	}
}

func assistantRegenerateBlock(replyID string) map[string]any {
	val := marshalCardAction(imgateway.CardAction{
		Action:  "reply_regenerate",
		ReplyID: replyID,
	})
	return map[string]any{
		"type":     "actions",
		"elements": []any{slackButton("fusion_role:reply_regenerate", "重新生成", val, "")},
	}
}

func interactionBlocks(v *imgateway.InteractionView) []any {
	parts := make([]string, 0, 3)
	if title := strings.TrimSpace(v.Title); title != "" {
		parts = append(parts, "*"+title+"*")
	}
	if state := strings.TrimSpace(v.State); state != "" {
		parts = append(parts, state)
	}
	if result := strings.TrimSpace(v.Result); result != "" {
		parts = append(parts, result)
	}
	var blocks []any
	if len(parts) > 0 {
		blocks = append(blocks, slackSectionBlock(truncateRunes(strings.Join(parts, "\n"), slackSectionMaxRunes)))
	}
	var elems []any
	for i, btn := range v.Actions {
		if btn.RequiresReason || strings.TrimSpace(btn.ActionToken) == "" {
			continue
		}
		val := marshalCardAction(imgateway.CardAction{
			Action:      "interaction",
			ActionToken: btn.ActionToken,
		})
		actionID := fmt.Sprintf("fusion_role:interaction:%d", i)
		elems = append(elems, slackButton(actionID, truncateRunes(btn.Label, 75), val, ""))
	}
	if len(elems) > 0 {
		blocks = append(blocks, map[string]any{"type": "actions", "elements": elems})
	}
	return blocks
}

func formatAssistantContext(view *imgateway.AssistantTurnView) string {
	parts := []string{assistantStateLabel(view.State)}
	ins := view.Insights
	if ins == nil {
		return strings.Join(parts, " · ")
	}
	if m := strings.TrimSpace(ins.Model); m != "" {
		parts = append(parts, m)
	}
	if ins.ElapsedMillis != nil {
		parts = append(parts, fmt.Sprintf("%.2fs", float64(*ins.ElapsedMillis)/1000))
	}
	if len(ins.Activities) > 0 {
		parts = append(parts, fmt.Sprintf("工具 %d", len(ins.Activities)))
	}
	if tokenText := formatAssistantTokens(ins); tokenText != "" {
		parts = append(parts, tokenText)
	}
	return strings.Join(parts, " · ")
}

func formatAssistantTokens(ins *imgateway.AssistantInsights) string {
	var parts []string
	if ins.Tokens != nil {
		if ins.Tokens.Input != nil {
			parts = append(parts, fmt.Sprintf("入 %d", *ins.Tokens.Input))
		}
		if ins.Tokens.Output != nil {
			parts = append(parts, fmt.Sprintf("出 %d", *ins.Tokens.Output))
		}
	}
	if ins.Cost != nil && ins.Cost.HasAmount() {
		parts = append(parts, fmt.Sprintf("$%.4f", ins.Cost.TotalUSD))
	}
	return strings.Join(parts, " / ")
}

func assistantStateLabel(state string) string {
	switch state {
	case "running":
		return "生成中"
	case "confirmation_required":
		return "等待确认"
	case "executing":
		return "执行中"
	case "reporting":
		return "整理结果"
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

func slackSectionBlock(text string) map[string]any {
	return map[string]any{
		"type": "section",
		"text": map[string]any{"type": "mrkdwn", "text": text},
	}
}

func slackContextBlock(text string) map[string]any {
	return map[string]any{
		"type":     "context",
		"elements": []any{map[string]any{"type": "mrkdwn", "text": text}},
	}
}

func slackButton(actionID, label, value, style string) map[string]any {
	btn := map[string]any{
		"type":      "button",
		"action_id": actionID,
		"text":      map[string]any{"type": "plain_text", "text": label},
		"value":     value,
	}
	if style != "" {
		btn["style"] = style
	}
	return btn
}

func marshalCardAction(a imgateway.CardAction) string {
	raw, _ := json.Marshal(a)
	return string(raw)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes-1]) + "…"
}

func scheduleProposalMeta(title, rawState string) (string, bool, bool) {
	base := strings.TrimSpace(title)
	if base == "" {
		base = "群定时任务变更提案"
	}
	switch strings.TrimSpace(rawState) {
	case "", "pending":
		return base + " · 待确认", true, true
	case "confirmed":
		return base + " · 已确认", false, true
	case "rejected":
		return base + " · 已拒绝", false, true
	case "expired":
		return base + " · 已过期", false, true
	default:
		return "", false, false
	}
}

func renderScheduleProposalText(reply imgateway.Reply) (string, error) {
	p := reply.ScheduleProposal
	if p == nil || reply.Streaming || reply.Setup != nil || reply.Interaction != nil || reply.View != nil {
		return "", imgateway.ErrInvalid
	}
	if strings.TrimSpace(p.ProposalID) == "" || strings.TrimSpace(reply.Text) == "" {
		return "", imgateway.ErrInvalid
	}
	header, _, ok := scheduleProposalMeta(p.Title, p.State)
	if !ok {
		return "", imgateway.ErrInvalid
	}
	return header + "\n" + strings.TrimSpace(reply.Text), nil
}

func scheduleProposalBlocks(reply imgateway.Reply) []any {
	p := reply.ScheduleProposal
	if p == nil {
		return nil
	}
	header, pending, ok := scheduleProposalMeta(p.Title, p.State)
	if !ok {
		return nil
	}
	body := truncateRunes("*"+header+"*\n"+strings.TrimSpace(reply.Text), slackSectionMaxRunes)
	blocks := []any{slackSectionBlock(body)}
	if !pending {
		return blocks
	}
	id := strings.TrimSpace(p.ProposalID)
	confirmVal := marshalCardAction(imgateway.CardAction{Action: "group_schedule_confirm", RequestID: id})
	rejectVal := marshalCardAction(imgateway.CardAction{Action: "group_schedule_reject", RequestID: id})
	return append(blocks, map[string]any{
		"type": "actions",
		"elements": []any{
			slackButton("fusion_role:group_schedule_confirm", "确认生效", confirmVal, "primary"),
			slackButton("fusion_role:group_schedule_reject", "拒绝", rejectVal, "danger"),
		},
	})
}
