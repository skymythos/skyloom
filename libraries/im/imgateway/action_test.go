package imgateway

import (
	"errors"
	"strings"
	"testing"
)

func TestValidTaskDraftControlShapes(t *testing.T) {
	event := func(action string, control ControlAction) CardActionEvent {
		return CardActionEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalMessageID: "message", SenderExternalID: "sender", Action: CardAction{Action: action, ReplyID: "task-draft:1", Control: &control}}
	}
	base := ControlAction{DraftID: "draft-1", Revision: 3, ViewVersion: 8}
	with := func(change func(*ControlAction)) ControlAction {
		control := base
		change(&control)
		return control
	}
	for _, test := range []struct {
		name    string
		action  string
		control ControlAction
		valid   bool
	}{
		{"run", "task_draft_run", base, true},
		{"confirm", "task_draft_confirm", base, true},
		{"select", "task_draft_select", with(func(c *ControlAction) { c.Field, c.Value = "branch", "main" }), true},
		{"knowledge", "task_draft_knowledge", with(func(c *ControlAction) { c.Values = []string{"kb-1", "kb-2"} }), true},
		{"knowledge cleared", "task_draft_knowledge", base, true},
		{"text", "task_draft_text", with(func(c *ControlAction) { c.Field, c.Inputs = "title,requirement", map[string]string{"title": "标题"} }), true},
		{"text all cleared", "task_draft_text", with(func(c *ControlAction) { c.Field = "requirement" }), true},
		{"search", "task_draft_search", with(func(c *ControlAction) { c.Field, c.Inputs = "repo", map[string]string{"keyword": ""} }), true},
		{"missing draft", "task_draft_run", with(func(c *ControlAction) { c.DraftID = "" }), false},
		{"missing revision", "task_draft_run", with(func(c *ControlAction) { c.Revision = 0 }), false},
		{"unknown action", "task_draft_other", base, false},
		{"select unknown field", "task_draft_select", with(func(c *ControlAction) { c.Field, c.Value = "title", "x" }), false},
		{"select empty", "task_draft_select", with(func(c *ControlAction) { c.Field = "git" }), false},
		{"duplicate knowledge", "task_draft_knowledge", with(func(c *ControlAction) { c.Values = []string{"kb-1", "kb-1"} }), false},
		{"text without fields", "task_draft_text", with(func(c *ControlAction) { c.Inputs = map[string]string{"title": "x"} }), false},
		{"text undeclared input", "task_draft_text", with(func(c *ControlAction) { c.Field, c.Inputs = "title", map[string]string{"requirement": "x"} }), false},
		{"text too long", "task_draft_text", with(func(c *ControlAction) {
			c.Field, c.Inputs = "requirement", map[string]string{"requirement": strings.Repeat("x", 64001)}
		}), false},
		{"search other field", "task_draft_search", with(func(c *ControlAction) { c.Field, c.Inputs = "git", map[string]string{"keyword": ""} }), false},
		{"run with value", "task_draft_run", with(func(c *ControlAction) { c.Value = "x" }), false},
		{"question fields", "task_draft_run", with(func(c *ControlAction) { c.QuestionID = "q" }), false},
		{"draft fields on control", "control_refresh", ControlAction{Revision: 1, DraftID: "draft-1"}, false},
		{"inputs on control", "control_refresh", ControlAction{Revision: 1, Inputs: map[string]string{"a": "b"}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ValidCardAction(event(test.action, test.control)); got != test.valid {
				t.Fatalf("ValidCardAction = %v, want %v", got, test.valid)
			}
		})
	}
}

func TestActionRejectionIsInvalid(t *testing.T) {
	var err error = &ActionRejection{Message: "任务名不能为空。"}
	if !errors.Is(err, ErrInvalid) || err.Error() != "任务名不能为空。" {
		t.Fatalf("rejection = %v", err)
	}
}
