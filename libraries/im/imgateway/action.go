package imgateway

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

type CardActionContext struct {
	TurnID           string `json:"turnId"`
	ConversationID   string `json:"conversationId"`
	ExternalThreadID string `json:"externalThreadId"`
}

type CardPermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type CardPermission struct {
	ID      string                 `json:"id"`
	Title   string                 `json:"title"`
	Options []CardPermissionOption `json:"options"`
}

type CardQuestion struct {
	ID       string          `json:"id"`
	Message  string          `json:"message"`
	Options  []string        `json:"options,omitempty"`
	Source   string          `json:"source,omitempty"`
	Schema   json.RawMessage `json:"schema,omitempty"`
	Revision uint64          `json:"revision,omitempty"`
}

// CardAction 只携带操作意图；其中的会话与请求 ID 必须与服务端事实核对，不能授权。
type CardAction struct {
	Action           string            `json:"action"`
	ActionToken      string            `json:"actionToken,omitempty"`
	Inputs           map[string]string `json:"inputs,omitempty"`
	Control          *ControlAction    `json:"control,omitempty"`
	ReplyID          string            `json:"replyId,omitempty"`
	TurnID           string            `json:"turnId"`
	ConversationID   string            `json:"conversationId"`
	ExternalThreadID string            `json:"externalThreadId"`
	RequestID        string            `json:"requestId,omitempty"`
	OptionID         string            `json:"optionId,omitempty"`
	QuestionID       string            `json:"questionId,omitempty"`
	Answer           string            `json:"answer,omitempty"`
	Answers          json.RawMessage   `json:"answers,omitempty"`
	QuestionSource   string            `json:"questionSource,omitempty"`
	ExpectedRevision uint64            `json:"expectedRevision,omitempty"`
}

type CardActionEvent struct {
	Provider          string     `json:"provider"`
	TenantID          string     `json:"tenantId"`
	ExternalChatID    string     `json:"externalChatId"`
	ExternalMessageID string     `json:"externalMessageId"`
	SenderExternalID  string     `json:"senderExternalId"`
	EventID           string     `json:"eventId"`
	Action            CardAction `json:"action"`
}

type CardActionHandler interface {
	HandleCardAction(context.Context, CardActionEvent) error
}

func ValidCardAction(event CardActionEvent) bool {
	a := event.Action
	if a.Action == "group_schedule_confirm" || a.Action == "group_schedule_reject" {
		return validGroupScheduleProposalAction(event)
	}
	if a.ActionToken != "" || a.Action == "interaction" {
		return validInteractionAction(event)
	}
	if len(a.Inputs) > 0 {
		return false
	}
	if a.Control != nil {
		return validControlAction(event)
	}
	if a.ReplyID != "" {
		return validReplyAction(event)
	}
	if event.Provider == "" || event.TenantID == "" || event.ExternalChatID == "" || event.ExternalMessageID == "" || event.SenderExternalID == "" || a.TurnID == "" || a.ConversationID == "" || a.ExternalThreadID == "" || len(a.Answer) > 16000 || len(a.Answers) > 16000 || (a.QuestionSource != "" && a.QuestionSource != "durable") {
		return false
	}
	switch a.Action {
	case "cancel", "retry":
		return a.RequestID == "" && a.QuestionID == ""
	case "permission":
		return a.RequestID != "" && a.OptionID != ""
	case "answer":
		return a.QuestionID != "" && (strings.TrimSpace(a.Answer) != "" && a.QuestionSource == "" || a.QuestionSource == "durable" && a.ExpectedRevision > 0 && json.Valid(a.Answers))
	case "decline":
		return a.QuestionID != ""
	default:
		return false
	}
}

// validReplyAction 将回复操作与执行审批分开校验，定位与授权仍由业务核对。
func validReplyAction(event CardActionEvent) bool {
	a := event.Action
	if event.Provider == "" || event.TenantID == "" || event.ExternalChatID == "" || event.ExternalMessageID == "" || event.SenderExternalID == "" || len(a.ReplyID) > 200 || a.TurnID != "" || a.ConversationID != "" || a.ExternalThreadID != "" || a.RequestID != "" || a.OptionID != "" || a.QuestionID != "" || a.QuestionSource != "" || a.ExpectedRevision != 0 || len(a.Answers) != 0 {
		return false
	}
	switch a.Action {
	case "reply_regenerate":
		return a.Answer == ""
	case "reply_followup":
		return strings.TrimSpace(a.Answer) != "" && len(a.Answer) <= 16000
	default:
		return false
	}
}

func validControlAction(event CardActionEvent) bool {
	a, c := event.Action, event.Action.Control
	if event.Provider == "" || event.TenantID == "" || event.ExternalChatID == "" || event.ExternalMessageID == "" || event.SenderExternalID == "" || a.ReplyID == "" || len(a.ReplyID) > 200 || c == nil || a.TurnID != "" || a.ConversationID != "" || a.ExternalThreadID != "" || a.RequestID != "" || a.OptionID != "" || a.QuestionID != "" || a.Answer != "" || len(a.Answers) != 0 || a.QuestionSource != "" || a.ExpectedRevision != 0 || len(c.Value) > 1000 || len(c.Text) > 16000 || len(c.Answers) > 16000 {
		return false
	}
	if strings.HasPrefix(a.Action, "assistant_") {
		return validAssistantControl(a.Action, c)
	}
	if validate := cardControlValidator(a.Action); validate != nil {
		return validate(a.Action, c)
	}
	if c.DraftID != "" || c.ViewVersion != 0 || c.Field != "" || len(c.Inputs) != 0 {
		return false
	}
	if len(c.Values) > 0 && (a.Action != "control_agent_dispatch" || c.Value != "" || !validControlSelections(c.Values)) {
		return false
	}
	switch a.Action {
	case "control_refresh", "control_clear", "control_new":
		return c.Value == "" && c.Text == "" && c.QuestionID == "" && len(c.Answers) == 0
	case "control_model", "control_agent_leave", "control_agent_accept", "control_agent_reject":
		return c.Value != "" && c.Text == "" && c.QuestionID == "" && len(c.Answers) == 0
	case "control_agent_dispatch":
		return (c.Value != "" || len(c.Values) > 0) && strings.TrimSpace(c.Text) != "" && c.QuestionID == "" && len(c.Answers) == 0
	case "question_answer":
		return c.QuestionID != "" && c.QuestionRevision > 0 && json.Valid(c.Answers) && c.Value == "" && c.Text == ""
	case "question_decline":
		return c.QuestionID != "" && c.QuestionRevision > 0 && len(c.Answers) == 0 && c.Value == "" && c.Text == ""
	default:
		return false
	}
}

// validTaskDraftControl 只校验草稿操作的形状；草稿归属、修订号和候选由业务重新核对。
// 表单原值按需求描述上限预留字节，字段名与取值语义由业务解释。
func validTaskDraftControl(action string, c *ControlAction) bool {
	if c.DraftID == "" || len(c.DraftID) > 200 || c.Revision == 0 || c.MemberRevision != 0 || c.Text != "" || c.QuestionID != "" || c.QuestionRevision != 0 || len(c.Answers) != 0 || len(c.Inputs) > 32 {
		return false
	}
	for key, value := range c.Inputs {
		if strings.TrimSpace(key) == "" || len(key) > 100 || len(value) > 64000 {
			return false
		}
	}
	plain := c.Value == "" && len(c.Values) == 0
	switch action {
	case "task_draft_refresh", "task_draft_run", "task_draft_confirm", "task_draft_back", "task_draft_discard":
		return plain && c.Field == "" && len(c.Inputs) == 0
	case "task_draft_select":
		switch c.Field {
		case "git", "repo", "branch", "flow", "version", "model":
			return strings.TrimSpace(c.Value) != "" && len(c.Values) == 0 && len(c.Inputs) == 0
		}
		return false
	case "task_draft_knowledge":
		return c.Field == "" && c.Value == "" && len(c.Inputs) == 0 && (len(c.Values) == 0 || validControlSelections(c.Values))
	case "task_draft_text", "task_draft_inputs":
		// Field 列出表单中可编辑的全部键：缺席的键表示清空，未列出的键不得提交。
		keys := strings.Split(c.Field, ",")
		if !plain || c.Field == "" || len(keys) > 32 || !validControlSelections(keys) {
			return false
		}
		for key := range c.Inputs {
			if !slices.Contains(keys, key) {
				return false
			}
		}
		return true
	case "task_draft_search":
		keyword, ok := c.Inputs["keyword"]
		return plain && (c.Field == "repo" || c.Field == "branch") && len(c.Inputs) == 1 && ok && len(keyword) <= 200
	default:
		return false
	}
}

func validControlSelections(values []string) bool {
	if len(values) > 100 {
		return false
	}
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" || len(value) > 1000 || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

// validInteractionAction 将新事项路由与所有旧卡定位字段互斥，token 不充当业务授权。
func validInteractionAction(e CardActionEvent) bool {
	a := e.Action
	if e.Provider == "" || e.TenantID == "" || e.ExternalChatID == "" || e.ExternalMessageID == "" || e.SenderExternalID == "" || a.Action != "interaction" || len(a.ActionToken) < 32 || len(a.ActionToken) > 200 || a.Control != nil || a.ReplyID != "" || a.TurnID != "" || a.ConversationID != "" || a.ExternalThreadID != "" || a.RequestID != "" || a.QuestionID != "" || a.OptionID != "" || a.Answer != "" || len(a.Answers) != 0 || a.ExpectedRevision != 0 || a.QuestionSource != "" || len(a.Inputs) > 32 {
		return false
	}
	for k, v := range a.Inputs {
		if strings.TrimSpace(k) == "" || len(k) > 100 || len(v) > 16000 {
			return false
		}
	}
	return true
}

func validGroupScheduleProposalAction(e CardActionEvent) bool {
	if !hasRequiredProposalEnvelope(e) {
		return false
	}
	a := e.Action
	if id := strings.TrimSpace(a.RequestID); id == "" || len(a.RequestID) > 200 {
		return false
	}
	return isCleanProposalPayload(a)
}

func hasRequiredProposalEnvelope(e CardActionEvent) bool {
	return !slices.Contains([]string{e.Provider, e.TenantID, e.ExternalChatID, e.ExternalMessageID, e.SenderExternalID}, "")
}

func isCleanProposalPayload(a CardAction) bool {
	if len(a.Inputs) != 0 || a.Control != nil || len(a.Answers) != 0 {
		return false
	}
	for _, field := range []string{a.ActionToken, a.ReplyID, a.TurnID, a.ConversationID, a.ExternalThreadID, a.OptionID, a.QuestionID, a.Answer, a.QuestionSource} {
		if field != "" {
			return false
		}
	}
	return true
}
