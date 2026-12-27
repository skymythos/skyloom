package slack

import (
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// renderReply 只展示已授权的投影；通用动作未接回调，明确引导到 Console。
func renderReply(reply imgateway.Reply) (string, error) {
	if reply.ScheduleProposal != nil {
		return renderScheduleProposalText(reply)
	}
	if reply.Interaction != nil && reply.View != nil {
		return "", imgateway.ErrInvalid
	}
	parts := []string{reply.Text}
	if v := reply.Interaction; v != nil {
		parts = append(parts, v.Title, v.State, v.Result)
		if len(v.Actions) > 0 {
			parts = append(parts, "请在 Console 中处理此事项。")
		}
	}
	if v := reply.View; v != nil {
		if v.Assistant != nil {
			return renderAssistantNotification(reply.Text, v.Assistant), nil
		}
		parts = append(parts, conversationSummary(v)...)
	}
	if reply.AnswerActions {
		parts = append(parts, "请在 Console 中继续操作。")
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, "\n"), nil
}

func renderAssistantNotification(text string, a *imgateway.AssistantTurnView) string {
	parts := []string{strings.TrimSpace(text)}
	if strings.TrimSpace(a.State) != "" {
		parts = append(parts, "助手状态："+a.State)
	}
	if a.State == "confirmation_required" && a.Confirmation != nil {
		if s := strings.TrimSpace(a.Confirmation.Summary); s != "" {
			parts = append(parts, "需要确认："+s)
		}
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}

func conversationSummary(v *imgateway.ConversationView) []string {
	var parts []string
	if a := v.Assistant; a != nil {
		parts = append(parts, "助手状态："+a.State)
		if a.Confirmation != nil {
			parts = append(parts, a.Confirmation.Summary, "请在 Console 中确认。")
		}
	}
	if c := v.Control; c != nil {
		parts = append(parts, "会话："+c.Mode, c.Target, c.Notice, "请在 Console 中管理会话。")
	}
	if a := v.Answer; a != nil {
		parts = append(parts, "回答状态："+a.State, a.Agent, a.Model)
	}
	if q := v.Question; q != nil {
		parts = append(parts, "待回答："+q.Message, q.State, "请在 Console 中回答。")
	}
	if d := v.TaskDraft; d != nil {
		parts = append(parts, "任务草稿："+d.Title, d.State, d.Requirement, d.Notice)
		parts = append(parts, d.Summary...)
		parts = append(parts, "请在 Console 中处理任务草稿。")
	}
	if r := v.AgentRun; r != nil {
		parts = append(parts, "运行状态："+r.StatusText, r.Flow, r.Notice, r.Failure, "请在 Console 中查看运行详情。")
	}
	return parts
}
