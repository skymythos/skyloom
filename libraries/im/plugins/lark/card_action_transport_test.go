package lark

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

type CardActionEvent = imgateway.CardActionEvent
type CardActionContext = imgateway.CardActionContext
type CardPermission = imgateway.CardPermission
type CardPermissionOption = imgateway.CardPermissionOption
type CardQuestion = imgateway.CardQuestion

var (
	ErrNotFound  = imgateway.ErrNotFound
	ErrForbidden = imgateway.ErrForbidden
)

type cardActionHandlerStub struct {
	event CardActionEvent
	err   error
}

func (stub *cardActionHandlerStub) HandleCardAction(_ context.Context, event CardActionEvent) error {
	stub.event = event
	return stub.err
}

func TestSDKAdapterMapsOfficialCardActionAndUsesFormAnswer(t *testing.T) {
	handler := &cardActionHandlerStub{}
	adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant-a"}, actions: handler}
	err := adapter.handleCardAction(t.Context(), &channeltypes.CardActionEvent{
		EventID: "evt-1", ChatID: "oc-1", MessageID: "om-1", Operator: channeltypes.CardActionOperator{OpenID: "ou-1"},
		Action: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "answer", "turnId": "turn-1", "conversationId": "conversation-1", "externalThreadId": "thread-1", "questionId": "question-1", "answer": "按钮值"}, FormValue: map[string]interface{}{"answer": "表单回答"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := handler.event
	if got.Provider != "lark" || got.TenantID != "tenant-a" || got.ExternalChatID != "oc-1" || got.ExternalMessageID != "om-1" || got.SenderExternalID != "ou-1" || got.EventID != "evt-1" || got.Action.Answer != "表单回答" {
		t.Fatalf("event=%#v", got)
	}
}

func TestDecodeReplyActionsUsesInputAndRejectsMixedContracts(t *testing.T) {
	for _, test := range []struct {
		name    string
		payload channeltypes.CardActionPayload
		valid   bool
		answer  string
	}{
		{name: "followup input", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "reply_followup", "replyId": "reply-1"}, InputValue: "继续说明"}, valid: true, answer: "继续说明"},
		{name: "regenerate", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "reply_regenerate", "replyId": "reply-1"}}, valid: true},
		{name: "mixed turn", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "reply_followup", "replyId": "reply-1", "turnId": "turn-1"}, InputValue: "继续"}},
		{name: "mixed answer", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "answer", "replyId": "reply-1", "turnId": "turn-1", "conversationId": "conversation-1", "externalThreadId": "thread-1", "questionId": "question-1"}, InputValue: "继续"}},
		{name: "regenerate with input", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "reply_regenerate", "replyId": "reply-1"}, InputValue: "继续"}},
		{name: "blank followup", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "reply_followup", "replyId": "reply-1"}, InputValue: "  "}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, ok := decodeCardAction(test.payload)
			if ok != test.valid || ok && (got.ReplyID != "reply-1" || got.Answer != test.answer) {
				t.Fatalf("action=%#v valid=%v", got, ok)
			}
		})
	}
}

func TestCardActionToastDoesNotExposeHandlerError(t *testing.T) {
	if got := cardActionToastContent(errors.New("token=secret internal failure")); got != "操作暂时无法完成，请稍后重试。" {
		t.Fatalf("toast=%q", got)
	}
	if got := cardActionToastContent(ErrNotFound); got != "卡片已过期，请刷新后重试。" {
		t.Fatalf("toast=%q", got)
	}
	if got := cardActionToastContent(imgateway.ErrInvalid); got != "输入内容不符合要求，请检查必填项和选项后重试。" {
		t.Fatalf("invalid input toast=%q", got)
	}
}

func TestSDKAdapterMapsDurableQuestionAnswerAndDecline(t *testing.T) {
	for _, test := range []struct {
		name, action string
		form         map[string]interface{}
		wantAnswers  string
	}{
		{name: "answer", action: "answer", form: map[string]interface{}{"count": "3", "enabled": "true", "labels": []interface{}{"a", "b"}}, wantAnswers: `{"count":"3","enabled":"true","labels":["a","b"]}`},
		{name: "decline", action: "decline", form: nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := &cardActionHandlerStub{}
			adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant-a"}, actions: handler}
			err := adapter.handleCardAction(t.Context(), &channeltypes.CardActionEvent{EventID: "evt-1", ChatID: "oc-1", MessageID: "om-1", Operator: channeltypes.CardActionOperator{OpenID: "ou-1", TenantKey: "tenant-a"}, Action: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": test.action, "turnId": "turn-1", "conversationId": "conversation-1", "externalThreadId": "thread-1", "questionId": "question-1", "questionSource": "durable", "expectedRevision": float64(7)}, FormValue: test.form}})
			if err != nil {
				t.Fatal(err)
			}
			got := handler.event.Action
			if got.QuestionSource != "durable" || got.ExpectedRevision != 7 || got.Action != test.action {
				t.Fatalf("action=%#v", got)
			}
			if test.wantAnswers != "" && string(got.Answers) != test.wantAnswers {
				t.Fatalf("answers=%s", got.Answers)
			}
		})
	}
}

func TestSDKAdapterRejectsMismatchedCardActionTenant(t *testing.T) {
	handler := &cardActionHandlerStub{}
	adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant-a"}, actions: handler}
	err := adapter.handleCardAction(t.Context(), &channeltypes.CardActionEvent{Operator: channeltypes.CardActionOperator{OpenID: "ou-1", TenantKey: "tenant-b"}})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("err=%v", err)
	}
}

func TestRenderProgressCardRendersCallbackValuesForActions(t *testing.T) {
	raw, err := RenderProgressCard(ProgressCard{TurnStatus: "running", ActionContext: &CardActionContext{TurnID: "turn-1", ConversationID: "conversation-1", ExternalThreadID: "thread-1"}, Permission: &CardPermission{ID: "request-1", Title: "允许读取", Options: []CardPermissionOption{{ID: "allow", Name: "允许"}}}, Question: &CardQuestion{ID: "question-1", Message: "继续吗？", Options: []string{"继续"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"schema":"2.0"`, `"type":"callback"`, `"action":"permission"`, `"action":"answer"`, `"action":"cancel"`, `"externalThreadId":"thread-1"`} {
		if !containsCardJSON(raw, want) {
			t.Fatalf("card missing %s: %s", want, raw)
		}
	}
}

func TestQuestionSubmitButtonBelongsToItsForm(t *testing.T) {
	for _, question := range []CardQuestion{
		{ID: "native", Message: "说明"},
		{ID: "durable", Source: "durable", Revision: 1, Schema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}}}`)},
	} {
		t.Run(question.ID, func(t *testing.T) {
			raw, err := RenderProgressCard(ProgressCard{Question: &question, ActionContext: &CardActionContext{TurnID: "turn"}})
			if err != nil {
				t.Fatal(err)
			}
			var card map[string]any
			if err = json.Unmarshal([]byte(raw), &card); err != nil {
				t.Fatal(err)
			}
			submits := 0
			var visit func(any, bool)
			visit = func(value any, inForm bool) {
				switch value := value.(type) {
				case map[string]any:
					inForm = inForm || value["tag"] == "form"
					if value["action_type"] == "form_submit" {
						submits++
						if !inForm {
							t.Error("submit button outside its form loses form_value")
						}
					}
					for _, child := range value {
						visit(child, inForm)
					}
				case []any:
					for _, child := range value {
						visit(child, inForm)
					}
				}
			}
			visit(card, false)
			if submits != 1 {
				t.Fatalf("submit buttons=%d", submits)
			}
		})
	}
}

func containsCardJSON(card, value string) bool {
	return len(card) >= len(value) && contains(card, value)
}
func contains(card, value string) bool {
	for i := 0; i+len(value) <= len(card); i++ {
		if card[i:i+len(value)] == value {
			return true
		}
	}
	return false
}
