package lark

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

// SetCardActionHandler installs the application-owned callback boundary before
// Start. The transport only decodes the official event and returns a safe
// acknowledgement; authorization, dedupe and durable execution stay in the
// handler supplied by the application.
func (adapter *SDKAdapter) SetCardActionHandler(handler imgateway.CardActionHandler) {
	adapter.actions = handler
}

func (adapter *SDKAdapter) handleCardAction(ctx context.Context, event *channeltypes.CardActionEvent) error {
	// 角色选择与角色卡片动作使用带连接围栏的独立入口；旧平台卡片动作不可进入角色连接。
	if adapter.roleModeEnabled() {
		if !adapter.roleGateOpen() {
			return imgateway.ErrIdentityUnverified
		}
		if event == nil || strings.TrimSpace(event.Operator.OpenID) == "" || strings.TrimSpace(event.Operator.OpenID) == adapter.config.RoleIngress.ExternalBotID {
			return imgateway.ErrForbidden
		}
		if actionValue(event.Action.Value, "action") == "role_setup" {
			return adapter.handleRoleSetup(ctx, event)
		}
		if adapter.config.RoleActions != nil {
			return adapter.handleRoleCardAction(ctx, event)
		}
		return imgateway.ErrForbidden
	}
	if adapter == nil || adapter.actions == nil || event == nil {
		return imgateway.ErrInvalid
	}
	if tenant := strings.TrimSpace(event.Operator.TenantKey); tenant != "" && tenant != adapter.config.TenantID {
		return imgateway.ErrForbidden
	}
	action, ok := decodeCardAction(event.Action)
	if !ok {
		return imgateway.ErrInvalid
	}
	return adapter.actions.HandleCardAction(ctx, imgateway.CardActionEvent{
		Provider:          adapter.config.Provider,
		TenantID:          adapter.config.TenantID,
		ExternalChatID:    strings.TrimSpace(event.ChatID),
		ExternalMessageID: strings.TrimSpace(event.MessageID),
		SenderExternalID:  cardActionOperatorID(event.Operator),
		EventID:           strings.TrimSpace(event.EventID),
		Action:            action,
	})
}

func (adapter *SDKAdapter) handleRoleCardAction(ctx context.Context, event *channeltypes.CardActionEvent) error {
	action, ok := decodeCardAction(event.Action)
	if !ok {
		return imgateway.ErrInvalid
	}
	switch action.Action {
	case "assistant_confirm", "assistant_cancel", "reply_followup", "reply_regenerate", "group_schedule_confirm", "group_schedule_reject":
	default:
		return imgateway.ErrForbidden
	}
	openID := strings.TrimSpace(event.Operator.OpenID)
	userID := strings.TrimSpace(event.Operator.UserID)
	roleEvent := imgateway.RoleCardActionEvent{
		Role:              adapter.config.RoleIngress,
		Provider:          adapter.config.Provider,
		TenantID:          adapter.config.TenantID,
		ExternalChatID:    strings.TrimSpace(event.ChatID),
		ExternalMessageID: strings.TrimSpace(event.MessageID),
		SenderExternalID:  cardActionOperatorID(event.Operator),
		SenderOpenID:      openID,
		SenderUserID:      userID,
		SenderUnionID:     adapter.resolveOperatorUnionID(ctx, openID),
		SenderTenantKey:   strings.TrimSpace(event.Operator.TenantKey),
		EventID:           strings.TrimSpace(event.EventID),
		Action:            action,
	}
	if !roleEvent.Valid() {
		return imgateway.ErrInvalid
	}
	return adapter.config.RoleActions.HandleRoleCardAction(ctx, roleEvent)
}

// handleOfficialCardAction always returns a platform response. A callback
// error is intentionally converted to a fixed toast: dependency diagnostics,
// authorization details and stale identifiers must never be disclosed to a
// shared conversation.
func (adapter *SDKAdapter) handleOfficialCardAction(ctx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
	if adapter.roleModeEnabled() && (event == nil || event.EventV2Base == nil || event.EventV2Base.Header == nil || event.EventV2Base.Header.AppID != adapter.config.AppID) {
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "error", Content: "此操作不可用。"}}, nil
	}
	err := adapter.handleCardAction(ctx, normalizeOfficialCardAction(event))
	return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: cardActionToastType(err), Content: cardActionToastContent(err)}}, nil
}

func normalizeOfficialCardAction(event *callback.CardActionTriggerEvent) *channeltypes.CardActionEvent {
	if event == nil || event.Event == nil {
		return nil
	}
	request := event.Event
	normalized := &channeltypes.CardActionEvent{Token: request.Token, Host: request.Host, DeliveryType: request.DeliveryType}
	if event.EventV2Base != nil && event.EventV2Base.Header != nil {
		normalized.EventID = event.EventV2Base.Header.EventID
	}
	if request.Context != nil {
		normalized.MessageID, normalized.ChatID = request.Context.OpenMessageID, request.Context.OpenChatID
	}
	if request.Operator != nil {
		normalized.Operator.OpenID = request.Operator.OpenID
		if request.Operator.UserID != nil {
			normalized.Operator.UserID = *request.Operator.UserID
		}
		if request.Operator.TenantKey != nil {
			normalized.Operator.TenantKey = *request.Operator.TenantKey
		}
	}
	if request.Action != nil {
		normalized.Action.Value, normalized.Action.FormValue = request.Action.Value, request.Action.FormValue
		normalized.Action.InputValue, normalized.Action.Name = request.Action.InputValue, request.Action.Name
		normalized.Action.Option, normalized.Action.Options = request.Action.Option, request.Action.Options
	}
	return normalized
}

func decodeCardAction(payload channeltypes.CardActionPayload) (imgateway.CardAction, bool) {
	value := payload.Value
	action := imgateway.CardAction{Action: actionValue(value, "action"), ReplyID: actionValue(value, "replyId"), TurnID: actionValue(value, "turnId"), ConversationID: actionValue(value, "conversationId"), ExternalThreadID: actionValue(value, "externalThreadId"), RequestID: actionValue(value, "requestId"), OptionID: actionValue(value, "optionId"), QuestionID: actionValue(value, "questionId"), Answer: actionValue(value, "answer"), QuestionSource: actionValue(value, "questionSource"), ExpectedRevision: actionUint(value, "expectedRevision")}
	if token := actionValue(value, "actionToken"); token != "" || action.Action == "interaction" {
		for key := range value {
			if key != "action" && key != "actionToken" {
				return imgateway.CardAction{}, false
			}
		}
		action.ActionToken = token
		action.Inputs = map[string]string{}
		for key, raw := range payload.FormValue {
			text, ok := raw.(string)
			if !ok {
				return imgateway.CardAction{}, false
			}
			if strings.HasPrefix(key, "interaction_reason_") {
				index, err := strconv.Atoi(strings.TrimPrefix(key, "interaction_reason_"))
				if err != nil || index < 0 || index > 100 {
					return imgateway.CardAction{}, false
				}
				key = "reason"
			}
			if _, exists := action.Inputs[key]; exists {
				return imgateway.CardAction{}, false
			}
			action.Inputs[key] = text
		}
		if payload.InputValue != "" || payload.Option != "" || len(payload.Options) > 0 {
			return imgateway.CardAction{}, false
		}
		return action, imgateway.ValidCardAction(imgateway.CardActionEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalMessageID: "message", SenderExternalID: "operator", Action: action})
	}
	if rawControl, exists := value["control"]; exists {
		control, ok := decodeControlAction(rawControl, action.Action, payload)
		if !ok {
			return imgateway.CardAction{}, false
		}
		action.Control = control
		return action, imgateway.ValidCardAction(imgateway.CardActionEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalMessageID: "message", SenderExternalID: "operator", Action: action})
	}
	if action.QuestionSource == "durable" {
		if action.Action == "answer" {
			raw, err := json.Marshal(payload.FormValue)
			if err != nil {
				return imgateway.CardAction{}, false
			}
			action.Answers = raw
		}
	} else if answer, ok := payload.FormValue["answer"].(string); ok && strings.TrimSpace(answer) != "" {
		action.Answer = answer
	} else if strings.TrimSpace(payload.InputValue) != "" {
		action.Answer = payload.InputValue
	}
	return action, imgateway.ValidCardAction(imgateway.CardActionEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalMessageID: "message", SenderExternalID: "operator", Action: action})
}

func decodeControlAction(raw any, kind string, payload channeltypes.CardActionPayload) (*imgateway.ControlAction, bool) {
	value, ok := raw.(map[string]interface{})
	if !ok {
		return nil, false
	}
	for key := range value {
		switch key {
		case "revision", "memberRevision", "value", "questionId", "questionRevision":
		case "draftId", "viewVersion", "field":
			if !stateCardControlKey(kind, key) {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	control := &imgateway.ControlAction{
		Revision: actionUint(value, "revision"), MemberRevision: actionUint(value, "memberRevision"),
		Value: actionValue(value, "value"), QuestionID: actionValue(value, "questionId"),
		QuestionRevision: actionUint(value, "questionRevision"),
		DraftID:          actionValue(value, "draftId"), ViewVersion: actionUint(value, "viewVersion"), Field: actionValue(value, "field"),
	}
	if strings.HasPrefix(kind, "assistant_") {
		return decodeAssistantControlAction(control, kind, payload, value)
	}
	if len(payload.Options) > 0 {
		return nil, false
	}
	if strings.HasPrefix(kind, "task_draft_") {
		return decodeTaskDraftAction(control, kind, payload)
	}
	switch kind {
	case "control_model":
		if control.Value != "" || payload.Option == "" || len(payload.FormValue) > 0 || payload.InputValue != "" {
			return nil, false
		}
		control.Value = strings.TrimSpace(payload.Option)
	case "control_agent_dispatch":
		if control.Value != "" || len(payload.FormValue) == 0 || payload.Option != "" || payload.InputValue != "" {
			return nil, false
		}
		task, taskOK := payload.FormValue["task"].(string)
		if !taskOK {
			return nil, false
		}
		control.Text = task
		if selected, exists := payload.FormValue["agents"]; exists {
			if _, mixed := payload.FormValue["agent"]; mixed {
				return nil, false
			}
			raw, err := json.Marshal(selected)
			if err != nil || json.Unmarshal(raw, &control.Values) != nil || len(control.Values) == 0 {
				return nil, false
			}
			// 多选没有顺序语义，规范化顺序使重复提交命中同一持久收据。
			sort.Strings(control.Values)
		} else {
			// 已发出的单选卡仍可提交，但不得与新数组同时指定。
			agent, ok := payload.FormValue["agent"].(string)
			if !ok {
				return nil, false
			}
			control.Value = strings.TrimSpace(agent)
		}
	case "question_answer":
		if len(payload.FormValue) == 0 || payload.Option != "" || payload.InputValue != "" {
			return nil, false
		}
		answers, err := json.Marshal(payload.FormValue)
		if err != nil {
			return nil, false
		}
		control.Answers = answers
	default:
		if len(payload.FormValue) > 0 || payload.Option != "" || payload.InputValue != "" {
			return nil, false
		}
	}
	return control, true
}

// decodeAssistantControlAction 只接受按钮声明的提案定位与版本；不从表单接收执行参数。
func decodeAssistantControlAction(control *imgateway.ControlAction, kind string, payload channeltypes.CardActionPayload, raw map[string]any) (*imgateway.ControlAction, bool) {
	if kind != "assistant_confirm" && kind != "assistant_cancel" {
		return nil, false
	}
	if !assistantControlKeys(raw) {
		return nil, false
	}
	if control.Revision == 0 || control.Value == "" || control.MemberRevision != 0 {
		return nil, false
	}
	if !assistantButtonPayloadEmpty(payload) {
		return nil, false
	}
	return control, true
}

func assistantControlKeys(raw map[string]any) bool {
	for key := range raw {
		switch key {
		case "revision", "value", "memberRevision":
		default:
			return false
		}
	}
	return true
}

func assistantButtonPayloadEmpty(payload channeltypes.CardActionPayload) bool {
	return len(payload.Options) == 0 && payload.Option == "" && payload.InputValue == "" && len(payload.FormValue) == 0
}

// decodeTaskDraftAction 按操作类型只读取卡片声明的表单字段（文本表单由 Field 列出）；
// 其他表单键（如提交按钮）被忽略，取值原样保留，由业务在入队前校验。
func decodeTaskDraftAction(control *imgateway.ControlAction, kind string, payload channeltypes.CardActionPayload) (*imgateway.ControlAction, bool) {
	if control.Value != "" || payload.InputValue != "" {
		return nil, false
	}
	form := func(accept func(string) bool) bool {
		for key, raw := range payload.FormValue {
			if !accept(key) {
				continue
			}
			text, ok := raw.(string)
			if !ok {
				return false
			}
			if control.Inputs == nil {
				control.Inputs = map[string]string{}
			}
			control.Inputs[key] = text
		}
		return true
	}
	switch kind {
	case "task_draft_select":
		if payload.Option == "" || len(payload.FormValue) > 0 {
			return nil, false
		}
		control.Value = strings.TrimSpace(payload.Option)
	case "task_draft_knowledge":
		if payload.Option != "" {
			return nil, false
		}
		if selected, exists := payload.FormValue[taskDraftKnowledgeName]; exists && selected != nil {
			raw, err := json.Marshal(selected)
			if err != nil || json.Unmarshal(raw, &control.Values) != nil {
				return nil, false
			}
			sort.Strings(control.Values)
		}
	case "task_draft_text", "task_draft_inputs":
		declared := strings.Split(control.Field, ",")
		if payload.Option != "" || !form(func(key string) bool { return slices.Contains(declared, key) }) {
			return nil, false
		}
	case "task_draft_search":
		name := taskDraftKeywordName + "_" + control.Field
		if payload.Option != "" || !form(func(key string) bool { return key == name }) {
			return nil, false
		}
		control.Inputs = map[string]string{taskDraftKeywordName: strings.TrimSpace(control.Inputs[name])}
	default:
		if len(payload.FormValue) > 0 || payload.Option != "" {
			return nil, false
		}
	}
	return control, true
}

func actionUint(value map[string]interface{}, key string) uint64 {
	switch raw := value[key].(type) {
	case float64:
		if raw >= 0 && raw == float64(uint64(raw)) {
			return uint64(raw)
		}
	case string:
		parsed, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
		if err == nil {
			return parsed
		}
	}
	return 0
}

func actionValue(value map[string]interface{}, key string) string {
	if raw, ok := value[key].(string); ok {
		return strings.TrimSpace(raw)
	}
	return ""
}
func cardActionOperatorID(operator channeltypes.CardActionOperator) string {
	if id := strings.TrimSpace(operator.OpenID); id != "" {
		return id
	}
	return strings.TrimSpace(operator.UserID)
}
func cardActionToastType(err error) string {
	if err == nil {
		return "success"
	}
	return "error"
}
func cardActionToastContent(err error) string {
	if err == nil {
		return "操作已收到，正在处理。"
	}
	if errors.Is(err, imgateway.ErrNotFound) {
		return "卡片已过期，请刷新后重试。"
	}
	var rejection *imgateway.ActionRejection
	if errors.As(err, &rejection) && strings.TrimSpace(rejection.Message) != "" {
		return rejection.Message
	}
	if errors.Is(err, imgateway.ErrInvalid) {
		return "输入内容不符合要求，请检查必填项和选项后重试。"
	}
	if errors.Is(err, imgateway.ErrForbidden) || errors.Is(err, imgateway.ErrConflict) || errors.Is(err, imgateway.ErrThreadRebound) {
		return "操作未被接受，请查看最新卡片。"
	}
	return "操作暂时无法完成，请稍后重试。"
}
