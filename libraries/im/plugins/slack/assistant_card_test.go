package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type roleCardActionSink struct {
	mu     sync.Mutex
	events []imgateway.RoleCardActionEvent
	err    error
}

func (s *roleCardActionSink) HandleRoleCardAction(_ context.Context, ev imgateway.RoleCardActionEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
	return s.err
}

func TestSlackAssistantCardStreamingUpdateAndApprovalButtonCallback(t *testing.T) {
	a, _, _, _ := fixture(t)
	var ephemeralText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/chat.postEphemeral":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			ephemeralText, _ = body["text"].(string)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	a.apiBase = srv.URL + "/api/"
	a.allowCustomWSHost = true
	a.client = srv.Client()

	sink := &roleCardActionSink{}
	a.cfg.RoleActions = sink

	elapsed := int64(1250)
	inTok, outTok := int64(120), int64(45)
	longText := strings.Repeat("甲乙丙丁\n", 900)
	reply := imgateway.Reply{
		ID:       "r1",
		Provider: "slack",
		TenantID: "T1",
		ChatID:   "C1",
		ChatType: imgateway.ChatTypeGroup,
		Text:     longText,
		View: &imgateway.ConversationView{
			Assistant: &imgateway.AssistantTurnView{
				TurnID:  "t1",
				Version: 3,
				State:   "confirmation_required",
				Confirmation: &imgateway.AssistantConfirmationView{
					ID:      "apr-1",
					Summary: "执行 deploy_prod",
				},
				Insights: &imgateway.AssistantInsights{
					Model:         "gpt-5",
					ElapsedMillis: &elapsed,
					Tokens:        &imgateway.AssistantTokenUsage{Input: &inTok, Output: &outTok},
				},
			},
		},
	}
	blocks := renderReplyBlocks(reply)
	rawBlocks, err := json.Marshal(blocks)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rawBlocks)
	if !strings.Contains(text, `"fusion_role:assistant_confirm"`) || !strings.Contains(text, `"fusion_role:assistant_cancel"`) || !strings.Contains(text, "gpt-5") || !strings.Contains(text, "1.25s") {
		t.Fatalf("unexpected blocks: %s", text)
	}
	// Long text must be split so every mrkdwn section stays under 3000 chars.
	for _, b := range blocks {
		m := b.(map[string]any)
		if m["type"] != "section" {
			continue
		}
		txt := m["text"].(map[string]any)["text"].(string)
		if len([]rune(txt)) > 2900 {
			t.Fatalf("section exceeds safe Slack limit: %d runes", len([]rune(txt)))
		}
	}

	// Render notification fallback text without dead-end Console hint.
	notif, err := renderReply(reply)
	if err != nil || strings.Contains(notif, "请在 Console 中确认") {
		t.Fatalf("notification=%q err=%v", notif, err)
	}

	// Simulate clicking the approval confirm button.
	val, _ := json.Marshal(imgateway.CardAction{
		Action:  "assistant_confirm",
		ReplyID: "r1",
		Control: &imgateway.ControlAction{Value: "apr-1", Revision: 3},
	})
	payloadJSON, _ := json.Marshal(map[string]any{
		"type":       "block_actions",
		"api_app_id": "A1",
		"team":       map[string]string{"id": "T1"},
		"user":       map[string]string{"id": "U-HUMAN"},
		"channel":    map[string]string{"id": "C1"},
		"container":  map[string]string{"type": "message", "message_ts": "123.45", "channel_id": "C1"},
		"actions": []map[string]any{{
			"type":      "button",
			"action_id": "fusion_role:assistant_confirm",
			"value":     string(val),
			"action_ts": "123.46",
		}},
	})
	form := url.Values{"payload": {string(payloadJSON)}}.Encode()
	req := signed(a, form, a.now().Unix())
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	if w.Code != http.StatusOK || len(sink.events) != 1 || sink.events[0].Action.Action != "assistant_confirm" || sink.events[0].EventID != "123.45:123.46" {
		t.Fatalf("code=%d events=%+v", w.Code, sink.events)
	}

	// Rejection returns 200 and posts ephemeral Chinese hint.
	sink.err = &imgateway.ActionRejection{Message: "仅发起人可操作此按钮。"}
	req2 := signed(a, form, a.now().Unix())
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w2 := httptest.NewRecorder()
	a.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK || ephemeralText != "仅发起人可操作此按钮。" {
		t.Fatalf("code=%d ephemeral=%q", w2.Code, ephemeralText)
	}

	// Completed card with AnswerActions shows Regenerate button.
	reply.AnswerActions = true
	reply.View.Assistant.State = "completed"
	reply.View.Assistant.Confirmation = nil
	completedBlocks, _ := json.Marshal(renderReplyBlocks(reply))
	if !strings.Contains(string(completedBlocks), `"fusion_role:reply_regenerate"`) {
		t.Fatalf("missing regenerate button: %s", completedBlocks)
	}
}

func TestSlackScheduleProposalCardSendAndUpdate(t *testing.T) {
	a, store, _, _ := fixture(t)
	var calls []string
	var payloads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		payloads = append(payloads, string(raw))
		_, _ = w.Write([]byte(`{"ok":true,"channel":"C1","ts":"111.22"}`))
	}))
	defer srv.Close()
	a.apiBase = srv.URL + "/api/"
	a.client = srv.Client()
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()

	r1 := imgateway.Reply{
		ID:                "proposal-card-p1",
		Provider:          "slack",
		TenantID:          "T1",
		ChatID:            "C1",
		ChatType:          imgateway.ChatTypeGroup,
		Revision:          1,
		Text:              "**每日巡检**",
		ConnectionID:      a.cfg.RoleIngress.ConnectionID,
		ManagedAgentID:    a.cfg.RoleIngress.ManagedAgentID,
		ExternalScope:     a.cfg.RoleIngress.ExternalScope,
		ExternalBotID:     a.cfg.RoleIngress.ExternalBotID,
		BindingGeneration: a.cfg.RoleIngress.BindingGeneration,
		ScheduleProposal:  &imgateway.ScheduleProposalCard{ProposalID: "p1", Title: "群定时任务变更提案", State: "pending"},
	}
	if err := a.SendBotReply(t.Context(), r1); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("expected ErrForbidden without RoleActions, got %v", err)
	}
	a.cfg.RoleActions = &roleCardActionSink{}
	if err := a.SendBotReply(t.Context(), r1); err != nil {
		t.Fatalf("initial proposal send failed: %v", err)
	}
	if len(calls) != 1 || calls[0] != "/api/chat.postMessage" || !strings.Contains(payloads[0], "group_schedule_confirm") || !strings.Contains(payloads[0], "group_schedule_reject") {
		t.Fatalf("calls=%v payload=%v", calls, payloads)
	}
	r2 := r1
	r2.Revision = 2
	r2.Delivery = append([]byte(nil), store.raw...)
	r2.ScheduleProposal = &imgateway.ScheduleProposalCard{ProposalID: "p1", Title: "群定时任务变更提案", State: "confirmed"}
	if err := a.SendBotReply(t.Context(), r2); err != nil {
		t.Fatalf("update proposal send failed: %v", err)
	}
	if len(calls) != 2 || calls[1] != "/api/chat.update" || strings.Contains(payloads[1], "group_schedule_confirm") || !strings.Contains(payloads[1], "已确认") {
		t.Fatalf("calls=%v payload=%v", calls, payloads)
	}
}
