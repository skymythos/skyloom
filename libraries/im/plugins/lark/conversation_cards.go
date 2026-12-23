package lark

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func renderSessionControlCard(reply imgateway.Reply) (string, error) {
	view := reply.View.Control
	if view == nil || reply.ID == "" {
		return "", imgateway.ErrInvalid
	}
	for _, limit := range []int{-1, 12, 4, 0} {
		limited := *view
		if limit >= 0 {
			limited.Models = firstModels(view.Models, limit)
			limited.Members = firstMembers(view.Members, limit)
			limited.Agents = firstAgents(view.Agents, limit)
		}
		card, err := marshalConversationCard(controlCardElements(reply.ID, limited, *view, limit))
		if err == nil {
			return card, nil
		}
	}
	// Long names and notices are presentation data. The control card must keep
	// a usable refresh action even when all optional lists exceed card limits.
	minimal := *view
	minimal.Models, minimal.Members, minimal.Agents = nil, nil, nil
	minimal.Mode = platformCopyPreview(view.Mode, 256)
	minimal.Target = platformCopyPreview(view.Target, 256)
	minimal.Notice = ""
	return marshalConversationCard(controlCardElements(reply.ID, minimal, *view, 0))
}

func controlCardElements(replyID string, view, original imgateway.SessionControlView, limit int) []any {
	elements := []any{markdownElement("**" + escapeCardText(conversationModeLabel(view.Mode)) + "** · " + escapeCardText(view.Target))}
	if view.Notice != "" {
		elements = append(elements, markdownElement(escapeCardText(view.Notice)))
	}
	if limit >= 0 && (len(original.Models) > len(view.Models) || len(original.Members) > len(view.Members) || len(original.Agents) > len(view.Agents)) {
		elements = append(elements, markdownElement(fmt.Sprintf("卡片容量限制：模型显示 %d/%d、成员显示 %d/%d、可选 Agent 显示 %d/%d。完整目录请在 SkyMythos 控制台查看。", len(view.Models), len(original.Models), len(view.Members), len(original.Members), len(view.Agents), len(original.Agents))))
	}
	elements = append(elements, controlModelElements(replyID, view)...)
	elements = append(elements, controlContextElements(replyID, view)...)
	elements = append(elements, controlAgentElements(replyID, view)...)
	if view.PendingQuestions > 0 {
		elements = append(elements, markdownElement(fmt.Sprintf("待回答问题：%d", view.PendingQuestions)))
	}
	elements = append(elements, map[string]any{"tag": "column_set", "columns": []any{actionColumn("刷新", "default", controlValue(replyID, "control_refresh", view.Revision, "", 0))}})
	return elements
}

func conversationModeLabel(mode string) string {
	switch mode {
	case "Agent", "Agent 会话", "Agent Session":
		return "SkyBot会话"
	default:
		return mode
	}
}

func firstModels(options []imgateway.ModelOption, limit int) []imgateway.ModelOption {
	return options[:min(len(options), limit)]
}
func firstMembers(members []imgateway.AgentMemberView, limit int) []imgateway.AgentMemberView {
	return members[:min(len(members), limit)]
}
func firstAgents(agents []imgateway.AgentOption, limit int) []imgateway.AgentOption {
	return agents[:min(len(agents), limit)]
}

func controlModelElements(replyID string, view imgateway.SessionControlView) []any {
	current := "未选择"
	if view.Model != nil {
		current = platformCopyPreview(view.Model.Model, 512) + "（当前不可选）"
	}
	for _, option := range view.Models {
		if view.Model != nil && option.Ref == *view.Model {
			current = option.Label
			break
		}
	}
	elements := []any{markdownElement("**下次提交的模型** · " + escapeCardText(current))}
	if len(view.Models) == 0 {
		return elements
	}
	options := make([]any, 0, len(view.Models))
	for _, option := range view.Models {
		if option.ID == "" || option.Label == "" {
			continue
		}
		options = append(options, durableOption(option.Label, option.ID))
	}
	if len(options) > 0 {
		elements = append(elements, map[string]any{
			"tag": "select_static", "element_id": "control_model_select", "options": options,
			"placeholder": map[string]any{"tag": "plain_text", "content": "选择下次使用的模型"},
			"behaviors":   []any{map[string]any{"type": "callback", "value": controlValue(replyID, "control_model", view.Revision, "", 0)}},
		})
	}
	return elements
}

func controlContextElements(replyID string, view imgateway.SessionControlView) []any {
	usage := "尚无统计"
	if view.ContextUsage != nil {
		usage = fmt.Sprintf("已用 %d Token", view.ContextUsage.UsedTokens)
		if view.ContextUsage.CapacityTokens > 0 {
			usage += fmt.Sprintf(" / %d Token", view.ContextUsage.CapacityTokens)
		}
		if view.ContextUsage.Estimated {
			usage += " · 估算"
		}
	}
	elements := []any{markdownElement("**上下文** · " + usage)}
	columns := make([]any, 0, 2)
	if view.CanClear {
		button := actionColumn("清理上下文", "default", controlValue(replyID, "control_clear", view.Revision, "", 0))
		button["elements"].([]any)[0].(map[string]any)["confirm"] = controlConfirm("清理上下文？", "历史消息会保留，后续提交不再带入旧上下文。")
		columns = append(columns, button)
	}
	if view.CanNew {
		button := actionColumn("新会话", "default", controlValue(replyID, "control_new", view.Revision, "", 0))
		button["elements"].([]any)[0].(map[string]any)["confirm"] = controlConfirm("开始新会话？", "后续消息将进入新会话。")
		columns = append(columns, button)
	}
	if len(columns) > 0 {
		elements = append(elements, map[string]any{"tag": "column_set", "columns": columns})
	}
	return elements
}

func controlAgentElements(replyID string, view imgateway.SessionControlView) []any {
	elements := []any{markdownElement(fmt.Sprintf("**协作成员** · %d 人", len(view.Members)))}
	for _, member := range view.Members {
		line := escapeCardText(member.Name) + " · " + escapeCardText(conversationStateLabel(member.State))
		if member.Task != "" {
			line += " · " + escapeCardText(member.Task)
		}
		elements = append(elements, markdownElement(line))
		columns := make([]any, 0, 3)
		if member.CanLeave {
			columns = append(columns, actionColumn("移除", "default", controlValue(replyID, "control_agent_leave", view.Revision, member.ID, member.Revision)))
		}
		if member.CanDecide {
			columns = append(columns, actionColumn("加入", "primary", controlValue(replyID, "control_agent_accept", view.Revision, member.ID, member.Revision)))
			columns = append(columns, actionColumn("拒绝", "default", controlValue(replyID, "control_agent_reject", view.Revision, member.ID, member.Revision)))
		}
		if len(columns) > 0 {
			elements = append(elements, map[string]any{"tag": "column_set", "columns": columns})
		}
	}
	if len(view.Agents) > 0 {
		options := make([]any, 0, len(view.Agents))
		for _, agent := range view.Agents {
			if agent.ID != "" && agent.Name != "" {
				options = append(options, durableOption(agent.Name, agent.ID))
			}
		}
		if len(options) > 0 {
			value := controlValue(replyID, "control_agent_dispatch", view.Revision, "", 0)
			elements = append(elements, map[string]any{"tag": "form", "name": "control_dispatch", "elements": []any{
				map[string]any{"tag": "multi_select_static", "name": "agents", "required": true, "options": options, "placeholder": map[string]any{"tag": "plain_text", "content": "选择 Agent（可多选）"}},
				map[string]any{"tag": "input", "name": "task", "required": true, "input_type": "multiline_text", "max_length": 1000, "placeholder": map[string]any{"tag": "plain_text", "content": "说明要交给所选成员的任务"}},
				controlSubmitButton("派发任务", value),
			}})
		}
	}
	return elements
}

func renderUserQuestionCard(reply imgateway.Reply) (string, error) {
	view := reply.View.Question
	if view == nil || reply.ID == "" || view.ID == "" || view.Revision == 0 {
		return "", imgateway.ErrInvalid
	}
	elements := []any{markdownElement("**" + escapeCardText(view.Agent) + " 提问**\n" + escapeCardText(view.Message))}
	if view.WaitState != "" || view.DeliveryState != "" {
		elements = append(elements, markdownElement(escapeCardText(conversationStateLabel(view.WaitState)+" · "+conversationStateLabel(view.DeliveryState))))
	}
	if view.State == "pending" {
		var schema durableQuestionSchema
		if json.Unmarshal(view.Schema, &schema) == nil && len(schema.Properties) > 0 {
			names := make([]string, 0, len(schema.Properties))
			for name := range schema.Properties {
				names = append(names, name)
			}
			sort.Strings(names)
			value := controlValue(reply.ID, "question_answer", 0, "", 0)
			value["control"].(map[string]any)["questionId"] = view.ID
			value["control"].(map[string]any)["questionRevision"] = view.Revision
			submit := controlSubmitButton("提交回答", value)
			for index := 0; ; index++ {
				name := fmt.Sprintf("fusion_submit_question_%d", index)
				if _, occupied := schema.Properties[name]; !occupied {
					submit["name"] = name
					break
				}
			}
			inputs := durableQuestionInputs(names, schema.Properties)
			required := make(map[string]bool, len(schema.Required))
			for _, name := range schema.Required {
				required[name] = true
			}
			for _, input := range inputs {
				field, ok := input.(map[string]any)
				if !ok {
					continue
				}
				name, _ := field["name"].(string)
				if required[name] {
					field["required"] = true
				}
			}
			inputs = append(inputs, submit)
			elements = append(elements, map[string]any{"tag": "form", "name": "question_response", "elements": inputs})
		} else {
			elements = append(elements, markdownElement("此问题表单无法在飞书卡片中填写，请在 SkyMythos 控制台的对应会话完成回答。"))
		}
		if view.CanDecline {
			value := controlValue(reply.ID, "question_decline", 0, "", 0)
			value["control"].(map[string]any)["questionId"] = view.ID
			value["control"].(map[string]any)["questionRevision"] = view.Revision
			elements = append(elements, map[string]any{"tag": "column_set", "columns": []any{actionColumn("拒绝回答", "default", value)}})
		}
	} else {
		elements = append(elements, markdownElement("状态："+escapeCardText(conversationStateLabel(view.State))))
	}
	card, err := marshalConversationCard(elements)
	if err == nil {
		return card, nil
	}
	// A valid durable schema can exceed Feishu's whole-card limit. Preserve
	// the question identity and visible state without offering a partial form.
	fallback := []any{markdownElement("**" + escapeCardText(view.Agent) + " 提问**\n" + escapeCardText(view.Message)), markdownElement("此问题表单超出飞书卡片容量，请在 SkyMythos 控制台的对应会话完成回答。")}
	if view.State != "pending" {
		fallback = append(fallback, markdownElement("状态："+escapeCardText(conversationStateLabel(view.State))))
	}
	if view.State == "pending" && view.CanDecline {
		value := controlValue(reply.ID, "question_decline", 0, "", 0)
		value["control"].(map[string]any)["questionId"] = view.ID
		value["control"].(map[string]any)["questionRevision"] = view.Revision
		fallback = append(fallback, map[string]any{"tag": "column_set", "columns": []any{actionColumn("拒绝回答", "default", value)}})
	}
	card, err = marshalConversationCard(fallback)
	if err == nil {
		return card, nil
	}
	fallback[0] = markdownElement("**" + escapeCardText(platformCopyPreview(view.Agent, 128)) + " 提问**\n" + escapeCardText(platformCopyPreview(view.Message, 2048)))
	return marshalConversationCard(fallback)
}

func conversationStateLabel(state string) string {
	switch state {
	case "pending":
		return "等待回答"
	case "answered":
		return "已回答"
	case "declined":
		return "已拒绝"
	case "cancelled", "canceled":
		return "已取消"
	case "timed_out":
		return "已结束"
	case "idle":
		return "空闲"
	case "running":
		return "执行中"
	case "waiting":
		return "等待中"
	case "returned":
		return "已回传原执行"
	case "interrupted":
		return "原等待已中断"
	case "accepted":
		return "已受理"
	case "uncertain":
		return "状态待确认"
	case "failed":
		return "失败"
	case "succeeded":
		return "已完成"
	default:
		return state
	}
}

func controlValue(replyID, action string, revision uint64, value string, memberRevision uint64) map[string]any {
	return map[string]any{"action": action, "replyId": replyID, "control": map[string]any{"revision": revision, "value": value, "memberRevision": memberRevision}}
}

func controlConfirm(title, text string) map[string]any {
	return map[string]any{"title": map[string]any{"tag": "plain_text", "content": title}, "text": map[string]any{"tag": "plain_text", "content": text}}
}

func controlSubmitButton(label string, value map[string]any) map[string]any {
	button := actionButton(label, "primary", value)
	button["name"] = "submit_" + strings.TrimPrefix(value["action"].(string), "control_")
	button["form_action_type"] = "submit"
	return button
}

func marshalConversationCard(elements []any) (string, error) {
	card := map[string]any{"schema": "2.0", "config": map[string]any{"update_multi": true, "streaming_mode": false}, "body": map[string]any{"elements": elements}}
	raw, err := json.Marshal(card)
	if err != nil || len(raw) > platformCardLimitBytes {
		return "", imgateway.ErrInvalid
	}
	return string(raw), nil
}
