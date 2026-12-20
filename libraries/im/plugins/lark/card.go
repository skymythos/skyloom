package lark

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// Lark Card JSON 2.0 templates. The renderer only consumes provider-neutral
// progress data, so diagnostics, credentials and authorization state never
// enter a shared chat card.
const (
	cardHeaderRunning   = "blue"
	cardHeaderSucceeded = "green"
	cardHeaderFailed    = "red"
	cardHeaderCanceled  = "grey"
	markerCompleted     = "✅"
	markerInProgress    = "🔄"
	markerPending       = "⬜"
)

// RenderProgressCard creates the complete schema 2.0 document used for both
// initial interactive delivery and IM patch. Callback values are lookup hints;
// the transport handler re-authorizes the member against server-side state.
func RenderProgressCard(card imgateway.ProgressCard) (string, error) {
	body := map[string]any{
		"schema": "2.0",
		"config": map[string]any{"update_multi": true},
		"header": map[string]any{"template": cardHeaderTemplate(card.TurnStatus), "title": map[string]any{"tag": "plain_text", "content": cardTitle(card)}},
		"body":   map[string]any{"elements": progressCardElements(card)},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", imgateway.ErrInvalid
	}
	return string(raw), nil
}

func progressCardElements(card imgateway.ProgressCard) []any {
	elements := make([]any, 0, 9)
	if len(card.Items) > 0 {
		lines := make([]string, 0, len(card.Items))
		for _, item := range card.Items {
			lines = append(lines, checklistMarker(item.Status)+" "+escapeCardText(item.Text))
		}
		elements = append(elements, markdownElement(strings.Join(lines, "\n")))
	}
	if current := strings.TrimSpace(card.CurrentTool); current != "" {
		elements = append(elements, markdownElement("**当前**："+escapeCardText(current)))
	}
	if answer := strings.TrimSpace(card.Answer); answer != "" {
		elements = append(elements, markdownElement(previewCardAnswer(answer)))
	}
	if failure := strings.TrimSpace(card.FailureText); failure != "" {
		elements = append(elements, markdownElement(escapeCardText(failure)))
	}
	if card.Permission != nil && card.ActionContext != nil {
		elements = append(elements, permissionElement(*card.Permission, *card.ActionContext)...)
	}
	if card.Question != nil && card.ActionContext != nil {
		elements = append(elements, questionElements(*card.Question, *card.ActionContext)...)
	}
	if card.ActionContext != nil {
		elements = append(elements, lifecycleActions(card.TurnStatus, *card.ActionContext)...)
	}
	if len(elements) == 0 {
		elements = append(elements, markdownElement(cardStatusText(card.TurnStatus)))
	}
	return append(elements, markdownElement("_"+cardVisibleStatus(card)+" · 已用时 "+elapsedText(card.ElapsedSeconds)+"_"))
}

func markdownElement(content string) map[string]any {
	return map[string]any{"tag": "markdown", "content": content}
}

func permissionElement(permission imgateway.CardPermission, context imgateway.CardActionContext) []any {
	columns := make([]any, 0, len(permission.Options))
	for _, option := range permission.Options {
		label := strings.TrimSpace(option.Name)
		if label == "" {
			label = "确认"
		}
		columns = append(columns, actionColumn(label, "primary", cardActionValue(context, "permission", permission.ID, option.ID, "", "")))
	}
	elements := []any{markdownElement("**需要审批**：" + escapeCardText(permission.Title))}
	if len(columns) > 0 {
		elements = append(elements, map[string]any{"tag": "column_set", "columns": columns})
	}
	return elements
}

func questionElements(question imgateway.CardQuestion, context imgateway.CardActionContext) []any {
	if question.Source == "durable" {
		return durableQuestionElements(question, context)
	}
	elements := []any{markdownElement("**需要你的回答**：" + escapeCardText(question.Message))}
	if len(question.Options) > 0 {
		columns := make([]any, 0, len(question.Options))
		for _, option := range question.Options {
			columns = append(columns, actionColumn(option, "default", cardActionValue(context, "answer", "", "", question.ID, option)))
		}
		elements = append(elements, map[string]any{"tag": "column_set", "columns": columns})
	}
	// Free text is supplied in action.form_value.answer. The callback value has
	// only immutable lookup ids, so the handler has one trusted decode path.
	elements = append(elements, map[string]any{"tag": "form", "name": "question_answer", "elements": []any{
		map[string]any{"tag": "input", "name": "answer", "placeholder": map[string]any{"tag": "plain_text", "content": "输入回答"}},
		formSubmitButton("提交回答", "primary", cardActionValue(context, "answer", "", "", question.ID, "")),
	}})
	elements = append(elements, map[string]any{"tag": "column_set", "columns": []any{actionColumn("暂不回答", "default", cardActionValue(context, "decline", "", "", question.ID, ""))}})
	return elements
}

type durableQuestionSchema struct {
	Properties map[string]durableQuestionField `json:"properties"`
	Required   []string                        `json:"required,omitempty"`
}
type durableQuestionField struct {
	Type        string                `json:"type"`
	Title       string                `json:"title"`
	Description string                `json:"description"`
	Enum        []json.RawMessage     `json:"enum"`
	OneOf       []durableChoice       `json:"oneOf"`
	Items       *durableQuestionField `json:"items"`
}
type durableChoice struct {
	Const json.RawMessage `json:"const"`
	Title string          `json:"title"`
}

// durableQuestionElements renders the portable flat schema accepted by
// contracts/userquestion/v1. Inputs preserve every property name in form_value;
// the executor owns scalar conversion and schema validation before persistence.
func durableQuestionElements(question imgateway.CardQuestion, context imgateway.CardActionContext) []any {
	var schema durableQuestionSchema
	if json.Unmarshal(question.Schema, &schema) != nil || len(schema.Properties) == 0 {
		return []any{markdownElement("**需要你的回答**：" + escapeCardText(question.Message))}
	}
	names := make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	inputs := append(durableQuestionInputs(names, schema.Properties), formSubmitButton("提交回答", "primary", durableQuestionActionValue(context, question, "answer")))
	elements := []any{markdownElement("**需要你的回答**：" + escapeCardText(question.Message)), map[string]any{"tag": "form", "name": "durable_question", "elements": inputs}}
	return append(elements, map[string]any{"tag": "column_set", "columns": []any{
		actionColumn("暂不回答", "default", durableQuestionActionValue(context, question, "decline")),
	}})
}

func durableQuestionInputs(names []string, properties map[string]durableQuestionField) []any {
	inputs := make([]any, 0, len(names))
	for _, name := range names {
		field := properties[name]
		label := strings.TrimSpace(field.Title)
		if label == "" {
			label = name
		}
		placeholder := map[string]any{"tag": "plain_text", "content": label}
		if options := durableQuestionOptions(field); len(options) > 0 {
			tag := "select_static"
			if field.Type == "array" {
				tag = "multi_select_static"
			}
			inputs = append(inputs, map[string]any{"tag": tag, "name": name, "placeholder": placeholder, "options": options})
			continue
		}
		switch field.Type {
		case "boolean":
			inputs = append(inputs, map[string]any{"tag": "select_static", "name": name, "placeholder": placeholder, "options": []any{durableOption("是", "true"), durableOption("否", "false")}})
		case "array":
			inputs = append(inputs, map[string]any{"tag": "input", "name": name, "input_type": "multiline_text", "placeholder": map[string]any{"tag": "plain_text", "content": label + "（每行一项）"}})
		default:
			inputs = append(inputs, map[string]any{"tag": "input", "name": name, "input_type": "text", "placeholder": placeholder})
		}
	}
	return inputs
}

func durableQuestionOptions(field durableQuestionField) []any {
	options := make([]any, 0, len(field.Enum)+len(field.OneOf))
	for _, raw := range field.Enum {
		if value, ok := durableOptionValue(raw); ok {
			options = append(options, durableOption(value, value))
		}
	}
	for _, choice := range field.OneOf {
		if value, ok := durableOptionValue(choice.Const); ok {
			label := choice.Title
			if label == "" {
				label = value
			}
			options = append(options, durableOption(label, value))
		}
	}
	if field.Type == "array" && field.Items != nil {
		return durableQuestionOptions(*field.Items)
	}
	return options
}
func durableOptionValue(raw json.RawMessage) (string, bool) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	switch value := value.(type) {
	case string:
		return value, true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(value), true
	default:
		return "", false
	}
}
func durableOption(label, value string) map[string]any {
	return map[string]any{"text": map[string]any{"tag": "plain_text", "content": label}, "value": value}
}
func durableQuestionActionValue(context imgateway.CardActionContext, question imgateway.CardQuestion, action string) map[string]any {
	value := cardActionValue(context, action, "", "", question.ID, "")
	value["questionSource"] = "durable"
	value["expectedRevision"] = question.Revision
	return value
}

func lifecycleActions(status string, context imgateway.CardActionContext) []any {
	switch status {
	case "queued", "running":
		return []any{map[string]any{"tag": "column_set", "columns": []any{actionColumn("取消", "default", cardActionValue(context, "cancel", "", "", "", ""))}}}
	case "failed", "canceled":
		return []any{map[string]any{"tag": "column_set", "columns": []any{actionColumn("重试", "primary", cardActionValue(context, "retry", "", "", "", ""))}}}
	default:
		return nil
	}
}

func actionColumn(label, style string, value map[string]any) map[string]any {
	return map[string]any{"tag": "column", "width": "weighted", "weight": 1, "elements": []any{actionButton(label, style, value)}}
}
func actionButton(label, style string, value map[string]any) map[string]any {
	return map[string]any{"tag": "button", "type": style, "text": map[string]any{"tag": "plain_text", "content": label}, "behaviors": []any{map[string]any{"type": "callback", "value": value}}}
}
func formSubmitButton(label, style string, value map[string]any) map[string]any {
	button := actionButton(label, style, value)
	button["action_type"] = "form_submit"
	return button
}
func cardActionValue(context imgateway.CardActionContext, action, requestID, optionID, questionID, answer string) map[string]any {
	return map[string]any{"action": action, "turnId": context.TurnID, "conversationId": context.ConversationID, "externalThreadId": context.ExternalThreadID, "requestId": requestID, "optionId": optionID, "questionId": questionID, "answer": answer}
}
func cardTitle(card imgateway.ProgressCard) string {
	name := strings.TrimSpace(card.AssistantName)
	if name == "" {
		name = "SkyBot"
	}
	return name + " · " + cardVisibleStatus(card)
}

func cardVisibleStatus(card imgateway.ProgressCard) string {
	if card.Permission != nil {
		return "等待审批"
	}
	if card.Question != nil {
		return "等待回答"
	}
	return cardStatusText(card.TurnStatus)
}
func cardStatusText(status string) string {
	switch status {
	case "succeeded":
		return "已完成"
	case "failed":
		return "已失败"
	case "canceled":
		return "已取消"
	case "queued":
		return "排队中"
	default:
		return "处理中"
	}
}
func cardHeaderTemplate(status string) string {
	switch status {
	case "succeeded":
		return cardHeaderSucceeded
	case "failed":
		return cardHeaderFailed
	case "canceled":
		return cardHeaderCanceled
	default:
		return cardHeaderRunning
	}
}
func checklistMarker(status string) string {
	switch status {
	case imgateway.ChecklistCompleted:
		return markerCompleted
	case imgateway.ChecklistInProgress:
		return markerInProgress
	default:
		return markerPending
	}
}
func elapsedText(seconds int) string {
	if seconds < 0 {
		seconds = 0
	}
	if seconds < 60 {
		return fmt.Sprintf("%d 秒", seconds)
	}
	if seconds < 3600 {
		return fmt.Sprintf("%d 分 %d 秒", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%d 小时 %d 分", seconds/3600, seconds%3600/60)
}
func escapeCardText(value string) string {
	return strings.NewReplacer("*", "\\*", "_", "\\_", "~", "\\~", "`", "\\`", "[", "\\[", "]", "\\]").Replace(value)
}
