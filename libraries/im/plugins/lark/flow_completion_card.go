package lark

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type flowCardPoster interface {
	PostCard(context.Context, string, string, string, string) error
}

var flowMentionTagStart = regexp.MustCompile(`(?i)<(\s*/?\s*at)([\s/>])`)

// flowDisplayMarkdown 保留结果 Markdown，但不把模型或工具输出的标签变成原生提及通知。
func flowDisplayMarkdown(value string) string {
	return flowMentionTagStart.ReplaceAllString(value, "&lt;$1$2")
}

// postFlowCard 保留现有收件人与代次去重语义，只把完成通知改为渠道原生卡片。
func (a *SDKAdapter) postFlowCard(ctx context.Context, payload imgateway.OutboxPayload) error {
	view := payload.FlowCompletion
	if view == nil || view.RunID != payload.RunID {
		return imgateway.ErrInvalid
	}
	card, err := renderFlowCompletionCard(*view)
	if err != nil {
		return err
	}
	runKey := payload.RunID
	if payload.PlatformBotID != "" || payload.OriginMessageID != "" {
		runKey += fmt.Sprintf(":g%d", payload.ExecutionGeneration)
	}
	uuid := flowMessageUUID(payload.Provider, payload.TenantID, runKey)
	if payload.OriginMessageID != "" {
		if a.creator == nil {
			return imgateway.ErrInvalid
		}
		_, err = a.creator.CreateCard(ctx, payload.OriginMessageID, card, uuid)
		return err
	}
	poster, ok := a.flow.(flowCardPoster)
	receiveType, receiveID := flowReceive(payload)
	if !ok || receiveID == "" {
		return imgateway.ErrInvalid
	}
	return poster.PostCard(ctx, receiveType, receiveID, card, uuid)
}

// renderFlowCompletionCard 使用 Card JSON 2.0；长结果让位于统计和查看运行入口。
func renderFlowCompletionCard(view imgateway.FlowCompletionView) (string, error) {
	if view.RunID == "" || view.Title == "" || !flowCompletionStatus(view.Status) {
		return "", imgateway.ErrInvalid
	}
	for _, budget := range []int{platformCardTextLimitBytes, 12 * 1024, 4 * 1024, 512, 0} {
		title := platformCopyPreview(view.Title, 512)
		status := imgateway.RunStatusText(view.Status)
		card := map[string]any{
			"schema": "2.0",
			"config": map[string]any{"update_multi": true, "summary": map[string]string{"content": title + status}},
			"header": map[string]any{"template": agentRunTemplate(view.Status), "title": map[string]string{"tag": "plain_text", "content": title},
				"subtitle": map[string]string{"tag": "plain_text", "content": "状态：" + status}},
			"body": map[string]any{"elements": flowCompletionElements(view, budget)},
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

func flowCompletionStatus(status string) bool {
	return status == "succeeded" || status == "failed" || status == "canceled"
}

func flowCompletionElements(view imgateway.FlowCompletionView, budget int) []any {
	duration, cost := view.Duration, view.Cost
	if duration == "" {
		duration = "未记录"
	}
	if cost == "" {
		cost = "未记录"
	}
	elements := []any{map[string]any{"tag": "column_set", "columns": []any{
		flowMetricColumn("执行耗时", duration), flowMetricColumn("成本", cost),
	}}}
	if view.Status == "succeeded" {
		result := platformCopyPreview(view.Result, budget)
		if result != "" {
			elements = append(elements, markdownElement("**结果**\n"+flowDisplayMarkdown(result)))
		}
		if view.Truncated || result != view.Result {
			elements = append(elements, markdownElement("结果较长，卡片仅展示部分内容；完整结果请在控制台对应运行中查看。"))
		}
	} else if view.Status == "failed" && view.Failure != "" {
		elements = append(elements, markdownElement("失败原因："+flowDisplayMarkdown(escapeCardText(platformCopyPreview(view.Failure, 2048)))))
	}
	elements = append(elements, flowCompletionArtifacts(view.Artifacts)...)
	if validFlowCardURL(view.RunURL) {
		elements = append(elements, map[string]any{"tag": "button", "type": "primary",
			"text":      map[string]string{"tag": "plain_text", "content": "查看运行"},
			"behaviors": []any{map[string]string{"type": "open_url", "default_url": view.RunURL}},
		})
	}
	return elements
}

func flowMetricColumn(label, value string) map[string]any {
	return map[string]any{"tag": "column", "width": "weighted", "weight": 1,
		"elements": []any{markdownElement("**" + label + "**\n" + flowDisplayMarkdown(escapeCardText(value)))}}
}

func flowCompletionArtifacts(files []imgateway.FlowCompletionArtifact) []any {
	if len(files) == 0 {
		return nil
	}
	lines := []string{"**产物**"}
	for index, file := range files {
		if index == 10 {
			break
		}
		name := flowDisplayMarkdown(escapeCardText(platformCopyPreview(file.Name, 256)))
		if validFlowCardURL(file.URL) {
			name = "[" + name + "](" + file.URL + ")"
		}
		lines = append(lines, "- "+name)
	}
	return []any{markdownElement(strings.Join(lines, "\n"))}
}

func validFlowCardURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Host != "" && parsed.User == nil && (parsed.Scheme == "https" || parsed.Scheme == "http")
}
