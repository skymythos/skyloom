package lark

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type larkPlainText struct {
	Tag     string `json:"tag"`
	Content string `json:"content"`
}

func larkText(content string) larkPlainText {
	return larkPlainText{Tag: "plain_text", Content: content}
}

type larkMarkdown struct {
	Tag     string `json:"tag"`
	Content string `json:"content"`
}

func larkMarkdownBlock(content string) larkMarkdown {
	return larkMarkdown{Tag: "markdown", Content: content}
}

type larkConfirm struct {
	Title larkPlainText `json:"title"`
	Text  larkPlainText `json:"text"`
}

func larkConfirmDialog(title, text string) *larkConfirm {
	return &larkConfirm{Title: larkText(title), Text: larkText(text)}
}

type larkOption struct {
	Text  larkPlainText `json:"text"`
	Value string        `json:"value"`
}

type larkBehavior struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type larkButton struct {
	Tag            string         `json:"tag"`
	Type           string         `json:"type"`
	Name           string         `json:"name,omitempty"`
	FormActionType string         `json:"form_action_type,omitempty"`
	Text           larkPlainText  `json:"text"`
	Behaviors      []larkBehavior `json:"behaviors"`
	Disabled       bool           `json:"disabled,omitempty"`
	DisabledTips   *larkPlainText `json:"disabled_tips,omitempty"`
	Confirm        *larkConfirm   `json:"confirm,omitempty"`
}

type larkColumn struct {
	Tag      string `json:"tag"`
	Width    string `json:"width"`
	Weight   int    `json:"weight"`
	Elements []any  `json:"elements"`
}

type larkColumnSet struct {
	Tag     string       `json:"tag"`
	Columns []larkColumn `json:"columns"`
}

type larkForm struct {
	Tag      string `json:"tag"`
	Name     string `json:"name"`
	Elements []any  `json:"elements"`
}

type larkInput struct {
	Tag          string         `json:"tag"`
	ElementID    string         `json:"element_id,omitempty"`
	Name         string         `json:"name,omitempty"`
	Required     bool           `json:"required,omitempty"`
	InputType    string         `json:"input_type,omitempty"`
	Rows         int            `json:"rows,omitempty"`
	MaxLength    int            `json:"max_length,omitempty"`
	Width        string         `json:"width,omitempty"`
	Placeholder  larkPlainText  `json:"placeholder"`
	Label        *larkPlainText `json:"label,omitempty"`
	DefaultValue string         `json:"default_value,omitempty"`
	Behaviors    []larkBehavior `json:"behaviors,omitempty"`
}

type larkSelectStatic struct {
	Tag           string         `json:"tag"`
	Name          string         `json:"name,omitempty"`
	Options       []larkOption   `json:"options"`
	Placeholder   larkPlainText  `json:"placeholder"`
	Behaviors     []larkBehavior `json:"behaviors,omitempty"`
	InitialOption string         `json:"initial_option,omitempty"`
}

type larkMultiSelectStatic struct {
	Tag            string        `json:"tag"`
	Name           string        `json:"name"`
	Options        []larkOption  `json:"options"`
	Placeholder    larkPlainText `json:"placeholder"`
	SelectedValues []string      `json:"selected_values,omitempty"`
}

type larkCardConfig struct {
	UpdateMulti   bool  `json:"update_multi"`
	StreamingMode *bool `json:"streaming_mode,omitempty"`
}

type larkCardHeader struct {
	Template string         `json:"template"`
	Title    larkPlainText  `json:"title"`
	Subtitle *larkPlainText `json:"subtitle,omitempty"`
}

type larkCardBody struct {
	Elements []any `json:"elements"`
}

type larkCardDocument struct {
	Schema string          `json:"schema"`
	Config larkCardConfig  `json:"config"`
	Header *larkCardHeader `json:"header,omitempty"`
	Body   larkCardBody    `json:"body"`
}

func larkCallbackButton(label, style string, value any) *larkButton {
	return &larkButton{
		Tag:       "button",
		Type:      style,
		Text:      larkText(label),
		Behaviors: []larkBehavior{{Type: "callback", Value: value}},
	}
}

func larkActionColumn(button *larkButton) larkColumn {
	return larkColumn{Tag: "column", Width: "weighted", Weight: 1, Elements: []any{button}}
}

func renderInteractionCard(reply imgateway.Reply) (string, error) {
	v := reply.Interaction
	if v == nil || v.Title == "" || reply.Streaming || reply.View != nil {
		return "", imgateway.ErrInvalid
	}
	elements := []any{larkMarkdownBlock(escapeCardText(v.Title) + "\n\n" + escapeCardText(v.Result))}
	for i, a := range v.Actions {
		if a.Label == "" || a.ActionToken == "" {
			return "", imgateway.ErrInvalid
		}
		button := larkCallbackButton(a.Label, "default", struct {
			Action      string `json:"action"`
			ActionToken string `json:"actionToken"`
		}{Action: "interaction", ActionToken: a.ActionToken})
		if a.RequiresReason {
			button.FormActionType = "submit"
			button.Name = "submit_interaction_" + strconv.Itoa(i)
			elements = append(elements, larkForm{
				Tag:  "form",
				Name: "interaction_reason_" + strconv.Itoa(i),
				Elements: []any{
					larkInput{
						Tag:         "input",
						Name:        "interaction_reason_" + strconv.Itoa(i),
						Required:    true,
						InputType:   "multiline_text",
						Placeholder: larkText("请输入原因"),
					},
					button,
				},
			})
		} else {
			elements = append(elements, button)
		}
	}
	raw, err := json.Marshal(larkCardDocument{
		Schema: "2.0",
		Config: larkCardConfig{UpdateMulti: true},
		Body:   larkCardBody{Elements: elements},
	})
	if err != nil || len(raw) > platformCardLimitBytes {
		return "", imgateway.ErrInvalid
	}
	return string(raw), nil
}

func scheduleProposalStateMeta(baseTitle, rawState string) (string, string, bool, bool) {
	switch strings.TrimSpace(rawState) {
	case "", "pending":
		return cardHeaderRunning, baseTitle + " · 待确认", true, true
	case "confirmed":
		return cardHeaderSucceeded, baseTitle + " · 已确认", false, true
	case "rejected":
		return cardHeaderFailed, baseTitle + " · 已拒绝", false, true
	case "expired":
		return cardHeaderCanceled, baseTitle + " · 已过期", false, true
	default:
		return "", "", false, false
	}
}

func validScheduleProposalReply(reply imgateway.Reply) (string, bool) {
	card := reply.ScheduleProposal
	if card == nil || reply.Streaming || reply.Setup != nil || reply.Interaction != nil || reply.View != nil {
		return "", false
	}
	id := strings.TrimSpace(card.ProposalID)
	if id == "" || strings.TrimSpace(reply.Text) == "" {
		return "", false
	}
	if _, _, _, ok := scheduleProposalStateMeta("", card.State); !ok {
		return "", false
	}
	return id, true
}

func scheduleProposalActionElements(proposalID string) larkColumnSet {
	rejectBtn := larkCallbackButton("拒绝", "default", map[string]string{
		"action":    "group_schedule_reject",
		"requestId": proposalID,
	})
	rejectBtn.Confirm = larkConfirmDialog(
		"拒绝该定时任务提案？",
		"拒绝后该提案将立即失效，不会创建或变更群定时任务。",
	)
	return larkColumnSet{
		Tag: "column_set",
		Columns: []larkColumn{
			larkActionColumn(larkCallbackButton("确认生效", "primary", map[string]string{
				"action":    "group_schedule_confirm",
				"requestId": proposalID,
			})),
			larkActionColumn(rejectBtn),
		},
	}
}

func renderScheduleProposalCard(reply imgateway.Reply) (string, error) {
	id, ok := validScheduleProposalReply(reply)
	if !ok {
		return "", imgateway.ErrInvalid
	}
	baseTitle := strings.TrimSpace(reply.ScheduleProposal.Title)
	if baseTitle == "" {
		baseTitle = "群定时任务变更提案"
	}
	template, title, pending, valid := scheduleProposalStateMeta(baseTitle, reply.ScheduleProposal.State)
	if !valid {
		return "", imgateway.ErrInvalid
	}
	elements := []any{larkMarkdownBlock(platformCardVisibleText(reply.Text))}
	if pending {
		elements = append(elements, scheduleProposalActionElements(id))
	}
	raw, err := json.Marshal(larkCardDocument{
		Schema: "2.0",
		Config: larkCardConfig{UpdateMulti: true},
		Header: &larkCardHeader{
			Template: template,
			Title:    larkText(title),
		},
		Body: larkCardBody{Elements: elements},
	})
	if err != nil || len(raw) > platformCardLimitBytes {
		return "", imgateway.ErrInvalid
	}
	return string(raw), nil
}
