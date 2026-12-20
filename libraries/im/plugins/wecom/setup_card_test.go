package wecom

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

func TestNativeSetupCardRequiresAcceptedDeliveryAndKeepsFullOptionLabels(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	cfg.RoleSetup = &setupSink{actions: make(chan imgateway.RoleSetupAction, 1)}
	a, conn, _ := startTestAdapter(t, s, cfg)
	r := replyFor(cfg)
	r.ChatID, r.ChatType = "g1", imgateway.ChatTypeGroup
	r.Text = "仅任务发起人可选择。选择即同意将本角色执行结果发送到当前群聊。"
	r.Setup = &imgateway.RoleSetupCard{Title: "本次任务的 Workspace", Prompt: "选择 Workspace", Token: "setup-task-01", Options: []imgateway.RoleSetupOption{{Value: "0", Label: "本人的空间"}, {Value: "1", Label: "选择项目 · 项目管理工作空间"}}}
	sent := make(chan error, 1)
	go func() { sent <- a.SendBotReply(t.Context(), r) }()
	f := s.next(t)
	var body struct {
		ChatID string       `json:"chatid"`
		Type   string       `json:"msgtype"`
		Card   templateCard `json:"template_card"`
	}
	if err := json.Unmarshal(f.Body, &body); err != nil || body.ChatID != "g1" || body.Type != "template_card" || body.Card.Type != "button_interaction" || body.Card.TaskID != r.Setup.Token || body.Card.Subtitle != r.Text {
		t.Fatalf("unexpected card %s: %v", f.Body, err)
	}
	if len(body.Card.Buttons) != 2 || len(body.Card.Rows) != 1 || body.Card.Buttons[1]["key"] != "1" || body.Card.Rows[0]["keyname"] != body.Card.Buttons[1]["text"] || body.Card.Rows[0]["value"] != r.Setup.Options[1].Label {
		t.Fatalf("options lost information: %s", f.Body)
	}
	if store.count() != 1 {
		t.Fatal("send started without its saved pending checkpoint")
	}
	ack(t, conn, f, 0)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	var pending, confirmed delivery
	if store.count() != 2 || json.Unmarshal(store.deliveries[0], &pending) != nil || json.Unmarshal(store.deliveries[1], &confirmed) != nil {
		t.Fatal("missing pending and confirmed checkpoints")
	}
	if !pending.Pending || pending.SetupTaskID != "" || confirmed.Pending || confirmed.SetupTaskID != r.Setup.Token || confirmed.ReceiptID != f.Headers.RequestID || store.replies[1].ExternalMessageID != "" {
		t.Fatalf("incorrect card confirmation: pending %+v confirmed %+v", pending, confirmed)
	}
}

func TestRoleSetupEventsAcceptBothOfficialShapesAndRejectConflicts(t *testing.T) {
	s := newTestServer(t)
	events := make(chan imgateway.InboundEvent, 4)
	cfg := testConfig(events, &testStore{})
	sink := &setupSink{actions: make(chan imgateway.RoleSetupAction, 8)}
	cfg.RoleSetup = sink
	_, conn, _ := startTestAdapter(t, s, cfg)
	flat := `"event_key":"1","task_id":"setup-task"`
	nested := `"template_card_event":{"card_type":"button_interaction","event_key":"1","task_id":"setup-task"}`
	writeSetupEvent(t, conn, "wrong-bot", "other", `"chattype":"group","chatid":"group",`, flat)
	writeSetupEvent(t, conn, "no-chat", "bot", `"chattype":"group",`, flat)
	writeSetupEvent(t, conn, "conflict", "bot", `"chattype":"group","chatid":"group",`, flat+`,"template_card_event":{"event_key":"2","task_id":"setup-task"}`)
	writeSetupEvent(t, conn, "flat", "bot", `"chattype":"group","chatid":"group",`, flat)
	writeSetupEvent(t, conn, "optional-chat-type", "bot", `"chatid":"group",`, nested)
	writeSetupEvent(t, conn, "nested", "bot", "", nested)
	for _, want := range []struct {
		id, chat string
		kind     imgateway.ChatType
	}{{"flat", "group", imgateway.ChatTypeGroup}, {"optional-chat-type", "group", imgateway.ChatTypeGroup}, {"nested", "alice", imgateway.ChatTypeDirect}} {
		select {
		case action := <-sink.actions:
			if action.TextCommand || action.Role != cfg.RoleIngress || action.MessageID != want.id || action.ChatType != want.kind || action.ChatID != want.chat || action.SenderID != "alice" || action.Token != "setup-task" || action.CardTaskID != action.Token || action.Value != "1" {
				t.Fatalf("unexpected action %+v", action)
			}
		case <-time.After(time.Second):
			t.Fatal("missing action for", want.id)
		}
	}
	select {
	case event := <-events:
		t.Fatalf("card callback entered model request route: %+v", event)
	default:
	}
}

// ACK 与点击可以连续到达。持久写入仍在等待时，合法点击应等待卡片检查点可见。
func TestCardClickImmediatelyAfterAckWaitsForDeliveryCheckpoint(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	checkpoint := &blockedCardCheckpoint{testStore: store, saving: make(chan struct{}), release: make(chan struct{})}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	cfg.BotReplies = checkpoint
	click := make(chan int, 1)
	cfg.RoleSetup = roleSetupFunc(func(context.Context, imgateway.RoleSetupAction) error { click <- store.count(); return nil })
	a, conn, _ := startTestAdapter(t, s, cfg)
	r := replyFor(cfg)
	r.Setup = &imgateway.RoleSetupCard{Title: "选择空间", Prompt: "请选择", Token: "setup-task", Options: []imgateway.RoleSetupOption{{Value: "1", Label: "空间"}}}
	sent := make(chan error, 1)
	go func() { sent <- a.SendBotReply(t.Context(), r) }()
	f := s.next(t)
	ack(t, conn, f, 0)
	select {
	case <-checkpoint.saving:
	case <-time.After(time.Second):
		t.Fatal("confirmation did not reach the store")
	}
	writeSetupEvent(t, conn, "after-ack", "bot", "", `"event_key":"1","task_id":"setup-task"`)
	select {
	case <-click:
		t.Fatal("click used a still unconfirmed card")
	case <-time.After(40 * time.Millisecond):
	}
	close(checkpoint.release)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	select {
	case writes := <-click:
		if writes != 2 {
			t.Fatal("click did not see pending and confirmed checkpoint writes", writes)
		}
	case <-time.After(time.Second):
		t.Fatal("click did not continue after confirmation")
	}
}

type blockedCardCheckpoint struct {
	*testStore
	saving  chan struct{}
	release chan struct{}
}

func (s *blockedCardCheckpoint) SaveReplyDelivery(ctx context.Context, r imgateway.Reply, raw json.RawMessage) error {
	if r.DeliveryReceiptID != "" {
		close(s.saving)
		select {
		case <-s.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.testStore.SaveReplyDelivery(ctx, r, raw)
}

func writeSetupEvent(t *testing.T, conn *websocket.Conn, id, bot, target, selection string) {
	t.Helper()
	payload := fmt.Sprintf(`{"cmd":"aibot_event_callback","headers":{"req_id":"req"},"body":{"msgid":%q,"aibotid":%q,%s"from":{"userid":"alice"},"msgtype":"event","event":{"eventtype":"template_card_event",%s}}}`, id, bot, target, selection)
	if err := conn.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
		t.Fatal(err)
	}
}

func TestRejectedCardClickKeepsConnectionAndStorageFailureSurfaces(t *testing.T) {
	s := newTestServer(t)
	events := make(chan imgateway.InboundEvent, 1)
	cfg := testConfig(events, &testStore{})
	storeErr := fmt.Errorf("store unavailable")
	cfg.RoleSetup = roleSetupFunc(func(_ context.Context, a imgateway.RoleSetupAction) error {
		if a.Value == "0" {
			return imgateway.ErrInvalid
		}
		return storeErr
	})
	_, conn, stopped := startTestAdapter(t, s, cfg)
	writeSetupEvent(t, conn, "forbidden", "bot", "", `"event_key":"0","task_id":"setup-task"`)
	const ordinary = `{"cmd":"aibot_msg_callback","headers":{"req_id":"req"},"body":{"msgid":"m1","aibotid":"bot","chattype":"single","from":{"userid":"alice"},"msgtype":"text","text":{"content":"仍可发消息"}}}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(ordinary)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case <-time.After(time.Second):
		t.Fatal("rejected card click stopped ordinary messages")
	}
	writeSetupEvent(t, conn, "failed", "bot", "", `"event_key":"1","task_id":"setup-task"`)
	select {
	case err := <-stopped:
		if err == nil {
			t.Fatal("connection ended without a failure")
		}
	case <-time.After(time.Second):
		t.Fatal("storage error was dropped as a business rejection")
	}
}

type roleSetupFunc func(context.Context, imgateway.RoleSetupAction) error

func (f roleSetupFunc) HandleRoleSetup(ctx context.Context, action imgateway.RoleSetupAction) error {
	return f(ctx, action)
}
