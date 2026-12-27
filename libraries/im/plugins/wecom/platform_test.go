package wecom

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

type stubWeComActions struct {
	got []imgateway.CardActionEvent
}

func (s *stubWeComActions) HandleCardAction(_ context.Context, ev imgateway.CardActionEvent) error {
	s.got = append(s.got, ev)
	return nil
}

func TestWeComPlatformModeHookActionAndOutbox(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	actions := &stubWeComActions{}
	hooked := make(chan imgateway.InboundEvent, 1)
	cfg := imgateway.AdapterConfig{
		Provider:          "wecom",
		TenantID:          "ww-corp",
		BotID:             "bot",
		BotSecret:         "test-secret",
		BotReplies:        store,
		Actions:           actions,
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
		InboundHook: func(_ context.Context, ev imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
			hooked <- ev
			return ev, true, nil
		},
		HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil },
	}
	a, conn, _ := startTestAdapter(t, s, cfg)
	msg := `{"cmd":"aibot_msg_callback","headers":{"req_id":"ev1"},"body":{"msgid":"m1","aibotid":"bot","chattype":"single","from":{"userid":"alice"},"msgtype":"text","text":{"content":"hi"}}}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-hooked:
		if got.Provider != "wecom" || got.TenantID != "ww-corp" {
			t.Fatalf("unexpected event %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("inbound hook not called")
	}
	raw, _ := json.Marshal(imgateway.OutboxPayload{Provider: "wecom", TenantID: "ww-corp", ExternalUserID: "alice", Text: "执行完成"})
	outErr := make(chan error, 1)
	go func() {
		outErr <- a.SendOutbox(t.Context(), imgateway.Outbox{ID: "ob1", Kind: imgateway.OutboxKindFlowCompleted, Payload: raw})
	}()
	f := s.next(t)
	if f.Command != "aibot_send_msg" || !strings.Contains(string(f.Body), `"chat_type":1`) {
		t.Fatalf("frame=%s body=%s", f.Command, f.Body)
	}
	ack(t, conn, f, 0)
	if err := <-outErr; err != nil {
		t.Fatalf("outbox err=%v", err)
	}
	a.recordActionCard("skyact_r1", "alice", "确认", map[string]imgateway.CardAction{"ok": {Action: "interaction", ActionToken: "tok"}})
	evFrame := frame{Command: "aibot_event_callback", Body: json.RawMessage(`{"msgid":"m2","aibotid":"bot","chattype":"single","from":{"userid":"alice"},"msgtype":"event","event":{"eventtype":"template_card_event","task_id":"skyact_r1","event_key":"ok"}}`)}
	evFrame.Headers.RequestID = "req-act-1"
	actionErr := make(chan error, 1)
	go func() { actionErr <- a.handleRoleActionEvent(t.Context(), evFrame) }()
	uf := s.next(t)
	if uf.Command != "aibot_respond_update_msg" {
		t.Fatalf("expected update frame, got %s", uf.Command)
	}
	ack(t, conn, uf, 0)
	if err := <-actionErr; err != nil {
		t.Fatalf("action err=%v", err)
	}
	if len(actions.got) != 1 || actions.got[0].ExternalMessageID != "skyact_r1" {
		t.Fatalf("actions=%+v", actions.got)
	}
}

func TestWeComSendAppDirectMarkdownByUserID(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		body := `{"errcode":0,"access_token":"tok"}`
		if strings.Contains(r.URL.Path, "message/send") {
			body = `{"errcode":0}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	if err := sendAppDirectMarkdownWithBase(t.Context(), defaultWeComAPIBase, client, "ww1", "1000002", "sec", "alice", "内容"); err != nil || calls != 2 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
