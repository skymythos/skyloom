package lark

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

func TestAssistantCardKeepsBodyFirstAndUnknownInsightsDistinctFromZero(t *testing.T) {
	reply := assistantReply(1, "running", "**实际回答正文**")
	raw, err := renderPlatformReply(reply)
	if err != nil {
		t.Fatal(err)
	}
	var card struct {
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err = json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatal(err)
	}
	if len(card.Body.Elements) != 4 || card.Body.Elements[0]["element_id"] != platformCardContentElementID || card.Body.Elements[0]["content"] != reply.Text {
		t.Fatalf("elements=%+v", card.Body.Elements)
	}
	for _, element := range card.Body.Elements[1:] {
		if element["tag"] != "collapsible_panel" || element["expanded"] != false {
			t.Fatalf("panel=%+v", element)
		}
	}
	for _, absent := range []string{"0 Token", "USD 0", "assistant_confirm", "assistant_cancel"} {
		if strings.Contains(raw, absent) {
			t.Fatalf("unknown/running card contains %q: %s", absent, raw)
		}
	}
	if !strings.Contains(raw, "未上报") {
		t.Fatalf("missing unknown labels: %s", raw)
	}
}

func TestAssistantCardRendersOnlyObservedInsights(t *testing.T) {
	zero, input, output, capacity, elapsed := int64(0), int64(100), int64(40), int64(200000), int64(1500)
	reply := assistantReply(2, "completed", "回答")
	reply.View.Assistant.Insights = &imgateway.AssistantInsights{
		Model: "actual-model", ThinkingSummary: "供应商公开摘要", ElapsedMillis: &elapsed, ModelMillis: &zero, ModelCalls: 2,
		Activities: []imgateway.AssistantActivityView{{ID: "tool-1", Kind: "tool", Name: "搜索知识库", State: "completed"}},
		Tokens:     &imgateway.AssistantTokenUsage{Input: &input, Output: &output, CacheRead: &zero},
		Context:    &imgateway.AssistantContextUsage{UsedTokens: &input, CapacityTokens: &capacity},
		Cost:       &llmcost.Breakdown{Status: "partial", TotalUSD: 0.0123},
	}
	raw, err := renderPlatformReply(reply)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"actual-model", "供应商公开摘要", "搜索知识库", "1.50 秒", "0.00 秒", "100 Token", "200000 Token", "0 Token", "USD 0.012300", "仅已定价部分", "组成分类：未上报"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q: %s", want, raw)
		}
	}
	for _, absent := range []string{"系统提示词", "历史消息", "raw_args", "raw_error"} {
		if strings.Contains(raw, absent) {
			t.Fatalf("fabricated/private %q", absent)
		}
	}
}

func assistantConfirmationValue(t *testing.T) map[string]any {
	t.Helper()
	raw, err := renderPlatformReply(assistantReply(7, "confirmation_required", "确认前正文"))
	if err != nil {
		t.Fatal(err)
	}
	var card map[string]any
	if err = json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatal(err)
	}
	elements := card["body"].(map[string]any)["elements"].([]any)
	columns := elements[2].(map[string]any)["columns"].([]any)
	button := columns[0].(map[string]any)["elements"].([]any)[0].(map[string]any)
	return button["behaviors"].([]any)[0].(map[string]any)["value"].(map[string]any)
}

// 卡片生成的真实 value 经过官方 SDK 回调事件、归一化和渠道解码后进入应用 handler。
func TestAssistantNativeButtonOfficialCallbackReachesHandler(t *testing.T) {
	value := assistantConfirmationValue(t)
	payload, err := json.Marshal(map[string]any{"schema": "2.0", "header": map[string]string{"event_id": "evt-assistant"}, "event": map[string]any{
		"operator": map[string]string{"open_id": "ou-user", "tenant_key": "tenant-assistant"},
		"context":  map[string]string{"open_message_id": "message-assistant", "open_chat_id": "chat-assistant"},
		"action":   map[string]any{"value": value},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var event callback.CardActionTriggerEvent
	if err = json.Unmarshal(payload, &event); err != nil {
		t.Fatal(err)
	}
	handler := &cardActionHandlerStub{}
	adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant-assistant"}, actions: handler}
	response, err := adapter.handleOfficialCardAction(t.Context(), &event)
	if err != nil || response.Toast.Type != "success" {
		t.Fatalf("response=%+v err=%v", response, err)
	}
	got := handler.event
	if got.EventID != "evt-assistant" || got.ExternalMessageID != "message-assistant" || got.Action.Action != "assistant_confirm" || got.Action.Control == nil || got.Action.Control.Revision != 7 || got.Action.Control.Value != "confirmation-1" {
		t.Fatalf("event=%+v", got)
	}
}

func TestAssistantControlRejectsInjectedExecutionFields(t *testing.T) {
	for _, injection := range []map[string]any{{"args": `{}`}, {"questionId": "unrelated"}, {"memberRevision": float64(9)}, {"revision": float64(0)}} {
		value := assistantConfirmationValue(t)
		control := value["control"].(map[string]any)
		maps.Copy(control, injection)
		if _, ok := decodeCardAction(channeltypes.CardActionPayload{Value: value}); ok {
			t.Fatalf("injected control accepted: %+v", control)
		}
	}
	value := assistantConfirmationValue(t)
	if _, ok := decodeCardAction(channeltypes.CardActionPayload{Value: value, FormValue: map[string]any{"args": `{}`}}); ok {
		t.Fatal("form args accepted")
	}
}

func TestAssistantCardBudgetPreservesBodyAndConfirmation(t *testing.T) {
	reply := assistantReply(2, "confirmation_required", strings.Repeat("长正文", 3000))
	reply.View.Assistant.Confirmation.Summary = strings.Repeat("确认摘要", 3000)
	reply.View.Assistant.Insights = &imgateway.AssistantInsights{ThinkingSummary: strings.Repeat("摘要", 10000)}
	raw, err := renderPlatformReply(reply)
	if err != nil || len(raw) > platformCardLimitBytes {
		t.Fatalf("length=%d err=%v", len(raw), err)
	}
	if assistantCardText(raw) != platformCardVisibleText(reply.Text) || !strings.Contains(raw, "assistant_confirm") {
		t.Fatalf("lost body or confirmation: %s", raw)
	}
}

func TestAssistantAnswerActionsOnlyAppearOnAuthorizedCompletedCard(t *testing.T) {
	for _, state := range []string{"running", "confirmation_required", "executing", "reporting", "unknown", "cancelled", "completed"} {
		t.Run(state, func(t *testing.T) {
			reply := assistantReply(2, state, "完整回答")
			reply.AnswerActions = true
			raw, err := renderPlatformReply(reply)
			if err != nil {
				t.Fatal(err)
			}
			for _, action := range []string{"reply_followup", "reply_regenerate", "reply_copy_panel"} {
				if strings.Contains(raw, action) != (state == "completed") {
					t.Fatalf("state=%s action=%s card=%s", state, action, raw)
				}
			}
		})
	}
	for _, reply := range []imgateway.Reply{assistantReply(2, "completed", "正文"), {ID: " ", Text: "正文", AnswerActions: true, View: &imgateway.ConversationView{Assistant: &imgateway.AssistantTurnView{TurnID: "turn", Version: 2, State: "completed"}}}} {
		raw, err := renderPlatformReply(reply)
		if err != nil || strings.Contains(raw, "reply_followup") {
			t.Fatalf("unauthorized answer actions: %s err=%v", raw, err)
		}
	}
}

func TestAssistantCompletedAnswerActionsPreserveBodyAndInsightOrder(t *testing.T) {
	reply := assistantReply(2, "completed", "**完整回答**")
	reply.AnswerActions = true
	raw, err := renderPlatformReply(reply)
	if err != nil {
		t.Fatal(err)
	}
	var card struct {
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err = json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatal(err)
	}
	elements := card.Body.Elements
	if len(elements) != 7 || elements[0]["content"] != reply.Text {
		t.Fatalf("elements=%+v", elements)
	}
	for index, id := range []string{"assistant_execution", "assistant_context", "assistant_usage", "reply_followup_panel", "reply_copy_panel"} {
		position := index + 1
		if index > 2 {
			position++
		}
		if elements[position]["element_id"] != id {
			t.Fatalf("position %d should be %s: %+v", position, id, elements[position])
		}
	}
}

func TestAssistantCompletedLongAnswerActionsStayWithinCardBudget(t *testing.T) {
	for _, text := range []string{strings.Repeat("带`引号\\", 5000), strings.Repeat("`", 40*1024), strings.Repeat("界\n\t\u0000", 10*1024)} {
		reply := assistantReply(2, "completed", text)
		reply.AnswerActions = true
		reply.View.Assistant.Insights = &imgateway.AssistantInsights{ThinkingSummary: strings.Repeat("公开摘要", 3000)}
		raw, err := renderPlatformReply(reply)
		if err != nil || len(raw) > platformCardLimitBytes {
			t.Fatalf("bytes=%d err=%v", len(raw), err)
		}
		for _, action := range []string{"reply_followup", "reply_regenerate", "reply_copy_panel"} {
			if !strings.Contains(raw, action) {
				t.Fatalf("long answer missing %s", action)
			}
		}
		if assistantCardText(raw) != platformCardVisibleText(text) {
			t.Fatal("answer actions displaced original body")
		}
	}
}

func TestAssistantFoldedTitlesAndRatiosUseKnownObservations(t *testing.T) {
	elapsed, used, capacity, input, cache := int64(1500), int64(50000), int64(200000), int64(100), int64(80)
	insights := &imgateway.AssistantInsights{ElapsedMillis: &elapsed,
		Context: &imgateway.AssistantContextUsage{UsedTokens: &used, CapacityTokens: &capacity},
		Tokens:  &imgateway.AssistantTokenUsage{Input: &input, CacheRead: &cache},
		Cost:    &llmcost.Breakdown{Status: "partial", TotalUSD: 0.0123},
	}
	reply := assistantReply(2, "completed", "正文")
	reply.View.Assistant.Insights = insights
	raw, err := renderPlatformReply(reply)
	if err != nil {
		t.Fatal(err)
	}
	var card struct {
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err = json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, element := range card.Body.Elements[1:] {
		titles = append(titles, element["header"].(map[string]any)["title"].(map[string]any)["content"].(string))
	}
	if titles[0] != "执行过程 · 1.50 秒" || titles[1] != "上下文 · 50000 / 200000 Token · 25%" || !strings.Contains(titles[2], "输入 100") || !strings.Contains(titles[2], "目录估算 USD 0.012300（仅已定价部分）") {
		t.Fatalf("titles=%+v", titles)
	}
	for _, want := range []string{"上下文占用比例：25%", "缓存命中率：80%", "费用（目录估算）：USD 0.012300"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q: %s", want, raw)
		}
	}
}

func TestAssistantRatiosAndTitlesDoNotInventMissingValues(t *testing.T) {
	zero, positive := int64(0), int64(100)
	for _, values := range [][2]*int64{{nil, &positive}, {&positive, nil}, {&positive, &zero}} {
		if got := assistantRatio(values[0], values[1]); got != "未上报" {
			t.Fatalf("ratio=%s for %+v", got, values)
		}
	}
	if got := assistantRatio(&zero, &positive); got != "0%" {
		t.Fatalf("reported zero ratio=%s", got)
	}
	if got := assistantExecutionTitle(&imgateway.AssistantInsights{}); got != "执行过程" {
		t.Fatalf("missing elapsed title=%s", got)
	}
	if got := assistantContextTitle(nil); got != "上下文" {
		t.Fatalf("missing context title=%s", got)
	}
	if got := assistantUsageTitle(&imgateway.AssistantInsights{}); got != "用量与费用" {
		t.Fatalf("missing usage title=%s", got)
	}
}

func TestAssistantTinyCostRemainsPositiveAndActivityStatesAreDistinct(t *testing.T) {
	reply := assistantReply(2, "completed", "正文")
	reply.View.Assistant.Insights = &imgateway.AssistantInsights{Cost: &llmcost.Breakdown{Status: "complete", TotalUSD: 0.000000001}}
	raw, err := renderPlatformReply(reply)
	if err != nil || !strings.Contains(raw, "目录估算") || !strings.Contains(raw, "USD 1e-09") || strings.Contains(raw, "USD 0.000000") {
		t.Fatalf("tiny cost=%s err=%v", raw, err)
	}
	for state, label := range map[string]string{"started": "执行中", "completed": "已完成", "failed": "失败", "awaiting_confirmation": "待确认", "accepted": "已受理", "rejected": "已拒绝", "unknown": "结果未确认"} {
		if got := assistantActivityState(state); got != label {
			t.Fatalf("state=%s got=%s", state, got)
		}
	}
}
