package lark

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const (
	taskDraftTitleName       = "title"
	taskDraftRequirementName = "requirement"
	taskDraftKnowledgeName   = "kb"
	taskDraftKeywordName     = "keyword"
	taskDraftInputPrefix     = "param_"
	// 飞书输入框最多 1000 字；更长的原值无法完整回填，卡片只展示预览，避免提交时截断原值。
	taskDraftInputLimit = 1000
)

// taskDraftBudget 控制超出卡片容量时的确定性截断：先减少每个字段的候选，再压缩说明与预览。
// text>=0 时同时收起长文本输入框，改为预览，按钮始终保留。
type taskDraftBudget struct {
	options int
	text    int
}

// renderTaskDraftCard 渲染 Task 草稿卡片。所有回调都携带草稿 ID、修订号与卡片版本；
// 选择类字段在表单外即时回调，文本、知识库与 Flow 参数通过各自表单提交。
func renderTaskDraftCard(reply imgateway.Reply) (string, error) {
	view := reply.View.TaskDraft
	if view == nil || reply.ID == "" || view.DraftID == "" || view.Revision == 0 {
		return "", imgateway.ErrInvalid
	}
	for _, budget := range []taskDraftBudget{{-1, -1}, {12, -1}, {6, 1024}, {3, 256}, {0, 128}} {
		if card, err := marshalTaskDraftCard(*view, taskDraftElements(reply.ID, *view, budget)); err == nil {
			return card, nil
		}
	}
	return marshalTaskDraftCard(*view, taskDraftMinimalElements(reply.ID, *view))
}

func marshalTaskDraftCard(view imgateway.TaskDraftView, elements []any) (string, error) {
	template, subtitle := "blue", fmt.Sprintf("修订 %d · 已完成 %d/%d", view.Revision, view.Done, view.Total)
	switch view.State {
	case imgateway.TaskDraftConfirming:
		template, subtitle = "orange", fmt.Sprintf("待确认 · 修订 %d", view.Revision)
	case imgateway.TaskDraftCreating:
		template, subtitle = "wathet", fmt.Sprintf("创建中 · 修订 %d", view.Revision)
	case imgateway.TaskDraftFailed:
		template, subtitle = "red", fmt.Sprintf("创建未成功 · 修订 %d", view.Revision)
	case imgateway.TaskDraftTimedOut:
		template, subtitle = "orange", fmt.Sprintf("结果未确认 · 修订 %d", view.Revision)
	case imgateway.TaskDraftSubmitted:
		template, subtitle = "green", "已创建任务"
	case imgateway.TaskDraftDiscarded:
		template, subtitle = "grey", "已丢弃"
	}
	streamingMode := false
	subtitleText := larkText(subtitle)
	card := larkCardDocument{
		Schema: "2.0",
		Config: larkCardConfig{UpdateMulti: true, StreamingMode: &streamingMode},
		Header: &larkCardHeader{Template: template, Title: larkText("任务草稿"), Subtitle: &subtitleText},
		Body:   larkCardBody{Elements: elements},
	}
	raw, err := json.Marshal(card)
	if err != nil || len(raw) > platformCardLimitBytes {
		return "", imgateway.ErrInvalid
	}
	return string(raw), nil
}

func taskDraftElements(replyID string, view imgateway.TaskDraftView, budget taskDraftBudget) []any {
	switch view.State {
	case imgateway.TaskDraftSubmitted:
		next := "会话已切换到该任务。使用 /status 查看进度，/result 查看结果。"
		if view.Notice != "" {
			next = escapeCardText(taskDraftText(view.Notice, budget))
		}
		return []any{markdownElement("已创建任务 **" + escapeCardText(view.TaskID) + "**。" + next)}
	case imgateway.TaskDraftDiscarded:
		return []any{markdownElement("草稿已丢弃。使用 /task new 重新新建，或 /task 选择已有任务。")}
	case imgateway.TaskDraftConfirming:
		elements := taskDraftSummaryElements(fmt.Sprintf("**请确认创建任务（草稿修订 %d）**", view.Revision), "提示", view, budget)
		return append(elements, taskDraftConfirmActions(replyID, view))
	case imgateway.TaskDraftCreating:
		return taskDraftSummaryElements(fmt.Sprintf("**正在创建任务（草稿修订 %d）**\n完成或失败后此卡片会自动更新，期间草稿不可修改。", view.Revision), "提示", view, budget)
	case imgateway.TaskDraftFailed:
		elements := taskDraftSummaryElements(fmt.Sprintf("**任务创建未成功（草稿修订 %d）**", view.Revision), "原因", view, budget)
		return append(elements, taskDraftFailedActions(replyID, view))
	case imgateway.TaskDraftTimedOut:
		elements := taskDraftSummaryElements(fmt.Sprintf("**任务创建结果未确认（草稿修订 %d）**", view.Revision), "请先核对", view, budget)
		return append(elements, taskDraftTimedOutActions(replyID, view))
	}
	elements := []any{taskDraftStatusElement(view, budget)}
	elements = append(elements, taskDraftTextElements(replyID, view, budget)...)
	elements = append(elements, taskDraftKnowledgeElements(replyID, view, budget)...)
	elements = append(elements, taskDraftSelectElements(replyID, view, "git", "Git 服务", view.Git, budget)...)
	elements = append(elements, taskDraftSelectElements(replyID, view, "repo", "代码仓库", view.Repository, budget)...)
	elements = append(elements, taskDraftSelectElements(replyID, view, "branch", "基础分支", view.Branch, budget)...)
	elements = append(elements, taskDraftSelectElements(replyID, view, "flow", "Flow", view.Flow, budget)...)
	elements = append(elements, taskDraftSelectElements(replyID, view, "version", "Flow 版本", view.FlowVersion, budget)...)
	elements = append(elements, taskDraftInputElements(replyID, view, budget)...)
	elements = append(elements, taskDraftSelectElements(replyID, view, "model", "模型", view.Model, budget)...)
	elements = append(elements, markdownElement("**执行目标** · 沙盒池"))
	return append(elements, taskDraftEditActions(replyID, view))
}

// taskDraftMinimalElements 是容量兜底：只保留状态与操作按钮，编辑改用文本指令。
func taskDraftMinimalElements(replyID string, view imgateway.TaskDraftView) []any {
	budget := taskDraftBudget{options: 0, text: 64}
	switch view.State {
	case imgateway.TaskDraftSubmitted, imgateway.TaskDraftDiscarded, imgateway.TaskDraftCreating:
		return taskDraftElements(replyID, view, budget)
	case imgateway.TaskDraftFailed:
		return []any{markdownElement(fmt.Sprintf("**任务创建未成功（草稿修订 %d）**\n%s", view.Revision, escapeCardText(taskDraftText(view.Notice, budget)))), taskDraftFailedActions(replyID, view)}
	case imgateway.TaskDraftTimedOut:
		return []any{markdownElement(fmt.Sprintf("**任务创建结果未确认（草稿修订 %d）**\n%s", view.Revision, escapeCardText(taskDraftText(view.Notice, budget)))), taskDraftTimedOutActions(replyID, view)}
	case imgateway.TaskDraftConfirming:
		return []any{markdownElement(fmt.Sprintf("**请确认创建任务（草稿修订 %d）**\n确认摘要超出卡片容量，请发送 /run 查看完整摘要。", view.Revision)), taskDraftConfirmActions(replyID, view)}
	}
	return []any{
		markdownElement(fmt.Sprintf("已完成 %d/%d。草稿内容超出卡片容量，请使用 /draft 文本指令编辑。", view.Done, view.Total)),
		taskDraftEditActions(replyID, view),
	}
}

func taskDraftStatusElement(view imgateway.TaskDraftView, budget taskDraftBudget) larkMarkdown {
	lines := []string{"**Workspace** · " + escapeCardText(view.WorkspaceID)}
	if len(view.Missing) > 0 {
		lines = append(lines, "缺少："+escapeCardText(taskDraftText(strings.Join(view.Missing, "、"), budget)))
	} else {
		lines = append(lines, "草稿已完整，点击「创建并执行」查看确认摘要。")
	}
	if len(view.Cleared) > 0 {
		lines = append(lines, "已级联清空："+escapeCardText(taskDraftText(strings.Join(view.Cleared, "、"), budget)))
	}
	for _, note := range view.Notes {
		lines = append(lines, escapeCardText(taskDraftText(note, budget)))
	}
	if view.Notice != "" {
		lines = append(lines, "**提示** · "+escapeCardText(taskDraftText(view.Notice, budget)))
	}
	return larkMarkdownBlock(strings.Join(lines, "\n"))
}

// taskDraftTextElements 渲染任务名与需求表单。需求超过输入上限时不放输入框，完整内容仅保存在服务端。
func taskDraftTextElements(replyID string, view imgateway.TaskDraftView, budget taskDraftBudget) []any {
	var fields []string
	var inputs, notes []any
	if taskDraftEditable(view.Title, budget) {
		fields = append(fields, taskDraftTitleName)
		inputs = append(inputs, taskDraftInput(taskDraftTitleName, "任务名", "输入任务名", view.Title, false))
	} else {
		notes = append(notes, larkMarkdownBlock("**任务名** · "+escapeCardText(taskDraftPreview(view.Title, budget))+"（过长，请使用 /draft title 修改）"))
	}
	if taskDraftEditable(view.Requirement, budget) {
		fields = append(fields, taskDraftRequirementName)
		inputs = append(inputs, taskDraftInput(taskDraftRequirementName, "需求描述", "描述要完成的需求；也可直接发送普通消息覆盖", view.Requirement, true))
	} else {
		notes = append(notes, larkMarkdownBlock(fmt.Sprintf("**需求描述** · %s\n共 %d 字，超出卡片输入上限，请直接发送普通消息修改。", escapeCardText(taskDraftPreview(view.Requirement, budget)), utf8.RuneCountInString(view.Requirement))))
	}
	if len(fields) == 0 {
		return notes
	}
	submit := taskDraftSubmitButton("保存任务名与需求", taskDraftValue(replyID, "task_draft_text", view, strings.Join(fields, ",")))
	form := larkForm{Tag: "form", Name: "task_draft_text", Elements: append(inputs, submit)}
	return append(notes, form)
}

func taskDraftKnowledgeElements(replyID string, view imgateway.TaskDraftView, budget taskDraftBudget) []any {
	field := view.Knowledge
	current := "未选择"
	if len(field.Values) > 0 {
		current = fmt.Sprintf("已选 %d 个", len(field.Values))
	}
	elements := []any{larkMarkdownBlock("**知识库** · " + current)}
	if field.Notice != "" {
		elements = append(elements, larkMarkdownBlock(escapeCardText(taskDraftText(field.Notice, budget))))
	}
	shown := taskDraftShownOptions(field, budget.options)
	if len(shown) == 0 {
		return elements
	}
	selected := make([]string, 0, len(field.Values))
	for _, option := range shown {
		if slices.Contains(field.Values, option.Value) {
			selected = append(selected, option.Value)
		}
	}
	multi := larkMultiSelectStatic{
		Tag:            "multi_select_static",
		Name:           taskDraftKnowledgeName,
		Options:        taskDraftOptions(shown),
		Placeholder:    larkText("选择知识库（可多选，可清空）"),
		SelectedValues: selected,
	}
	elements = append(elements, larkForm{
		Tag:      "form",
		Name:     "task_draft_knowledge",
		Elements: []any{multi, taskDraftSubmitButton("保存知识库", taskDraftValue(replyID, "task_draft_knowledge", view, ""))},
	})
	if hint := taskDraftCountHint(field, len(shown), "/draft kb"); hint != "" {
		elements = append(elements, larkMarkdownBlock(hint))
	}
	return elements
}

// taskDraftSelectElements 渲染单选字段：表单外 select_static 选择即回调；仓库与分支另带关键词搜索。
func taskDraftSelectElements(replyID string, view imgateway.TaskDraftView, name, label string, field imgateway.TaskDraftFieldView, budget taskDraftBudget) []any {
	current := "未选择"
	if field.Current != "" {
		current = field.Current
	}
	line := "**" + label + "** · " + escapeCardText(taskDraftText(current, budget))
	if field.Disabled {
		if field.Notice != "" {
			line += "\n" + escapeCardText(taskDraftText(field.Notice, budget))
		}
		return []any{larkMarkdownBlock(line)}
	}
	elements := []any{larkMarkdownBlock(line)}
	if field.Notice != "" {
		elements = append(elements, larkMarkdownBlock(escapeCardText(taskDraftText(field.Notice, budget))))
	}
	shown := taskDraftShownOptions(field, budget.options)
	if len(shown) > 0 {
		selector := larkSelectStatic{
			Tag:         "select_static",
			Options:     taskDraftOptions(shown),
			Placeholder: larkText("选择" + label),
			Behaviors:   []larkBehavior{{Type: "callback", Value: taskDraftValue(replyID, "task_draft_select", view, name)}},
		}
		if len(field.Values) == 1 && slices.ContainsFunc(shown, func(option imgateway.TaskDraftOption) bool { return option.Value == field.Values[0] }) {
			selector.InitialOption = field.Values[0]
		}
		elements = append(elements, selector)
	}
	searchable := name == "repo" || name == "branch"
	if hint := taskDraftCountHint(field, len(shown), "/draft "+name); hint != "" && !searchable {
		elements = append(elements, larkMarkdownBlock(hint))
	}
	if searchable {
		if field.Keyword != "" || len(shown) < field.Total {
			elements = append(elements, larkMarkdownBlock(fmt.Sprintf("显示 %d/%d 项%s；输入关键词搜索%s。", len(shown), field.Total, taskDraftKeywordHint(field.Keyword), label)))
		}
		keyword := taskDraftInput(taskDraftKeywordName+"_"+name, "", "输入关键词搜索"+label+"，留空显示全部", field.Keyword, false)
		keyword.MaxLength = 200
		submit := taskDraftSubmitButton("搜索", taskDraftValue(replyID, "task_draft_search", view, name))
		submit.Name = "submit_task_draft_search_" + name
		submit.Type = "default"
		elements = append(elements, larkForm{Tag: "form", Name: "task_draft_search_" + name, Elements: []any{keyword, submit}})
	}
	return elements
}

// taskDraftInputElements 渲染 Flow 参数表单：markdown/JSON 类用多行输入，布尔用是/否，其余单行；
// 服务端派生的参数只读展示。表单键按参数序号命名，避免参数名不满足组件命名规则。
func taskDraftInputElements(replyID string, view imgateway.TaskDraftView, budget taskDraftBudget) []any {
	if len(view.Inputs) == 0 {
		return nil
	}
	elements := []any{larkMarkdownBlock("**Flow 参数**")}
	var fields []string
	var inputs []any
	for index, input := range view.Inputs {
		requirement := "可选"
		if input.Required {
			requirement = "必填"
		}
		label := fmt.Sprintf("%s（%s，%s）", input.Name, emptyTypeLabel(input.Type), requirement)
		if input.ReadOnly {
			elements = append(elements, larkMarkdownBlock(escapeCardText(label)+" · 随代码仓库自动填入："+escapeCardText(taskDraftText(emptyValueLabel(input.Value, "未选择仓库"), budget))))
			continue
		}
		name := fmt.Sprintf("%s%d", taskDraftInputPrefix, index)
		if !taskDraftEditable(input.Value, budget) {
			elements = append(elements, larkMarkdownBlock(escapeCardText(label)+" · "+escapeCardText(taskDraftPreview(input.Value, budget))+"（过长，请使用 /draft input "+escapeCardText(input.Name)+" 修改）"))
			continue
		}
		fields = append(fields, name)
		switch strings.ToLower(strings.TrimSpace(input.Type)) {
		case "boolean", "bool":
			selector := larkSelectStatic{
				Tag:         "select_static",
				Name:        name,
				Options:     []larkOption{{Text: larkText("是"), Value: "true"}, {Text: larkText("否"), Value: "false"}},
				Placeholder: larkText(label),
			}
			if input.Value == "true" || input.Value == "false" {
				selector.InitialOption = input.Value
			}
			inputs = append(inputs, selector)
		case "markdown", "json", "object", "array":
			inputs = append(inputs, taskDraftInput(name, label, "填写 "+input.Name, input.Value, true))
		default:
			inputs = append(inputs, taskDraftInput(name, label, "填写 "+input.Name, input.Value, false))
		}
	}
	if len(fields) > 0 {
		inputs = append(inputs, taskDraftSubmitButton("保存 Flow 参数", taskDraftValue(replyID, "task_draft_inputs", view, strings.Join(fields, ","))))
		elements = append(elements, larkForm{Tag: "form", Name: "task_draft_inputs", Elements: inputs})
	}
	return elements
}

func taskDraftEditActions(replyID string, view imgateway.TaskDraftView) larkColumnSet {
	run := larkCallbackButton("创建并执行", "primary", taskDraftValue(replyID, "task_draft_run", view, ""))
	if len(view.Missing) > 0 {
		tip := larkText("请先补全必填项")
		run.Disabled = true
		run.DisabledTips = &tip
	}
	discard := larkCallbackButton("丢弃草稿", "danger", taskDraftValue(replyID, "task_draft_discard", view, ""))
	discard.Confirm = larkConfirmDialog("丢弃草稿？", "草稿内容将被删除，不会创建任务。")
	refresh := larkCallbackButton("刷新候选", "default", taskDraftValue(replyID, "task_draft_refresh", view, ""))
	return larkColumnSet{Tag: "column_set", Columns: []larkColumn{larkActionColumn(run), larkActionColumn(refresh), larkActionColumn(discard)}}
}

func taskDraftConfirmActions(replyID string, view imgateway.TaskDraftView) larkColumnSet {
	return larkColumnSet{Tag: "column_set", Columns: []larkColumn{
		larkActionColumn(larkCallbackButton("确认创建", "primary", taskDraftValue(replyID, "task_draft_confirm", view, ""))),
		larkActionColumn(larkCallbackButton("返回修改", "default", taskDraftValue(replyID, "task_draft_back", view, ""))),
	}}
}

func taskDraftFailedActions(replyID string, view imgateway.TaskDraftView) larkColumnSet {
	discard := larkCallbackButton("丢弃草稿", "danger", taskDraftValue(replyID, "task_draft_discard", view, ""))
	discard.Confirm = larkConfirmDialog("丢弃草稿？", "草稿内容将被删除，不会创建任务。")
	return larkColumnSet{Tag: "column_set", Columns: []larkColumn{
		larkActionColumn(larkCallbackButton("返回修改", "primary", taskDraftValue(replyID, "task_draft_back", view, ""))),
		larkActionColumn(discard),
	}}
}

// taskDraftTimedOutActions 允许以同一修订号重新确认；返回修改后再创建会产生新的幂等键，按钮前置核对提示。
func taskDraftTimedOutActions(replyID string, view imgateway.TaskDraftView) larkColumnSet {
	retry := larkCallbackButton("重新确认创建", "primary", taskDraftValue(replyID, "task_draft_confirm", view, ""))
	retry.Confirm = larkConfirmDialog("重新确认创建？", "请先在 SkyMythos 控制台核对任务列表；沿用同一幂等键，若已创建将返回同一任务。")
	back := larkCallbackButton("返回修改", "default", taskDraftValue(replyID, "task_draft_back", view, ""))
	back.Confirm = larkConfirmDialog("返回修改？", "修改后再创建视为新任务；若先前已创建，可能产生重复任务。")
	discard := larkCallbackButton("丢弃草稿", "danger", taskDraftValue(replyID, "task_draft_discard", view, ""))
	discard.Confirm = larkConfirmDialog("丢弃草稿？", "草稿内容将被删除；已创建的任务不受影响。")
	return larkColumnSet{Tag: "column_set", Columns: []larkColumn{larkActionColumn(retry), larkActionColumn(back), larkActionColumn(discard)}}
}

// taskDraftSummaryElements 渲染只读状态：标题、绑定修订号的字段摘要与一条提示。
func taskDraftSummaryElements(heading, noticeLabel string, view imgateway.TaskDraftView, budget taskDraftBudget) []any {
	lines := []string{heading}
	for _, line := range view.Summary {
		lines = append(lines, escapeCardText(taskDraftText(line, budget)))
	}
	elements := []any{larkMarkdownBlock(strings.Join(lines, "\n"))}
	if view.Notice != "" {
		elements = append(elements, larkMarkdownBlock("**"+noticeLabel+"** · "+escapeCardText(taskDraftText(view.Notice, budget))))
	}
	return elements
}

type larkTaskDraftControl struct {
	DraftID     string `json:"draftId"`
	Revision    uint64 `json:"revision"`
	ViewVersion uint64 `json:"viewVersion"`
	Field       string `json:"field,omitempty"`
}

type larkTaskDraftValue struct {
	Action  string               `json:"action"`
	ReplyID string               `json:"replyId"`
	Control larkTaskDraftControl `json:"control"`
}

func taskDraftSubmitButton(label string, value larkTaskDraftValue) *larkButton {
	button := larkCallbackButton(label, "primary", value)
	button.Name = "submit_" + strings.TrimPrefix(value.Action, "control_")
	button.FormActionType = "submit"
	return button
}

func taskDraftValue(replyID, action string, view imgateway.TaskDraftView, field string) larkTaskDraftValue {
	return larkTaskDraftValue{
		Action:  action,
		ReplyID: replyID,
		Control: larkTaskDraftControl{
			DraftID:     view.DraftID,
			Revision:    view.Revision,
			ViewVersion: view.Version,
			Field:       field,
		},
	}
}

func taskDraftInput(name, label, placeholder, value string, multiline bool) *larkInput {
	input := &larkInput{
		Tag:          "input",
		Name:         name,
		MaxLength:    taskDraftInputLimit,
		Width:        "fill",
		Placeholder:  larkText(placeholder),
		DefaultValue: value,
	}
	if label != "" {
		l := larkText(label)
		input.Label = &l
	}
	if multiline {
		input.InputType, input.Rows = "multiline_text", 4
	}
	return input
}

// taskDraftShownOptions 截取前 limit 个候选；已选取值即使排在后面也保留，使下拉框能显示当前选择。
func taskDraftShownOptions(field imgateway.TaskDraftFieldView, limit int) []imgateway.TaskDraftOption {
	if limit < 0 || len(field.Options) <= limit {
		return field.Options
	}
	shown := append([]imgateway.TaskDraftOption(nil), field.Options[:limit]...)
	for _, option := range field.Options[limit:] {
		if slices.Contains(field.Values, option.Value) {
			shown = append(shown, option)
		}
	}
	return shown
}

func taskDraftOptions(options []imgateway.TaskDraftOption) []larkOption {
	rendered := make([]larkOption, 0, len(options))
	for _, option := range options {
		label := option.Label
		if option.Blocked {
			label += "（需先在 Console 配置）"
		}
		rendered = append(rendered, larkOption{Text: larkText(label), Value: option.Value})
	}
	return rendered
}

func taskDraftCountHint(field imgateway.TaskDraftFieldView, shown int, command string) string {
	if shown >= field.Total {
		return ""
	}
	return fmt.Sprintf("卡片显示 %d/%d 项，其余请使用 %s 查看与选择。", shown, field.Total, command)
}

func taskDraftKeywordHint(keyword string) string {
	if keyword == "" {
		return ""
	}
	return "（匹配“" + escapeCardText(keyword) + "”）"
}

func taskDraftEditable(value string, budget taskDraftBudget) bool {
	return utf8.RuneCountInString(value) <= taskDraftInputLimit && (budget.text < 0 || len(value) <= budget.text)
}

func taskDraftText(value string, budget taskDraftBudget) string {
	if budget.text < 0 {
		return value
	}
	if preview := platformCopyPreview(value, budget.text); preview != value {
		return preview + "…"
	}
	return value
}

func taskDraftPreview(value string, budget taskDraftBudget) string {
	limit := 512
	if budget.text >= 0 && budget.text < limit {
		limit = budget.text
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "未填写"
	}
	if preview := platformCopyPreview(value, limit); preview != value {
		return preview + "…"
	}
	return value
}

func emptyTypeLabel(value string) string { return emptyValueLabel(value, "string") }

func emptyValueLabel(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
