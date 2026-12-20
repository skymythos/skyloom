package agentconversation

import (
	"strings"
	"unicode/utf8"
)

const threadSummaryPrompt = `Thread 交付汇报：完整分析、代码证据和报告保留在当前 Thread 或交付文件中。最终回答以独立的“## Summary”段落开头，用 1～3 个简短要点写结论、验证边界，以及阻塞或需要用户决定的事项，总计不超过 400 个字符；不要复制报告目录、代码位置清单或执行日志。需要展开时另起“## Details”段落。只有 Summary 会作为项目主会话的交付摘要，详情仍可在当前 Thread 查看；执行结束不等于验收通过、已合入或已发布。`

// threadReceiptSummary 只投递独立短摘要，不能把长报告前缀冒充 Summary。
// “## Summary\n可行\n## Details\n完整报告”返回“可行”；旧版短回复原样保留，
// 缺失或超长摘要返回真实状态提示。完整正文在消息与交付中保留，不修改验收证据。
// 待输入不是终态交付，保留原问题，避免摘要化吞掉用户必须回答的信息。
func threadReceiptSummary(kind, text string) string {
	if kind == "input_required" {
		return boundedReceiptText(text, "\n[完整问题请到对应 Thread 查看]")
	}
	summary := extractDeliverySummary(text)
	if summary != "" {
		return summary
	}
	if kind == "completed" {
		return "本轮执行已结束，尚未单独提供简短结论；完整交付请到对应 Thread 查看。执行结束不代表验收通过。"
	}
	return "本轮执行失败或已停止；原因和完整执行记录请到对应 Thread 查看。"
}

// threadDeliverySummary 从交付回复中提取简短结论摘要，优先读取独立 ## Summary 段落，
// 缺省时回退到跳过代码块的首段文本并安全截断到 400 字符。
func threadDeliverySummary(text string) string {
	if summary := extractDeliverySummary(text); summary != "" {
		return summary
	}
	normalized := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if body, ok := extractSummarySection(normalized); ok {
		if body == "" || strings.Contains(body, "```") {
			return ""
		}
		return truncateRunes(body, 400)
	}
	normalized = stripTrailingTaskStatus(normalized)
	if normalized == "" || strings.HasPrefix(normalized, "```") {
		return ""
	}
	paragraph, _, _ := strings.Cut(normalized, "\n\n")
	paragraph = strings.TrimSpace(paragraph)
	if paragraph == "" || strings.Contains(paragraph, "```") {
		return ""
	}
	return truncateRunes(paragraph, 400)
}

func extractDeliverySummary(text string) string {
	normalized := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if body, ok := extractSummarySection(normalized); ok {
		if body != "" && utf8.RuneCountInString(body) <= 400 && !strings.Contains(body, "```") {
			return body
		}
		return ""
	}
	summary := stripTrailingTaskStatus(normalized)
	if summary != "" && utf8.RuneCountInString(summary) <= 400 && !strings.Contains(summary, "```") {
		return summary
	}
	return ""
}

func extractSummarySection(normalized string) (string, bool) {
	start, ok := findLastSummaryBodyStart(normalized)
	if !ok {
		return "", false
	}
	end := findNextSectionHeading(normalized, start)
	return strings.TrimSpace(normalized[start:end]), true
}

func findLastSummaryBodyStart(text string) (int, bool) {
	const heading = "## Summary"
	inCode := false
	lastStart := -1
	for i := 0; i < len(text); {
		if strings.HasPrefix(text[i:], "```") {
			inCode = !inCode
			i += 3
			continue
		}
		if !inCode && strings.HasPrefix(text[i:], heading) && (i == 0 || text[i-1] != '#') {
			if bodyStart, ok := summaryHeadingBodyStart(text, i+len(heading)); ok {
				lastStart = bodyStart
				i = bodyStart
				continue
			}
		}
		i++
	}
	return lastStart, lastStart >= 0
}

func summaryHeadingBodyStart(text string, pos int) (int, bool) {
	for pos < len(text) && (text[pos] == ' ' || text[pos] == '\t') {
		pos++
	}
	if pos == len(text) {
		return pos, true
	}
	if text[pos] == '\n' {
		return pos + 1, true
	}
	return 0, false
}

func findNextSectionHeading(text string, start int) int {
	inCode := false
	for j := start; j < len(text); {
		if strings.HasPrefix(text[j:], "```") {
			inCode = !inCode
			j += 3
			continue
		}
		if !inCode && isSectionHeadingBoundary(text, start, j) {
			return j
		}
		j++
	}
	return len(text)
}

func isSectionHeadingBoundary(text string, start, idx int) bool {
	return (idx == start && strings.HasPrefix(text[idx:], "## ")) || strings.HasPrefix(text[idx:], "\n## ")
}

func stripTrailingTaskStatus(normalized string) string {
	const marker = "## Task status"
	inCode := false
	lastIdx := -1
	for i := 0; i < len(normalized); {
		if strings.HasPrefix(normalized[i:], "```") {
			inCode = !inCode
			i += 3
			continue
		}
		if !inCode && strings.HasPrefix(normalized[i:], marker) && (i == 0 || normalized[i-1] == '\n') {
			if _, ok := summaryHeadingBodyStart(normalized, i+len(marker)); ok {
				lastIdx = i
			}
		}
		i++
	}
	if lastIdx < 0 {
		return normalized
	}
	return strings.TrimSpace(normalized[:lastIdx])
}

func truncateRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}
