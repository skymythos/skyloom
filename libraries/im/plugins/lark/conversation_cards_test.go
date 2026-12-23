package lark

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

func TestRenderSessionControlCardUsesAuthorizedProjection(t *testing.T) {
	view := &imgateway.SessionControlView{
		Revision: 7, Mode: "Agent 会话", Target: "项目", ConversationID: "conversation-1",
		Model:            &imgateway.ModelRef{GatewayID: "gateway", Model: "model-a"},
		Models:           []imgateway.ModelOption{{ID: "model-a", Label: "模型 A", Ref: imgateway.ModelRef{GatewayID: "gateway", Model: "model-a"}}},
		ContextUsage:     &imgateway.ContextUsageView{UsedTokens: 1234, CapacityTokens: 8000, Estimated: true},
		Members:          []imgateway.AgentMemberView{{ID: "member-1", Name: "研究员", State: "idle", Revision: 3, CanLeave: true}},
		Agents:           []imgateway.AgentOption{{ID: "agent-2", Name: "代码审查"}},
		PendingQuestions: 2, CanClear: true, CanNew: true,
	}
	card, err := renderPlatformReply(imgateway.Reply{ID: "control-1", View: &imgateway.ConversationView{Control: view}})
	if err != nil || len(card) > platformCardLimitBytes {
		t.Fatalf("bytes=%d err=%v", len(card), err)
	}
	for _, want := range []string{"control_model", "control_agent_dispatch", "control_agent_leave", "control_clear", "control_new", "control_refresh", "model-a", "member-1", "1234 Token", "待回答问题：2", `"form_action_type":"submit"`} {
		if !strings.Contains(card, want) {
			t.Fatalf("missing %q in %s", want, card)
		}
	}
	if view.Mode != "Agent 会话" || !strings.Contains(card, "SkyBot会话") || strings.Contains(card, "Agent 会话") {
		t.Fatalf("legacy mode display mapping changed source value or label: mode=%q card=%s", view.Mode, card)
	}
}

func TestConversationModeLabelMapsLegacyAgentSession(t *testing.T) {
	for _, mode := range []string{"Agent", "Agent 会话", "Agent Session"} {
		view := &imgateway.SessionControlView{Revision: 1, Mode: mode, Target: "项目"}
		card, err := renderPlatformReply(imgateway.Reply{ID: "control-mode", View: &imgateway.ConversationView{Control: view}})
		if err != nil || !strings.Contains(card, "SkyBot会话") || strings.Contains(card, mode) || view.Mode != mode {
			t.Fatalf("mode %q rendered card=%s err=%v saved mode=%q", mode, card, err, view.Mode)
		}
	}
}

func TestRenderSessionControlCardBeforeFirstTurnKeepsSelectedModel(t *testing.T) {
	view := &imgateway.SessionControlView{Revision: 1, Mode: "Agent 会话", Target: "项目", Model: &imgateway.ModelRef{GatewayID: "gateway", Model: "model-offline"}}
	card, err := renderPlatformReply(imgateway.Reply{ID: "control-new-session", View: &imgateway.ConversationView{Control: view}})
	if err != nil || !strings.Contains(card, "model-offline（当前不可选）") || !strings.Contains(card, "control_refresh") {
		t.Fatalf("card=%s err=%v", card, err)
	}
}

func TestControlCardSupportsMultipleAgentSelections(t *testing.T) {
	card, err := renderPlatformReply(imgateway.Reply{ID: "control", View: &imgateway.ConversationView{Control: &imgateway.SessionControlView{
		Revision: 1, Agents: []imgateway.AgentOption{{ID: "a", Name: "架构师"}, {ID: "b", Name: "审查员"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(card, `"tag":"multi_select_static"`) {
		t.Fatal("协作成员仍使用单选控件")
	}
	var payload channeltypes.CardActionPayload
	if err := json.Unmarshal([]byte(`{"value":{"action":"control_agent_dispatch","replyId":"control","control":{"revision":1}},"form_value":{"agents":["a","b"],"task":"审查设计"}}`), &payload); err != nil {
		t.Fatal(err)
	}
	action, ok := decodeCardAction(payload)
	if !ok || action.Control == nil {
		t.Fatal("拒绝了原生多选数组回调")
	}
	raw, _ := json.Marshal(action.Control)
	if !strings.Contains(string(raw), `"values":["a","b"]`) {
		t.Fatalf("多选未完整保留：%s", raw)
	}
}

func TestConversationCardsOmitTitleBar(t *testing.T) {
	for _, reply := range []imgateway.Reply{
		{ID: "notice", Text: "已切换到 SkyBot"},
		{ID: "answer", Text: "审查完成", AnswerActions: true, View: &imgateway.ConversationView{Answer: &imgateway.AnswerView{Agent: "审查员", State: "succeeded"}}},
		{ID: "control", View: &imgateway.ConversationView{Control: &imgateway.SessionControlView{Revision: 1}}},
		{ID: "question", View: &imgateway.ConversationView{Question: &imgateway.UserQuestionView{ID: "q", Revision: 1, Agent: "架构师", Message: "确认范围", State: "answered"}}},
	} {
		t.Run(reply.ID, func(t *testing.T) {
			card, err := renderPlatformReply(reply)
			if err != nil {
				t.Fatal(err)
			}
			var decoded map[string]json.RawMessage
			if err := json.Unmarshal([]byte(card), &decoded); err != nil {
				t.Fatal(err)
			}
			if _, exists := decoded["header"]; exists {
				t.Fatal("消息卡仍含重复标题栏")
			}
			if reply.View != nil && reply.View.Answer != nil && !strings.Contains(string(decoded["body"]), "审查员") {
				t.Fatal("移除标题后丢失发言成员身份")
			}
		})
	}
}

func TestAgentMultiSelectCallbackValidatesWholeSelection(t *testing.T) {
	for _, test := range []struct {
		name  string
		form  string
		valid bool
	}{
		{"multiple", `{"agents":["b","a"],"task":"检查设计"}`, true},
		{"single", `{"agents":["a"],"task":"检查设计"}`, true},
		{"legacy", `{"agent":"a","task":"检查设计"}`, true},
		{"empty", `{"agents":[],"task":"检查设计"}`, false},
		{"null", `{"agents":null,"task":"检查设计"}`, false},
		{"blank", `{"agents":["a"," "],"task":"检查设计"}`, false},
		{"duplicate", `{"agents":["a","a"],"task":"检查设计"}`, false},
		{"mixed types", `{"agents":["a",2],"task":"检查设计"}`, false},
		{"scalar", `{"agents":"a","task":"检查设计"}`, false},
		{"mixed fields", `{"agents":["a"],"agent":"b","task":"检查设计"}`, false},
		{"missing task", `{"agents":["a"]}`, false},
		{"blank task", `{"agents":["a"],"task":" "}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var payload channeltypes.CardActionPayload
			raw := `{"value":{"action":"control_agent_dispatch","replyId":"control","control":{"revision":1}},"form_value":` + test.form + `}`
			if err := json.Unmarshal([]byte(raw), &payload); err != nil {
				t.Fatal(err)
			}
			action, ok := decodeCardAction(payload)
			if ok != test.valid {
				t.Fatalf("valid=%v action=%#v", ok, action)
			}
			if ok && len(action.Control.Values) == 2 && action.Control.Values[0] != "a" {
				t.Fatal("未规范化多选顺序")
			}
		})
	}
}

func TestRenderQuestionCardOnlyAllowsPendingResponse(t *testing.T) {
	question := &imgateway.UserQuestionView{ID: "q-1", Revision: 4, Agent: "研究员", Message: "选择范围", Schema: json.RawMessage(`{"type":"object","properties":{"scope":{"type":"string","enum":["全部","部分"]},"detail":{"type":"string"}},"required":["scope"]}`), State: "pending", CanDecline: true}
	card, err := renderPlatformReply(imgateway.Reply{ID: "question-card", View: &imgateway.ConversationView{Question: question}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"question_answer", "question_decline", "select_static", `"name":"detail"`, `"required":true`, `"form_action_type":"submit"`} {
		if !strings.Contains(card, want) {
			t.Fatalf("pending question missing %q: %s", want, card)
		}
	}
	question.State = "answered"
	card, err = renderPlatformReply(imgateway.Reply{ID: "question-card", View: &imgateway.ConversationView{Question: question}})
	if err != nil || strings.Contains(card, "question_answer") || strings.Contains(card, "question_decline") {
		t.Fatalf("closed question still actionable: %s err=%v", card, err)
	}
}

func TestDecodeControlActionsSeparatesSelectAndFormPayloads(t *testing.T) {
	cases := []struct {
		name    string
		payload channeltypes.CardActionPayload
		valid   bool
		value   string
		text    string
	}{
		{name: "model", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "control_model", "replyId": "r", "control": map[string]interface{}{"revision": float64(7)}}, Option: "model-a"}, valid: true, value: "model-a"},
		{name: "dispatch", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "control_agent_dispatch", "replyId": "r", "control": map[string]interface{}{"revision": float64(7)}}, FormValue: map[string]interface{}{"agent": "agent-2", "task": "检查代码"}}, valid: true, value: "agent-2", text: "检查代码"},
		{name: "question", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "question_answer", "replyId": "r", "control": map[string]interface{}{"questionId": "q-1", "questionRevision": float64(4)}}, FormValue: map[string]interface{}{"scope": "全部"}}, valid: true},
		{name: "mixed model", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "control_model", "replyId": "r", "control": map[string]interface{}{"revision": float64(7), "value": "other"}}, Option: "model-a"}},
		{name: "mixed legacy", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "question_answer", "replyId": "r", "turnId": "turn", "control": map[string]interface{}{"questionId": "q-1", "questionRevision": float64(4)}}, FormValue: map[string]interface{}{"scope": "全部"}}},
		{name: "missing answer", payload: channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "question_answer", "replyId": "r", "control": map[string]interface{}{"questionId": "q-1", "questionRevision": float64(4)}}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, ok := decodeCardAction(test.payload)
			if ok != test.valid {
				t.Fatalf("valid=%v action=%#v", ok, got)
			}
			if ok && (got.Control == nil || got.Control.Value != test.value || got.Control.Text != test.text) {
				t.Fatalf("action=%#v", got)
			}
		})
	}
}

func TestOversizedConversationCardsKeepUsableFallback(t *testing.T) {
	models := make([]imgateway.ModelOption, 60)
	members := make([]imgateway.AgentMemberView, 60)
	for i := range models {
		models[i] = imgateway.ModelOption{ID: "model-" + strings.Repeat("x", 80) + string(rune('a'+i%26)), Label: strings.Repeat("模型", 160)}
		members[i] = imgateway.AgentMemberView{ID: "member-" + string(rune('a'+i%26)), Name: strings.Repeat("成员", 130), State: "idle"}
	}
	control := &imgateway.SessionControlView{Revision: 1, Mode: "Agent", Target: "项目", ConversationID: "conversation", Models: models, Members: members, CanNew: true}
	card, err := renderPlatformReply(imgateway.Reply{ID: "control-large", View: &imgateway.ConversationView{Control: control}})
	if err != nil || len(card) > platformCardLimitBytes || !strings.Contains(card, "卡片容量限制") || !strings.Contains(card, "control_refresh") {
		t.Fatalf("control bytes=%d err=%v", len(card), err)
	}
	properties := make(map[string]any, 64)
	for i := 0; i < 64; i++ {
		properties["field_"+string(rune('a'+i))] = map[string]any{"type": "string", "enum": []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}}
	}
	schema, _ := json.Marshal(map[string]any{"type": "object", "properties": properties})
	if len(schema) > 8*1024 {
		t.Fatalf("schema exceeds durable question contract: %d", len(schema))
	}
	question := &imgateway.UserQuestionView{ID: "q-large", Revision: 1, Agent: "研究员", Message: "请选择", Schema: schema, State: "pending", CanDecline: true}
	card, err = renderPlatformReply(imgateway.Reply{ID: "question-large", View: &imgateway.ConversationView{Question: question}})
	if err != nil || len(card) > platformCardLimitBytes || !strings.Contains(card, "表单超出飞书卡片容量") || strings.Contains(card, "question_answer") || !strings.Contains(card, "question_decline") {
		t.Fatalf("question bytes=%d err=%v card=%s", len(card), err, card)
	}
}
