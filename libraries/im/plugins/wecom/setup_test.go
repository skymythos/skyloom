package wecom

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

type setupSink struct {
	actions chan imgateway.RoleSetupAction
}

func (s *setupSink) HandleRoleSetup(_ context.Context, action imgateway.RoleSetupAction) error {
	s.actions <- action
	return nil
}

func TestTextSetupDeliveryAndGroupAction(t *testing.T) {
	s := newTestServer(t)
	events := make(chan imgateway.InboundEvent, 1)
	cfg := testConfig(events, &testStore{})
	sink := &setupSink{actions: make(chan imgateway.RoleSetupAction, 1)}
	cfg.RoleSetup = sink
	a, conn, _ := startTestAdapter(t, s, cfg)
	r := replyFor(cfg)
	r.Setup = &imgateway.RoleSetupCard{Title: "选择", Prompt: "请选择", Token: "token"}
	for i := 1; i <= 7; i++ {
		r.Setup.Options = append(r.Setup.Options, imgateway.RoleSetupOption{Value: strconv.Itoa(i), Label: "选项" + strconv.Itoa(i)})
	}
	sent := make(chan error, 1)
	go func() { sent <- a.SendBotReply(context.Background(), r) }()
	f := s.next(t)
	var body struct {
		Markdown struct {
			Content string `json:"content"`
		} `json:"markdown"`
	}
	if json.Unmarshal(f.Body, &body) != nil || !strings.Contains(body.Markdown.Content, "/sky-setup token 1") || !strings.Contains(body.Markdown.Content, "/sky-setup token 7") {
		t.Fatalf("missing command %s", f.Body)
	}
	ack(t, conn, f, 0)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	payload := `{"cmd":"aibot_msg_callback","headers":{"req_id":"e"},"body":{"msgid":"m1","aibotid":"bot","chatid":"g1","chattype":"group","from":{"userid":"alice"},"msgtype":"text","text":{"content":"@RobotA /sky-setup token 1"}}}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	select {
	case action := <-sink.actions:
		if !action.TextCommand || action.Role != cfg.RoleIngress || action.ChatID != "g1" || action.SenderID != "alice" || action.Token != "token" || action.Value != "1" {
			t.Fatalf("invalid setup action %+v", action)
		}
	case <-time.After(time.Second):
		t.Fatal("missing setup action")
	}
	select {
	case <-events:
		t.Fatal("setup reached model route")
	default:
	}
}
