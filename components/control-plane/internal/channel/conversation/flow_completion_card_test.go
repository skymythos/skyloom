package conversation_test

import (
	"context"
	"encoding/json"
	"fmt"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"strings"
	"testing"
)

func TestPlatformFlowCompletionDeliversNativeCardWithRecordedMetrics(t *testing.T) {
	for _, provider := range []string{"lark", "feishu"} {
		t.Run(provider, func(t *testing.T) {
			result := "**纽约天气**\n\n| 温度 | 天气 |\n| --- | --- |\n| 5°C | 阴雨 |"
			event := runEvent("cowork.run.succeeded", "private-card", fmt.Sprintf(`"definitionName":"天气","executionGeneration":1,"conclusion":%q,"activeMillis":23321,"usage":{"costMicros":42,"costKnown":true},"deliverTo":{"platformBotId":"platform-bot-current","externalUserId":"ou_me"}`, result))
			fixture := newFlowDeliveryFixtureForProvider(t, provider, event)
			fixture.application.SetPlatformFlowAuthorizer(func(context.Context, conversation.OutboxPayload) (conversation.ChatLocator, error) {
				return conversation.ChatLocator{Provider: provider, TenantID: "tenant-a"}, nil
			})
			fixture.relayOnce(t)
			fixture.deliver(t, 2)
			sends := fixture.lark.received()
			if len(sends) != 1 || sends[0].Body["msg_type"] != "interactive" || sends[0].ReceiveIDType != "open_id" || sends[0].Body["receive_id"] != "ou_me" {
				t.Fatalf("wrong private delivery: %+v", sends)
			}
			card := completionCard(t, sends[0])
			if card["schema"] != "2.0" || card["header"].(map[string]any)["template"] != "green" {
				t.Fatalf("wrong completion card: %+v", card)
			}
			text := sends[0].content(t)
			for _, want := range []string{"流程「天气」已完成", result, "23s", "< US$0.01", "执行耗时", "成本", "查看运行", fakeLarkRunLink + "private-card"} {
				if !strings.Contains(text, want) {
					t.Fatalf("card lacks %q: %s", want, text)
				}
			}
			fixture.requireNoUnexpectedCalls(t)
		})
	}
}

func completionCard(t *testing.T, send fakeLarkRequest) map[string]any {
	t.Helper()
	var card map[string]any
	if err := json.Unmarshal([]byte(send.Body["content"].(string)), &card); err != nil {
		t.Fatal(err)
	}
	return card
}

func TestCompletionCardKeepsMissingCostDistinctFromRecordedZero(t *testing.T) {
	for _, test := range []struct {
		name, data, duration, cost string
	}{
		{"missing", "", "未记录", "未记录"},
		{"zero", `,"activeMillis":0,"usage":{"costMicros":0,"costKnown":true}`, "0ms", "US$0.00"},
		{"unpriced", `,"activeMillis":61001,"usage":{"costMicros":0,"costKnown":false}`, "1m 1s", "未记录"},
		{"partial", `,"usage":{"costMicros":1234,"costKnown":false}`, "未记录", "≥ US$0.001234（部分调用未计价）"},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := `{"runId":"metrics","deliverTo":{"externalChatId":"group-1"}` + test.data + `}`
			completion, ok := conversation.ParseFlowCompletion(flowEventBody("cowork.run.succeeded", data))
			if !ok {
				t.Fatal("invalid fixture")
			}
			view := conversation.FlowCompletionView(completion, "https://console.test")
			if view.Duration != test.duration || view.Cost != test.cost {
				t.Fatalf("statistics=%q/%q, want %q/%q", view.Duration, view.Cost, test.duration, test.cost)
			}
		})
	}
}

func TestFailedAndCanceledCompletionCardsDoNotPresentEarlierSuccessAsResult(t *testing.T) {
	for _, status := range []string{"failed", "canceled"} {
		t.Run(status, func(t *testing.T) {
			event := runEvent("cowork.run."+status, "stopped", `"definitionName":"天气","status":"`+status+`","conclusion":"EARLIER_SUCCESS","failure":"节点查询失败","activeMillis":1200,"deliverTo":{"externalChatId":"group-1"}`)
			fixture := newFlowDeliveryFixture(t, event)
			fixture.relayOnce(t)
			fixture.deliver(t, 1)
			sends := fixture.lark.received()
			if len(sends) != 1 || sends[0].Body["msg_type"] != "interactive" {
				t.Fatal(sends)
			}
			text := sends[0].content(t)
			if strings.Contains(text, "EARLIER_SUCCESS") || !strings.Contains(text, "1.2s") || !strings.Contains(text, "未记录") {
				t.Fatal(text)
			}
			if status == "failed" && !strings.Contains(text, "失败原因：节点查询失败") {
				t.Fatal(text)
			}
		})
	}
}

func TestCompletionCardMakesSourceTruncationVisibleWithRunLink(t *testing.T) {
	fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "long-result", `"definitionName":"报告","conclusion":"报告预览","conclusionTruncated":true,"deliverTo":{"externalChatId":"group-1"}`))
	fixture.relayOnce(t)
	fixture.deliver(t, 1)
	sends := fixture.lark.received()
	if len(sends) != 1 {
		t.Fatal(sends)
	}
	text := sends[0].content(t)
	for _, want := range []string{"报告预览", "卡片仅展示部分内容", "查看运行", fakeLarkRunLink + "long-result"} {
		if !strings.Contains(text, want) {
			t.Fatalf("truncated result lacks %q: %s", want, text)
		}
	}
}

func TestFlowCompletionCardDoesNotActivateMentionsFromResult(t *testing.T) {
	result := "**天气报告**\n\n<at id=all></at>\n<at id=ou_user>用户</at>\n\n| 温度 |\n| --- |\n| 5°C |"
	fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "passive-result", fmt.Sprintf(`"definitionName":"天气","conclusion":%q,"deliverTo":{"externalChatId":"group-1"}`, result)))
	fixture.relayOnce(t)
	fixture.deliver(t, 1)
	sends := fixture.lark.received()
	if len(sends) != 1 || sends[0].Body["msg_type"] != "interactive" {
		t.Fatal(sends)
	}
	text := sends[0].content(t)
	for _, want := range []string{"**天气报告**", "&lt;at id=all>", "&lt;at id=ou_user>", "| 温度 |\n| --- |\n| 5°C |", "状态：已完成"} {
		if !strings.Contains(text, want) {
			t.Fatalf("card lost inert display %q: %s", want, text)
		}
	}
	if strings.Contains(strings.ToLower(text), "<at") {
		t.Fatal("result activated a native mention", text)
	}
}
