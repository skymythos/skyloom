package wecom

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type wcRoleActionSink struct {
	actions chan imgateway.RoleCardActionEvent
}

func (s *wcRoleActionSink) HandleRoleCardAction(_ context.Context, ev imgateway.RoleCardActionEvent) error {
	s.actions <- ev
	return nil
}

func TestWeComStreamingConfirmCardAndInPlaceUpdate(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	sink := &wcRoleActionSink{actions: make(chan imgateway.RoleCardActionEvent, 2)}
	cfg.RoleActions = sink
	a, conn, _ := startTestAdapter(t, s, cfg)

	// 1. Streaming passive reply via aibot_respond_msg.
	r := replyFor(cfg)
	r.InboundRequestID = "req-in-1"
	r.Streaming = true
	r.Text = "正在生成…"
	r.View = &imgateway.ConversationView{Assistant: &imgateway.AssistantTurnView{TurnID: "t1", Version: 1, State: "running"}}
	done := make(chan error, 1)
	go func() { done <- a.SendBotReply(t.Context(), r) }()
	f := s.next(t)
	if f.Command != "aibot_respond_msg" || f.Headers.RequestID != "req-in-1" || !strings.Contains(string(f.Body), `"finish":false`) {
		t.Fatalf("unexpected stream frame: %+v %s", f, f.Body)
	}
	ack(t, conn, f, 0)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// 2. Confirmation required finishes stream then sends template_card via aibot_send_msg.
	r2 := r
	r2.Streaming = false
	r2.Revision = 2
	r2.Text = "等待确认"
	r2.Delivery = append([]byte(nil), store.deliveries[len(store.deliveries)-1]...)
	r2.View = &imgateway.ConversationView{
		Assistant: &imgateway.AssistantTurnView{
			TurnID:       "t1",
			Version:      2,
			State:        "confirmation_required",
			Confirmation: &imgateway.AssistantConfirmationView{ID: "apr-1", Summary: "执行发布"},
		},
	}
	go func() { done <- a.SendBotReply(t.Context(), r2) }()
	fFinish := s.next(t)
	if fFinish.Command != "aibot_respond_msg" || !strings.Contains(string(fFinish.Body), `"finish":true`) {
		t.Fatalf("expected stream finish, got %+v %s", fFinish, fFinish.Body)
	}
	ack(t, conn, fFinish, 0)
	fCard := s.next(t)
	var cardBody struct {
		Type string       `json:"msgtype"`
		Card templateCard `json:"template_card"`
	}
	if fCard.Command != "aibot_send_msg" || json.Unmarshal(fCard.Body, &cardBody) != nil || cardBody.Type != "template_card" || !strings.HasPrefix(cardBody.Card.TaskID, actionCardPrefix) {
		t.Fatalf("unexpected confirm card: %+v %s", fCard, fCard.Body)
	}
	ack(t, conn, fCard, 0)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// 3. Clicking Confirm triggers RoleActions and responds with aibot_respond_update_msg.
	click := `{"cmd":"aibot_event_callback","headers":{"req_id":"cb-click-1"},"body":{"msgid":"e1","aibotid":"bot","chattype":"single","from":{"userid":"user"},"msgtype":"event","event":{"eventtype":"template_card_event","task_id":"` + cardBody.Card.TaskID + `","event_key":"confirm"}}}`
	if err := conn.WriteMessage(1, []byte(click)); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-sink.actions:
		if ev.Action.Action != "assistant_confirm" || ev.Action.Control == nil || ev.Action.Control.Value != "apr-1" {
			t.Fatalf("unexpected role action event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("role action callback not received")
	}
	fUpdate := s.next(t)
	if fUpdate.Command != "aibot_respond_update_msg" || fUpdate.Headers.RequestID != "cb-click-1" || !strings.Contains(string(fUpdate.Body), `"update_template_card"`) {
		t.Fatalf("unexpected card update frame: %+v %s", fUpdate, fUpdate.Body)
	}
	ack(t, conn, fUpdate, 0)
}

func TestWeComScheduleProposalCardAndDecision(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	sink := &wcRoleActionSink{actions: make(chan imgateway.RoleCardActionEvent, 2)}
	cfg.RoleActions = sink
	a, conn, _ := startTestAdapter(t, s, cfg)

	r := replyFor(cfg)
	r.ID = "proposal-card-p1"
	r.Revision = 1
	r.Text = "**每日巡检**"
	r.ScheduleProposal = &imgateway.ScheduleProposalCard{ProposalID: "p1", Title: "群定时任务变更提案", State: "pending"}
	done := make(chan error, 1)
	go func() { done <- a.SendBotReply(t.Context(), r) }()
	fCard := s.next(t)
	var cardBody struct {
		Type string       `json:"msgtype"`
		Card templateCard `json:"template_card"`
	}
	if fCard.Command != "aibot_send_msg" || json.Unmarshal(fCard.Body, &cardBody) != nil || cardBody.Type != "template_card" || !strings.Contains(cardBody.Card.TaskID, "prop_p1") {
		t.Fatalf("unexpected proposal card: %+v %s", fCard, fCard.Body)
	}
	ack(t, conn, fCard, 0)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	click := `{"cmd":"aibot_event_callback","headers":{"req_id":"cb-prop-1"},"body":{"msgid":"e2","aibotid":"bot","chattype":"single","from":{"userid":"user"},"msgtype":"event","event":{"eventtype":"template_card_event","task_id":"` + cardBody.Card.TaskID + `","event_key":"confirm"}}}`
	if err := conn.WriteMessage(1, []byte(click)); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-sink.actions:
		if ev.Action.Action != "group_schedule_confirm" || ev.Action.RequestID != "p1" {
			t.Fatalf("unexpected proposal action: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("proposal confirm callback not received")
	}
	fUpdate := s.next(t)
	if !strings.Contains(string(fUpdate.Body), "提案已确认生效") {
		t.Fatalf("unexpected proposal update: %s", fUpdate.Body)
	}
	ack(t, conn, fUpdate, 0)

	r2 := r
	r2.Revision = 2
	r2.Delivery = append([]byte(nil), store.deliveries[len(store.deliveries)-1]...)
	r2.ScheduleProposal = &imgateway.ScheduleProposalCard{ProposalID: "p1", Title: "群定时任务变更提案", State: "confirmed"}
	go func() { done <- a.SendBotReply(t.Context(), r2) }()
	fFinal := s.next(t)
	if !strings.Contains(string(fFinal.Body), `"msgtype":"markdown"`) || !strings.Contains(string(fFinal.Body), "已确认") {
		t.Fatalf("unexpected finalized proposal frame: %s", fFinal.Body)
	}
	ack(t, conn, fFinal, 0)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
