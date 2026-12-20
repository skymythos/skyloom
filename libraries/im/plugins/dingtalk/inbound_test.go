package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type setupHandler struct{ action imgateway.RoleSetupAction }

func (s *setupHandler) HandleRoleSetup(_ context.Context, action imgateway.RoleSetupAction) error {
	s.action = action
	return nil
}

func sampleCallback(kind string) streamMessage {
	m := botMessage{ConversationType: kind, ConversationID: "conversation", MessageID: "msg", SenderStaffID: "staff", SenderID: "sender", ChatbotUserID: "bot-user", RobotCode: "robot", MessageType: "text", IsInAtList: true}
	m.Text.Content = "hello"
	raw, _ := json.Marshal(m)
	return streamMessage{Data: string(raw)}
}

func TestInboundGroupDirectAndFiltering(t *testing.T) {
	for _, tc := range []struct {
		kind     string
		chatType imgateway.ChatType
		chat     string
	}{{"1", imgateway.ChatTypeDirect, "staff"}, {"2", imgateway.ChatTypeGroup, "conversation"}} {
		t.Run(tc.kind, func(t *testing.T) {
			cfg := config(&receiptStore{})
			var events []imgateway.InboundEvent
			cfg.HandleInbound = func(_ context.Context, in imgateway.InboundEvent) error { events = append(events, in); return nil }
			a, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.handleCallback(context.Background(), sampleCallback(tc.kind)); err != nil {
				t.Fatal(err)
			}
			if len(events) != 1 {
				t.Fatalf("events=%d", len(events))
			}
			e := events[0]
			if e.ChatType != tc.chatType || e.ExternalChatID != tc.chat || e.SenderExternalID != "staff" || e.SenderUserID != "staff" || e.SenderKind != imgateway.SenderKindUser || e.ExternalThreadID != "msg" || e.ReplyInThread || e.GroupCoverage != imgateway.CoverageMentionsOnly || e.RawText != "hello" {
				t.Fatalf("event=%+v", e)
			}
		})
	}
	for _, modify := range []func(*botMessage){func(m *botMessage) { m.RobotCode = "wrong" }, func(m *botMessage) { m.SenderStaffID = "" }, func(m *botMessage) { m.SenderID = m.ChatbotUserID }} {
		cfg := config(&receiptStore{})
		cfg.HandleInbound = func(context.Context, imgateway.InboundEvent) error {
			t.Error("untrusted callback executed")
			return nil
		}
		a, _ := New(cfg)
		msg := sampleCallback("1")
		var m botMessage
		_ = json.Unmarshal([]byte(msg.Data), &m)
		modify(&m)
		raw, _ := json.Marshal(m)
		msg.Data = string(raw)
		if err := a.handleCallback(context.Background(), msg); err == nil {
			t.Fatal("untrusted callback accepted")
		}
	}
}

func TestSetupAndInboundHook(t *testing.T) {
	cfg := config(&receiptStore{})
	setup := &setupHandler{}
	cfg.RoleSetup = setup
	calls := 0
	cfg.HandleInbound = func(context.Context, imgateway.InboundEvent) error { calls++; return nil }
	cfg.InboundHook = func(_ context.Context, e imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
		e.Text = "changed"
		return e, false, nil
	}
	a, _ := New(cfg)
	msg := sampleCallback("2")
	var m botMessage
	_ = json.Unmarshal([]byte(msg.Data), &m)
	m.Text.Content = "@bot /sky-setup token 1"
	raw, _ := json.Marshal(m)
	msg.Data = string(raw)
	if err := a.handleCallback(context.Background(), msg); err != nil || setup.action.SenderID != "staff" || calls != 0 {
		t.Fatalf("err=%v action=%+v calls=%d", err, setup.action, calls)
	}
	if err := a.handleCallback(context.Background(), sampleCallback("1")); err != nil || calls != 1 {
		t.Fatalf("hook err=%v calls=%d", err, calls)
	}
	cfg.InboundHook = func(_ context.Context, e imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
		return e, false, errors.New("hook failed")
	}
	b, _ := New(cfg)
	if err := b.handleCallback(context.Background(), sampleCallback("1")); err == nil || calls != 1 {
		t.Fatal("hook error ignored")
	}
}
