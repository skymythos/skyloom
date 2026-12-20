package dingtalk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type receiptStore struct {
	mu    sync.Mutex
	raw   json.RawMessage
	reply imgateway.Reply
	saves int
}

func (s *receiptStore) SaveReplyDelivery(_ context.Context, reply imgateway.Reply, raw json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw = append([]byte(nil), raw...)
	s.reply = reply
	s.saves++
	return nil
}

func config(store *receiptStore) imgateway.AdapterConfig {
	return imgateway.AdapterConfig{Provider: "dingtalk", TenantID: "app", AppID: "app", AppSecret: "secret", RobotCode: "robot", RoleIngress: imgateway.RoleIngress{ConnectionID: "conn", ManagedAgentID: "role", ExternalScope: "app", ExternalBotID: "robot", BindingGeneration: 1}, HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil }, BotReplies: store}
}

func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

// 用真实 WebSocket 帧核对 ping 和关闭；失败的角色消息不能被确认成已受理。
func TestStreamWireAndStop(t *testing.T) {
	store := &receiptStore{}
	a, err := New(config(store))
	if err != nil {
		t.Fatal(err)
	}
	acks := make(chan streamAck, 2)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ticket") != "ticket" {
			t.Error("missing ticket")
		}
		conn, e := upgrader.Upgrade(w, r, nil)
		if e != nil {
			t.Error(e)
			return
		}
		defer func() { _ = conn.Close() }()
		for _, raw := range []string{`{"type":"SYSTEM","headers":{"messageId":"1","topic":"ping"},"data":"ping"}`, `{"type":"CALLBACK","headers":{"messageId":"2","topic":"/v1.0/im/bot/messages/get"},"data":"{\"chatbotUserId\":\"bot\",\"robotCode\":\"robot\"}"}`} {
			if e = conn.WriteMessage(websocket.TextMessage, []byte(raw)); e != nil {
				return
			}
			var ack streamAck
			if e = conn.ReadJSON(&ack); e != nil {
				return
			}
			acks <- ack
		}
		_, _, _ = conn.ReadMessage()
	}))
	defer server.Close()
	a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1.0/gateway/connections/open" {
			t.Errorf("path %s", r.URL.Path)
		}
		var v map[string]any
		_ = json.NewDecoder(r.Body).Decode(&v)
		if v["clientId"] != "app" || v["clientSecret"] != "secret" {
			t.Error("bad credentials")
		}
		return response(`{"endpoint":"wss://wss-open-connection.dingtalk.com/ws","ticket":"ticket"}`), nil
	})
	a.dial = func(ctx context.Context, endpoint string) (*websocket.Conn, error) {
		if !strings.Contains(endpoint, "ticket=ticket") {
			t.Error("ticket absent")
		}
		c, resp, e := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws?ticket=ticket", nil)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return c, e
	}
	done := make(chan error, 1)
	go func() { done <- a.Start(context.Background()) }()
	for i, expected := range []int{200, 500} {
		select {
		case ack := <-acks:
			if ack.Code != expected || (i == 0 && ack.Data != "ping") {
				t.Fatalf("ack=%+v", ack)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing ack")
		}
	}
	if err := a.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stop blocked")
	}
}

func TestGroupSendAndCheckpoint(t *testing.T) {
	store := &receiptStore{}
	cfg := config(store)
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()
	calls := 0
	a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path == "/v1.0/oauth2/accessToken" {
			return response(`{"accessToken":"token"}`), nil
		}
		if r.URL.Path != "/v1.0/robot/groupMessages/send" || r.Header.Get("x-acs-dingtalk-access-token") != "token" {
			t.Error("wrong endpoint or auth")
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["robotCode"] != "robot" || body["openConversationId"] != "group" || body["msgKey"] != "sampleText" || body["msgParam"] != `{"content":"hello"}` {
			t.Errorf("body=%v", body)
		}
		return response(`{"processQueryKey":"receipt"}`), nil
	})
	r := imgateway.Reply{ID: "reply", Provider: "dingtalk", TenantID: "app", ChatID: "group", ChatType: imgateway.ChatTypeGroup, PlainText: true, Text: "hello", ConnectionID: "conn", ManagedAgentID: "role", ExternalScope: "app", ExternalBotID: "robot", BindingGeneration: 1}
	if err := a.SendBotReply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if store.reply.DeliveryReceiptID != "receipt" || store.reply.ExternalMessageID != "" || store.saves != 2 {
		t.Fatalf("receipt=%q external=%q saves=%d", store.reply.DeliveryReceiptID, store.reply.ExternalMessageID, store.saves)
	}
	r.Delivery = append([]byte(nil), store.raw...)
	if err := a.SendBotReply(context.Background(), r); err != nil || calls != 2 || store.saves != 3 || store.reply.DeliveryReceiptID != "receipt" {
		t.Fatalf("repeat err=%v calls=%d saves=%d receipt=%q", err, calls, store.saves, store.reply.DeliveryReceiptID)
	}
	r.ChatID = "other"
	if err := a.SendBotReply(context.Background(), r); err == nil || calls != 2 {
		t.Fatal("foreign checkpoint accepted")
	}
}
