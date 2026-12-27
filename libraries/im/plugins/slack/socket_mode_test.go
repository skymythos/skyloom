package slack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

func TestSocketModeEventsInteractiveAndDisconnect(t *testing.T) {
	inbound := make(chan imgateway.InboundEvent, 2)
	setups := make(chan imgateway.RoleSetupAction, 2)
	acks := make(chan string, 4)
	states := make(chan string, 8)
	conns := 0

	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		conns++
		if conns == 1 {
			_ = conn.WriteJSON(map[string]any{"type": "hello"})
			eventPayload := `{"type":"event_callback","api_app_id":"A1","team_id":"T1","event_id":"Ev1","authorizations":[{"team_id":"T1","user_id":"U_BOT","is_bot":true}],"event":{"type":"message","user":"U_USER","channel":"D1","channel_type":"im","text":"hi socket","ts":"1700.1"}}`
			_ = conn.WriteJSON(map[string]any{"envelope_id": "env-1", "type": "events_api", "payload": json.RawMessage(eventPayload)})
			var ack map[string]string
			if conn.ReadJSON(&ack) == nil {
				acks <- ack["envelope_id"]
			}
			actionPayload := `{"type":"block_actions","api_app_id":"A1","team":{"id":"T1"},"user":{"id":"U_USER"},"channel":{"id":"D1"},"container":{"type":"message","message_ts":"1700.2","channel_id":"D1"},"actions":[{"type":"static_select","action_id":"fusion_setup:tok-1","selected_option":{"value":"ws-1"}}]}`
			_ = conn.WriteJSON(map[string]any{"envelope_id": "env-2", "type": "interactive", "payload": json.RawMessage(actionPayload)})
			if conn.ReadJSON(&ack) == nil {
				acks <- ack["envelope_id"]
			}
			_ = conn.WriteJSON(map[string]any{"type": "disconnect", "reason": "refresh_requested"})
			return
		}
		_, _, _ = conn.ReadMessage()
	}))
	defer wsServer.Close()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth.test":
			_, _ = w.Write([]byte(`{"ok":true,"team_id":"T1","user_id":"U_BOT","bot_id":"B1"}`))
		case "/bots.info":
			_, _ = w.Write([]byte(`{"ok":true,"bot":{"id":"B1","app_id":"A1","user_id":"U_BOT","deleted":false}}`))
		case "/apps.connections.open":
			if r.Header.Get("Authorization") != "Bearer xapp-1-valid" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			wsURL := "ws" + strings.TrimPrefix(wsServer.URL, "http")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": wsURL})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiServer.Close()

	cfg := imgateway.AdapterConfig{
		Provider: "slack", TenantID: "T1", AppID: "A1", BotToken: "xoxb-valid", AppToken: "xapp-1-valid",
		RoleIngress:   imgateway.RoleIngress{ConnectionID: "c1", ManagedAgentID: "a1", ExternalScope: "T1", ExternalBotID: "U_BOT", BindingGeneration: 1},
		HandleInbound: func(_ context.Context, ev imgateway.InboundEvent) error { inbound <- ev; return nil },
		RoleSetup:     setupHandlerFunc(func(_ context.Context, action imgateway.RoleSetupAction) error { setups <- action; return nil }),
		BotReplies:    &noopStore{},
		OnState:       func(state string, _ error) { states <- state },
	}
	adapter, err := New(cfg)
	if err != nil {
		t.Fatalf("New socket-only adapter failed: %v", err)
	}
	adapter.apiBase = apiServer.URL + "/"
	adapter.allowCustomWSHost = true
	adapter.client = apiServer.Client()

	// Empty signingSecret must always reject HTTP webhook requests.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`))
	req.Header.Set("X-Slack-Request-Timestamp", "9999999999")
	adapter.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable && rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected HTTP webhook rejected without signingSecret, got %d", rec.Code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- adapter.Start(ctx) }()

	select {
	case ev := <-inbound:
		if ev.Text != "hi socket" || ev.ExternalChatID != "D1" {
			t.Fatalf("unexpected inbound event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for socket mode event")
	}
	select {
	case action := <-setups:
		if action.Token != "tok-1" || action.Value != "ws-1" {
			t.Fatalf("unexpected interactive action: %+v", action)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for socket mode interactive action")
	}
	for _, want := range []string{"env-1", "env-2"} {
		select {
		case got := <-acks:
			if got != want {
				t.Fatalf("ack=%q want=%q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for envelope ack")
		}
	}
	// Verify reconnect happened after disconnect frame.
	deadline := time.Now().Add(3 * time.Second)
	sawReconnect := false
	for !sawReconnect && time.Now().Before(deadline) {
		select {
		case st := <-states:
			if st == imgateway.StateReconnecting {
				sawReconnect = true
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !sawReconnect {
		t.Fatal("expected StateReconnecting after disconnect frame")
	}
	// Wait until the reconnected socket is ready again, then verify HTTP webhook
	// with empty signingSecret returns 401 (never HMAC with an empty key).
	readyDeadline := time.Now().Add(3 * time.Second)
	for !adapter.gate() && time.Now().Before(readyDeadline) {
		select {
		case st := <-states:
			if st == imgateway.StateConnected && adapter.gate() {
				goto checkWebhook
			}
		case <-time.After(10 * time.Millisecond):
		}
	}
checkWebhook:
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`))
	adapter.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with empty signingSecret when ready, got %d", rec2.Code)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start returned error on cancel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("adapter did not stop cleanly")
	}
}

type setupHandlerFunc func(context.Context, imgateway.RoleSetupAction) error

func (f setupHandlerFunc) HandleRoleSetup(ctx context.Context, a imgateway.RoleSetupAction) error {
	return f(ctx, a)
}

type noopStore struct{}

func (*noopStore) SaveReplyDelivery(context.Context, imgateway.Reply, json.RawMessage) error {
	return nil
}
