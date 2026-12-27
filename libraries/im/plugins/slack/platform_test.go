package slack

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type stubCardActions struct {
	got []imgateway.CardActionEvent
}

func (s *stubCardActions) HandleCardAction(_ context.Context, ev imgateway.CardActionEvent) error {
	s.got = append(s.got, ev)
	return nil
}

func platformFixture(t *testing.T) (*Adapter, *stubCardActions, *[]imgateway.InboundEvent, *[]string) {
	t.Helper()
	store := &receipts{}
	actions := &stubCardActions{}
	hooked := &[]imgateway.InboundEvent{}
	paths := &[]string{}
	cfg := imgateway.AdapterConfig{
		Provider:          "slack",
		TenantID:          "T1",
		AppID:             "A1",
		BotToken:          "xoxb-token",
		SigningSecret:     "secret",
		BotReplies:        store,
		Actions:           actions,
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
		InboundHook: func(_ context.Context, ev imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
			*hooked = append(*hooked, ev)
			return ev, true, nil
		},
		HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil },
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return time.Unix(12345, 0) }
	a.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		*paths = append(*paths, r.URL.Path)
		body := `{"ok":true}`
		switch r.URL.Path {
		case "/api/auth.test":
			body = `{"ok":true,"team_id":"T1","user_id":"UBOT","bot_id":"B1"}`
		case "/api/bots.info":
			body = `{"ok":true,"bot":{"id":"B1","app_id":"A1","user_id":"UBOT"}}`
		case "/api/conversations.open":
			body = `{"ok":true,"channel":{"id":"D9"}}`
		case "/api/chat.postMessage":
			body = `{"ok":true,"channel":"D9","ts":"99.1"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	ready := make(chan struct{})
	a.cfg.OnState = func(string, error) { close(ready) }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Start(ctx) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("start=%v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("start stuck")
	}
	t.Cleanup(func() {
		cancel()
		_ = a.Stop(context.Background())
		<-done
	})
	return a, actions, hooked, paths
}

func TestSlackPlatformModeInboundHookActionsAndOutbox(t *testing.T) {
	a, actions, hooked, paths := platformFixture(t)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, signed(a, humanEnvelope, 12345))
	if w.Code != http.StatusOK || len(*hooked) != 1 || (*hooked)[0].Provider != "slack" {
		t.Fatalf("inbound code=%d hooked=%+v", w.Code, *hooked)
	}
	payload := `{"type":"block_actions","api_app_id":"A1","team":{"id":"T1"},"user":{"id":"U1"},"channel":{"id":"D1"},"container":{"type":"message","message_ts":"12.4","channel_id":"D1"},"actions":[{"type":"button","action_id":"fusion_role:assistant_confirm","action_ts":"12.5","value":"{\"action\":\"assistant_confirm\",\"replyId\":\"r1\"}"}]}`
	if status := a.handleInteractiveJSON(t.Context(), []byte(payload)); status != http.StatusOK || len(actions.got) != 1 || actions.got[0].Action.Action != "assistant_confirm" {
		t.Fatalf("interactive status=%d got=%+v", status, actions.got)
	}
	raw, _ := json.Marshal(imgateway.OutboxPayload{Provider: "slack", TenantID: "T1", ExternalUserID: "U1", Text: "任务完成"})
	if err := a.SendOutbox(t.Context(), imgateway.Outbox{ID: "ob1", Kind: imgateway.OutboxKindFlowCompleted, Payload: raw}); err != nil {
		t.Fatalf("send outbox: %v", err)
	}
	joined := strings.Join(*paths, ",")
	if !strings.Contains(joined, "/api/conversations.open") || !strings.Contains(joined, "/api/chat.postMessage") {
		t.Fatalf("unexpected paths: %s", joined)
	}
}

func TestSlackSendDirectTextByUserID(t *testing.T) {
	var sawOpen, sawPost bool
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/conversations.open":
			sawOpen = true
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":{"id":"D7"}}`)), Header: http.Header{}}, nil
		case "/api/chat.postMessage":
			sawPost = true
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"channel":"D7","ts":"1.2"}`)), Header: http.Header{}}, nil
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return nil, nil
		}
	})}
	if err := sendDirectTextWithBase(t.Context(), defaultAPIBase, client, "xoxb-tok", "U1", "请完成绑定"); err != nil || !sawOpen || !sawPost {
		t.Fatalf("err=%v open=%v post=%v", err, sawOpen, sawPost)
	}
}
