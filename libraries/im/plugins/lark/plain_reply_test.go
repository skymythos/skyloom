package lark

import (
	"context"
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"testing"
)

type plainPostStub struct {
	flowPostStub
	root, text, uuid string
	replies          int
}

func (p *plainPostStub) Reply(_ context.Context, root, text, uuid string) (string, error) {
	p.replies++
	p.root, p.text, p.uuid = root, text, uuid
	return "plain-message", nil
}

func TestFlowOriginRepliesToTriggerWithGenerationDedupe(t *testing.T) {
	adapter, _, payload := sdkDeliveryFixture(t)
	poster := &plainPostStub{}
	adapter.flow = poster
	payload.OriginMessageID, payload.ExternalThreadID, payload.RunID, payload.Text = "trigger", "root", "run", "done"
	payload.ExecutionGeneration = 1
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil {
		t.Fatal(err)
	}
	first := poster.uuid
	if poster.replies != 1 || poster.calls != 0 || poster.root != "trigger" || poster.text != "done" {
		t.Fatalf("wrong path: %+v", poster)
	}
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil {
		t.Fatal(err)
	}
	if poster.uuid != first {
		t.Fatal("retry changed UUID")
	}
	payload.ExecutionGeneration = 2
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil {
		t.Fatal(err)
	}
	if poster.uuid == first {
		t.Fatal("recovered execution reused old result")
	}
}

func TestPlatformFlowPostsPrivateWithGenerationDedupe(t *testing.T) {
	adapter, _, payload := sdkDeliveryFixture(t)
	poster := &flowPostStub{}
	adapter.flow = poster
	payload.ExternalChatID, payload.ExternalUserID = "", "ou_me"
	payload.PlatformBotID, payload.RunID, payload.Text = "platform-bot-current", "private-run", "done"
	payload.ExecutionGeneration = 1
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil {
		t.Fatal(err)
	}
	first := poster.uuid
	if poster.receiveType != "open_id" || poster.receiveID != "ou_me" || first == "" {
		t.Fatalf("private target changed: %+v", poster)
	}
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil || poster.uuid != first {
		t.Fatal("retry changed UUID", err)
	}
	payload.ExecutionGeneration = 2
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, imgateway.OutboxKindFlowCompleted, payload)); err != nil || poster.uuid == first {
		t.Fatal("recovery reused previous result UUID", err)
	}
}

func TestPlainBotReplyPersistsCheckpointAndDoesNotSendCard(t *testing.T) {
	store := &replyDeliveryStoreStub{}
	poster := &plainPostStub{}
	adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: "tenant"}, flow: poster, botReplies: store}
	reply := imgateway.Reply{ID: "receipt", Provider: "lark", TenantID: "tenant", ChatID: "chat", ReplyTo: "root", Text: "accepted", PlainText: true}
	// plain text 不需要 CardKit；校验仍拒绝缺少正文和消息来源的请求。
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(replyDelivery{MessageID: "plain-message", Closed: true})
	reply.Delivery = raw
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if poster.replies != 1 {
		t.Fatal("checkpoint was ignored")
	}
}
