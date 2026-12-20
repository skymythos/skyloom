package lark

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// renderAssistantTurnCard 让正文始终占首位；等待确认时才追加可回调按钮。
// 未报告的统计展示“未上报”，不把缺失值变成零；容量不足只缩短附加信息。
func renderAssistantTurnCard(reply imgateway.Reply) (string, error) {
	if err := validateAssistantDelivery(reply, replyDelivery{}); err != nil {
		return "", err
	}
	for _, budget := range []int{2048, 512, 128} {
		for _, copyBudget := range assistantCopyBudgets(reply) {
			elements := assistantTurnElements(reply, budget, copyBudget)
			card := map[string]any{"schema": "2.0", "config": map[string]any{"update_multi": true, "streaming_mode": reply.Streaming}, "body": map[string]any{"elements": elements}}
			raw, err := json.Marshal(card)
			if err == nil && len(raw) <= platformCardLimitBytes {
				return string(raw), nil
			}
		}
	}
	return "", imgateway.ErrInvalid
}

func assistantTurnElements(reply imgateway.Reply, budget, copyBudget int) []any {
	view := assistantTurn(reply)
	elements := []any{map[string]any{"tag": "markdown", "element_id": platformCardContentElementID, "content": platformCardVisibleText(reply.Text)}}
	if view.State == "confirmation_required" && !reply.Streaming {
		elements = append(elements, assistantConfirmationElements(reply.ID, *view, budget)...)
	}
	insights := view.Insights
	if insights == nil {
		insights = &imgateway.AssistantInsights{}
	}
	elements = append(elements,
		assistantPanel("assistant_execution", assistantExecutionTitle(insights), assistantExecutionText(view.State, insights, budget)),
		assistantPanel("assistant_context", assistantContextTitle(insights.Context), assistantContextText(insights.Context, budget)),
		assistantPanel("assistant_usage", assistantUsageTitle(insights), assistantUsageText(insights)),
	)
	if assistantAnswerActions(reply) {
		canRegenerate := reply.View.Answer == nil || reply.View.Answer.CanRegenerate
		elements = append(elements, platformAnswerElements(reply.ID, reply.Text, copyBudget, canRegenerate)...)
	}
	return elements
}

func assistantAnswerActions(reply imgateway.Reply) bool {
	return !reply.Streaming && reply.AnswerActions && strings.TrimSpace(reply.ID) != "" && assistantTurn(reply).State == "completed"
}

func assistantCopyBudgets(reply imgateway.Reply) []int {
	if assistantAnswerActions(reply) {
		return []int{-1, 2048, 1024, 512, 0}
	}
	return []int{-1}
}

func assistantConfirmationElements(replyID string, view imgateway.AssistantTurnView, budget int) []any {
	confirmation := view.Confirmation
	text := "**需要你的确认**\n" + assistantSafePreview(confirmation.Summary, budget)
	return []any{markdownElement(text), map[string]any{"tag": "column_set", "columns": []any{
		actionColumn("确认执行", "primary", controlValue(replyID, "assistant_confirm", view.Version, confirmation.ID, 0)),
		actionColumn("取消", "default", controlValue(replyID, "assistant_cancel", view.Version, confirmation.ID, 0)),
	}}}
}

func assistantPanel(id, title, text string) map[string]any {
	return map[string]any{
		"tag": "collapsible_panel", "element_id": id, "expanded": false,
		"header":   map[string]any{"title": map[string]any{"tag": "plain_text", "content": title}},
		"elements": []any{markdownElement(text)},
	}
}

func assistantExecutionText(state string, insights *imgateway.AssistantInsights, budget int) string {
	lines := []string{"状态：" + assistantStateLabel(state), "模型：" + assistantReportedText(insights.Model, budget)}
	lines = append(lines, "本轮耗时："+assistantDuration(insights.ElapsedMillis), "模型耗时："+assistantDuration(insights.ModelMillis), "工具耗时："+assistantDuration(insights.ToolMillis))
	lines = append(lines, "思考摘要："+assistantReportedText(insights.ThinkingSummary, budget))
	if len(insights.Activities) == 0 {
		lines = append(lines, "工具与 Skill：未上报")
	}
	for _, activity := range insights.Activities[:min(len(insights.Activities), 12)] {
		name := assistantReportedText(activity.Name, 128)
		lines = append(lines, name+" · "+assistantSafePreview(activity.Kind, 32)+" · "+assistantActivityState(activity.State)+" · "+assistantDuration(activity.ElapsedMillis))
	}
	if len(insights.Activities) > 12 {
		lines = append(lines, fmt.Sprintf("另有 %d 项活动未展开", len(insights.Activities)-12))
	}
	return platformCopyPreview(strings.Join(lines, "\n"), budget)
}

func assistantContextText(usage *imgateway.AssistantContextUsage, budget int) string {
	if usage == nil {
		return "上下文占用：未上报\n上下文容量：未上报\n上下文占用比例：未上报\n组成分类：未上报"
	}
	lines := []string{"上下文占用：" + assistantCount(usage.UsedTokens), "上下文容量：" + assistantCount(usage.CapacityTokens)}
	lines = append(lines, "上下文占用比例："+assistantRatio(usage.UsedTokens, usage.CapacityTokens))
	if usage.Estimated {
		lines = append(lines, "占用为估算值")
	}
	if len(usage.Breakdown) == 0 {
		lines = append(lines, "组成分类：未上报")
	}
	for _, bucket := range usage.Breakdown[:min(len(usage.Breakdown), 12)] {
		lines = append(lines, assistantSafePreview(bucket.Name, 128)+fmt.Sprintf("：%d Token", bucket.Tokens))
	}
	return platformCopyPreview(strings.Join(lines, "\n"), budget)
}

func assistantUsageText(insights *imgateway.AssistantInsights) string {
	tokens := insights.Tokens
	if tokens == nil {
		tokens = &imgateway.AssistantTokenUsage{}
	}
	calls := "未上报"
	if insights.ModelCalls > 0 {
		calls = fmt.Sprint(insights.ModelCalls)
	}
	lines := []string{"模型调用：" + calls,
		"输入（含缓存）：" + assistantCount(tokens.Input), "输出（含推理）：" + assistantCount(tokens.Output),
		"推理：" + assistantCount(tokens.Reasoning), "缓存读取：" + assistantCount(tokens.CacheRead), "缓存写入：" + assistantCount(tokens.CacheWrite),
	}
	lines = append(lines, "缓存命中率："+assistantRatio(tokens.CacheRead, tokens.Input))
	return strings.Join(append(lines, "费用（目录估算）："+assistantCostText(insights)), "\n")
}

func assistantCostText(insights *imgateway.AssistantInsights) string {
	cost := "未上报"
	if insights.Cost != nil && insights.Cost.HasAmount() {
		cost = fmt.Sprintf("USD %.6f", insights.Cost.TotalUSD)
		if insights.Cost.TotalUSD > 0 && insights.Cost.TotalUSD < 0.000001 {
			cost = fmt.Sprintf("USD %.6g", insights.Cost.TotalUSD)
		}
		if insights.Cost.Status == "partial" {
			cost += "（仅已定价部分）"
		}
	}
	return cost
}

func assistantExecutionTitle(insights *imgateway.AssistantInsights) string {
	if insights.ElapsedMillis == nil {
		return "执行过程"
	}
	return "执行过程 · " + assistantDuration(insights.ElapsedMillis)
}

func assistantContextTitle(usage *imgateway.AssistantContextUsage) string {
	if usage == nil || usage.UsedTokens == nil {
		return "上下文"
	}
	title := fmt.Sprintf("上下文 · %d Token", *usage.UsedTokens)
	if usage.CapacityTokens != nil {
		title = fmt.Sprintf("上下文 · %d / %d Token", *usage.UsedTokens, *usage.CapacityTokens)
		if *usage.CapacityTokens > 0 {
			title += " · " + assistantRatio(usage.UsedTokens, usage.CapacityTokens)
		}
	}
	return title
}

func assistantUsageTitle(insights *imgateway.AssistantInsights) string {
	parts := []string{"用量与费用"}
	if tokens := insights.Tokens; tokens != nil {
		if tokens.Input != nil {
			parts = append(parts, fmt.Sprintf("输入 %d", *tokens.Input))
		}
		if tokens.Output != nil {
			parts = append(parts, fmt.Sprintf("输出 %d", *tokens.Output))
		}
	}
	if insights.Cost != nil && insights.Cost.HasAmount() {
		parts = append(parts, "目录估算 "+assistantCostText(insights))
	}
	return strings.Join(parts, " · ")
}

// assistantRatio 只在两个观测值均存在且分母为正时计算；缓存已含输入，直接 read/input。
func assistantRatio(numerator, denominator *int64) string {
	if numerator == nil || denominator == nil || *denominator <= 0 {
		return "未上报"
	}
	return fmt.Sprintf("%.4g%%", float64(*numerator)/float64(*denominator)*100)
}

func assistantActivityState(state string) string {
	labels := map[string]string{"started": "执行中", "completed": "已完成", "failed": "失败", "awaiting_confirmation": "待确认", "accepted": "已受理", "rejected": "已拒绝", "unknown": "结果未确认"}
	if label, ok := labels[state]; ok {
		return label
	}
	return assistantReportedText(state, 64)
}

func assistantStateLabel(state string) string {
	labels := map[string]string{"running": "生成中", "confirmation_required": "等待确认", "executing": "执行中", "reporting": "整理结果", "unknown": "结果待确认", "completed": "已完成", "cancelled": "已取消", "failed": "执行失败"}
	return labels[state]
}

func assistantReportedText(value string, budget int) string {
	if strings.TrimSpace(value) == "" {
		return "未上报"
	}
	return assistantSafePreview(value, budget)
}

func assistantSafePreview(value string, budget int) string {
	return escapeCardText(platformCopyPreview(value, budget))
}

func assistantCount(value *int64) string {
	if value == nil {
		return "未上报"
	}
	return fmt.Sprintf("%d Token", *value)
}

func assistantDuration(value *int64) string {
	if value == nil {
		return "未上报"
	}
	return fmt.Sprintf("%.2f 秒", float64(*value)/1000)
}
