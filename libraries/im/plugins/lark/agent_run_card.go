package lark

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// stateCardRenderer 返回自带状态的卡片（Task 草稿卡、运行卡）的渲染器；其他视图返回 nil。
func stateCardRenderer(view imgateway.ConversationView) func(imgateway.Reply) (string, error) {
	switch {
	case view.TaskDraft != nil:
		return renderTaskDraftCard
	case view.AgentRun != nil:
		return renderAgentRunCard
	}
	return nil
}

// conversationCardCount 统计一条回复中的会话卡片视图；一条回复最多承载一张。
func conversationCardCount(view *imgateway.ConversationView) int {
	if view == nil {
		return 0
	}
	count := 0
	for _, present := range []bool{view.Assistant != nil, view.Control != nil, view.Question != nil, view.TaskDraft != nil, view.AgentRun != nil} {
		if present {
			count++
		}
	}
	return count
}

// stateCardControlKey 报告自带状态的卡片回调可以携带的额外键：草稿卡带草稿 ID、卡片版本与字段，
// 运行卡只带卡片版本。
func stateCardControlKey(kind, key string) bool {
	if strings.HasPrefix(kind, "task_draft_") {
		return true
	}
	return strings.HasPrefix(kind, "agent_run_") && key == "viewVersion"
}

// renderAgentRunCard 渲染运行卡：状态、节点进度、待审批节点、失败原因和成功节点输出。
// 超出卡片容量时依次缩短输出预览，状态与按钮始终保留。
func renderAgentRunCard(reply imgateway.Reply) (string, error) {
	view := reply.View.AgentRun
	if view == nil || reply.ID == "" || view.RunID == "" || view.Version == 0 {
		return "", imgateway.ErrInvalid
	}
	var last error
	for _, budget := range []int{-1, 2000, 600, 0} {
		card, err := marshalAgentRunCard(*view, agentRunElements(reply.ID, *view, budget))
		if err == nil {
			return card, nil
		}
		last = err
	}
	return "", last
}

func marshalAgentRunCard(view imgateway.AgentRunView, elements []any) (string, error) {
	subtitle := fmt.Sprintf("%s · %s（修订 %d）", view.StatusText, view.Flow, view.Revision)
	card := map[string]any{
		"schema": "2.0",
		"config": map[string]any{"update_multi": true, "streaming_mode": false},
		"header": map[string]any{"template": agentRunTemplate(view.Status), "title": map[string]any{"tag": "plain_text", "content": "Automations运行"}, "subtitle": map[string]any{"tag": "plain_text", "content": subtitle}},
		"body":   map[string]any{"elements": elements},
	}
	raw, err := json.Marshal(card)
	if err != nil || len(raw) > platformCardLimitBytes {
		return "", imgateway.ErrInvalid
	}
	return string(raw), nil
}

func agentRunTemplate(status string) string {
	switch status {
	case "waiting":
		return "orange"
	case "succeeded":
		return "green"
	case "failed":
		return "red"
	case "canceled":
		return "grey"
	}
	return "wathet"
}

// agentRunElements 按状态组织卡面。outputBudget<0 表示不截断输出，0 表示不展示输出。
func agentRunElements(replyID string, view imgateway.AgentRunView, outputBudget int) []any {
	meta := "运行 `" + escapeCardText(view.RunID) + "`"
	if view.CreatedAt != "" {
		meta += " · 创建于 " + escapeCardText(view.CreatedAt)
	}
	if view.Trial {
		meta += " · 试运行"
	}
	elements := []any{markdownElement(meta)}
	if len(view.Nodes) > 0 {
		elements = append(elements, markdownElement(agentRunNodeLines(view.Nodes)))
	}
	elements = append(elements, agentRunWaitElements(replyID, view)...)
	if view.Failure != "" {
		elements = append(elements, markdownElement("**失败原因**："+escapeCardText(view.Failure)))
	}
	elements = append(elements, agentRunOutputElements(view.Outputs, outputBudget)...)
	if view.Notice != "" {
		elements = append(elements, markdownElement("提示："+escapeCardText(view.Notice)))
	}
	refresh := agentRunValue(replyID, imgateway.AgentRunRefresh, view.RunID, view.Version)
	return append(elements, map[string]any{"tag": "column_set", "columns": []any{actionColumn("刷新", "default", refresh)}})
}

func agentRunNodeLines(nodes []imgateway.AgentRunNodeView) string {
	lines := make([]string, 0, len(nodes)+1)
	lines = append(lines, "**节点**")
	for _, node := range nodes {
		line := "- " + escapeCardText(node.ID) + "：" + escapeCardText(node.StatusText)
		if node.Duration != "" {
			line += "（" + node.Duration + "）"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// agentRunWaitElements 为每个待审批节点给出审批区。拒绝会取消整个运行，所以带二次确认。
func agentRunWaitElements(replyID string, view imgateway.AgentRunView) []any {
	elements := make([]any, 0, len(view.Waits)*2)
	for _, wait := range view.Waits {
		elements = append(elements, markdownElement("**节点 "+escapeCardText(wait.NodeID)+" 等待审批**"))
		if !wait.CanDecide {
			elements = append(elements, markdownElement("你不是该节点的审批人，请等待审批人处理。"))
			continue
		}
		approve := actionColumn("批准", "primary", agentRunValue(replyID, imgateway.AgentRunApprove, wait.ID, view.Version))
		reject := actionColumn("拒绝", "danger", agentRunValue(replyID, imgateway.AgentRunReject, wait.ID, view.Version))
		reject["elements"].([]any)[0].(map[string]any)["confirm"] = map[string]any{
			"title": map[string]any{"tag": "plain_text", "content": "拒绝并取消运行？"},
			"text":  map[string]any{"tag": "plain_text", "content": "拒绝后整个运行会被取消，不能恢复。"},
		}
		elements = append(elements, map[string]any{"tag": "column_set", "columns": []any{approve, reject}})
	}
	return elements
}

func agentRunOutputElements(outputs []imgateway.AgentRunOutputView, budget int) []any {
	if budget == 0 || len(outputs) == 0 {
		return nil
	}
	elements := []any{markdownElement("**节点输出**")}
	for _, output := range outputs {
		text := output.Text
		if budget > 0 && len([]rune(text)) > budget {
			text = string([]rune(text)[:budget]) + "\n…"
		}
		elements = append(elements, markdownElement("**"+escapeCardText(output.NodeID)+"**\n"+platformCopyCodeBlock(text)))
	}
	return elements
}

func agentRunValue(replyID, action, value string, version uint64) map[string]any {
	return map[string]any{"action": action, "replyId": replyID, "control": map[string]any{"value": value, "viewVersion": version}}
}
