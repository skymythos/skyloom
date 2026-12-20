package lark

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestFlowCompletionCardBoundsEncodedResultButKeepsStatisticsAndRunLink(t *testing.T) {
	view := imgateway.FlowCompletionView{RunID: "run-1", Title: "流程「天气」", Status: "succeeded",
		Duration: "23s", Cost: "< US$0.01", RunURL: "https://console.test/w/ws/agents/runs/run-1",
		Result: strings.Repeat("<>&\"纽约😀", 12000)}
	raw, err := renderFlowCompletionCard(view)
	if err != nil || len(raw) > platformCardLimitBytes || !utf8.ValidString(raw) {
		t.Fatalf("card=%d bytes, err=%v", len(raw), err)
	}
	var card map[string]any
	if err := json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatal(err)
	}
	if card["schema"] != "2.0" {
		t.Fatal(card["schema"])
	}
	for _, want := range []string{"执行耗时", "23s", "成本", "US$0.01", "查看运行", view.RunURL, "完整结果请在控制台对应运行中查看"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("large card lost %q", want)
		}
	}
	if strings.Contains(raw, "answer-file") || strings.Contains(raw, "Markdown 文件将") {
		t.Fatal("completion card promised a nonexistent attachment")
	}
}

func TestFlowCompletionCardReflectsFailureAndRequiresValidTerminalView(t *testing.T) {
	for status, template := range map[string]string{"failed": "red", "canceled": "grey"} {
		raw, err := renderFlowCompletionCard(imgateway.FlowCompletionView{RunID: "run", Title: "流程", Status: status, Result: "OLD_SUCCESS", Failure: "查询失败", RunURL: "javascript:alert(1)"})
		if err != nil || strings.Contains(raw, "OLD_SUCCESS") || strings.Contains(raw, "open_url") || !strings.Contains(raw, `"template":"`+template+`"`) {
			t.Fatal(raw, err)
		}
		if status == "failed" && !strings.Contains(raw, "失败原因：查询失败") {
			t.Fatal(raw)
		}
		if !strings.Contains(raw, "未记录") {
			t.Fatal("missing statistics became zero", raw)
		}
	}
	if _, err := renderFlowCompletionCard(imgateway.FlowCompletionView{RunID: "run", Title: "流程", Status: "running"}); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatal("nonterminal completion accepted", err)
	}
}

func TestFlowCompletionCardStatesAreExplicitWithoutColor(t *testing.T) {
	for status, want := range map[string]string{"succeeded": "状态：已完成", "failed": "状态：执行失败", "canceled": "状态：已取消"} {
		raw, err := renderFlowCompletionCard(imgateway.FlowCompletionView{RunID: "run", Title: "流程「天气」", Status: status})
		if err != nil {
			t.Fatal(err)
		}
		var card map[string]any
		if err := json.Unmarshal([]byte(raw), &card); err != nil {
			t.Fatal(err)
		}
		header := card["header"].(map[string]any)
		if header["subtitle"].(map[string]any)["content"] != want {
			t.Fatalf("%s has no explicit state: %#v", status, header)
		}
	}
}

func TestFlowDisplayMarkdownKeepsFormattingButMakesNativeMentionsInert(t *testing.T) {
	for _, test := range []struct{ source, want string }{
		{`<at id=all></at>`, `&lt;at id=all>&lt;/at>`},
		{`<at id="ou_user">用户</at>`, `&lt;at id="ou_user">用户&lt;/at>`},
		{`<at email=user@example.test></at>`, `&lt;at email=user@example.test>&lt;/at>`},
		{`<at ids=one,two/>`, `&lt;at ids=one,two/>`},
		{"<AT\nid=all></AT>", "&lt;AT\nid=all>&lt;/AT>"},
		{"**报告**\n\n| 温度 |\n| --- |\n| 5°C |\n<br/>", "**报告**\n\n| 温度 |\n| --- |\n| 5°C |\n<br/>"},
		{`<atom>文本</atom>`, `<atom>文本</atom>`},
	} {
		if got := flowDisplayMarkdown(test.source); got != test.want {
			t.Errorf("display Markdown=%q, want %q", got, test.want)
		}
	}
}

type flowCardPostStub struct {
	flowPostStub
	card string
}

func (p *flowCardPostStub) PostCard(ctx context.Context, receiveType, receiveID, card, uuid string) error {
	p.card = card
	return p.Post(ctx, receiveType, receiveID, "card", uuid)
}

func TestPlatformCompletionCardRetainsPrivateTargetAuthorizationAndGenerationDedupe(t *testing.T) {
	adapter, transport, payload := sdkDeliveryFixture(t)
	poster := &flowCardPostStub{}
	adapter.flow = poster
	payload.RunID, payload.PlatformBotID, payload.ExternalChatID, payload.ExternalUserID = "run", "platform-bot-current", "", "ou_me"
	payload.ExecutionGeneration, payload.Text = 1, "done"
	payload.FlowCompletion = &imgateway.FlowCompletionView{RunID: "run", Title: "流程已完成", Status: "succeeded", Result: "done"}
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil || poster.card == "" || poster.receiveType != "open_id" || poster.receiveID != "ou_me" || transport.sent != nil {
		t.Fatalf("card=%s target=%s/%s err=%v", poster.card, poster.receiveType, poster.receiveID, err)
	}
	first := poster.uuid
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil || poster.uuid != first {
		t.Fatal("retry changed native-message identity", err)
	}
	payload.ExecutionGeneration = 2
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil || poster.uuid == first {
		t.Fatal("new execution reused old native-message identity", err)
	}
	adapter.config.AuthorizeDelivery = func(context.Context, imgateway.Outbox) error { return imgateway.ErrForbidden }
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); !errors.Is(err, imgateway.ErrForbidden) || poster.calls != 3 {
		t.Fatal("revoked completion was sent", poster.calls, err)
	}
}

func TestOriginCompletionCardRepliesToExactTrigger(t *testing.T) {
	adapter, _, payload := sdkDeliveryFixture(t)
	poster := &flowCardPostStub{}
	creator := &cardCreatorStub{}
	adapter.flow, adapter.creator = poster, creator
	payload.RunID, payload.Text, payload.OriginMessageID, payload.ExternalThreadID = "run", "done", "trigger", "root"
	payload.ExecutionGeneration = 3
	payload.FlowCompletion = &imgateway.FlowCompletionView{RunID: "run", Title: "流程已完成", Status: "succeeded"}
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil || creator.replyTo != "trigger" || poster.calls != 0 {
		t.Fatal("completion card changed original reply target", creator, err)
	}
	if creator.uuid != flowMessageUUID(payload.Provider, payload.TenantID, "run:g3") {
		t.Fatal("origin completion lost generation", creator.uuid)
	}
}
