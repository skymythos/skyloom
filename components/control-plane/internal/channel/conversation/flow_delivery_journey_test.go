package conversation_test

import (
	"context"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"strings"
	"testing"
	"time"
)

type journeyAccess struct{ allow bool }

func (access journeyAccess) CanAccess(context.Context, string, string) (bool, error) {
	return access.allow, nil
}

// TestFlowDeliveryJourney 是可重跑的投递旅程：假飞书只在 HTTP 边界。
func TestFlowDeliveryJourney(t *testing.T) {
	t.Run("direct", testJourneyDirectRetry)
	t.Run("user", testJourneyKnownUser)
	t.Run("owner", testJourneyOwnerLostAccess)
}

func testJourneyDirectRetry(t *testing.T) {
	fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "run-1", `"definitionName":"日报","conclusion":"完成","deliverTo":{"externalChatId":"chat-1"}`))
	putDirect(t, fixture.repository, "user-a")
	fixture.application.SetWorkspaceAccess(journeyAccess{allow: true})
	fixture.lark.rejectNextWith(1, 230013, "rejected")
	fixture.relayOnce(t)
	fixture.deliver(t, 1)
	value, ok := fixture.outbox("run-1")
	if !ok || !strings.Contains(value.LastError, "230013") || !strings.Contains(value.LastError, "收件人不在机器人可用范围内") || strings.Contains(value.LastError, fakeLarkToken) {
		t.Fatalf("outbox=%#v", value)
	}
	fixture.deliver(t, 2)
	sends := fixture.lark.received()
	if len(sends) != 2 || sends[0].ReceiveIDType != "chat_id" || sends[0].Body["receive_id"] != "chat-1" {
		t.Fatalf("sends=%#v", sends)
	}
	uuid, _ := sends[0].Body["uuid"].(string)
	if uuid == "" || uuid != sends[1].Body["uuid"] {
		t.Fatalf("uuid=%#v %#v", sends[0].Body["uuid"], sends[1].Body["uuid"])
	}
}

func testJourneyKnownUser(t *testing.T) {
	fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "run-user", `"definitionName":"日报","conclusion":"完成","deliverTo":{"externalUserId":"ou-lin"}`))
	now := time.Now().UTC()
	if _, err := fixture.repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: "lark", TenantID: "tenant-a", ExternalMessageID: "m-lin", SenderExternalID: "ou-lin", WorkspaceID: "workspace-a", State: conversation.MessagePending, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	fixture.relayOnce(t)
	fixture.deliver(t, 1)
	sends := fixture.lark.received()
	if len(sends) != 1 || sends[0].ReceiveIDType != "open_id" || sends[0].Body["receive_id"] != "ou-lin" || sends[0].Body["uuid"] == "" {
		value, ok := fixture.outbox("run-user")
		t.Fatalf("sends=%#v outbox=%#v ok=%v errors=%v", sends, value, ok, fixture.relayFailures())
	}
}

func testJourneyOwnerLostAccess(t *testing.T) {
	fixture := newFlowDeliveryFixture(t, runEvent("cowork.run.succeeded", "run-1", `"definitionName":"日报","deliverTo":{"externalChatId":"chat-1"}`))
	putDirect(t, fixture.repository, "user-a")
	fixture.application.SetWorkspaceAccess(journeyAccess{allow: false})
	fixture.relayOnce(t)
	fixture.deliver(t, 2)
	value, ok := fixture.outbox("run-1")
	if !ok || !strings.Contains(value.LastError, "forbidden") || len(fixture.lark.received()) != 0 {
		t.Fatalf("outbox=%#v sends=%d", value, len(fixture.lark.received()))
	}
	fixture.lark.mu.Lock()
	tokens := fixture.lark.tokens
	fixture.lark.mu.Unlock()
	if tokens != 0 {
		t.Fatalf("owner loss still called Feishu: tokens=%d", tokens)
	}
}
