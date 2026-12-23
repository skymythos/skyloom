package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

// 真实帧验证：第一个回调持久受理完成前不能 ACK，失败的受理返回失败 ACK。
func TestCallbackAckFollowsAcceptance(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	acks := make(chan streamAck, 2)
	cfg := config(&receiptStore{})
	n := 0
	cfg.HandleInbound = func(context.Context, imgateway.InboundEvent) error {
		n++
		entered <- struct{}{}
		if n == 1 {
			<-release
			return nil
		}
		return errors.New("persist failure")
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for _, id := range []string{"one", "two"} {
			msg := sampleCallback("1")
			msg.Type = "CALLBACK"
			msg.Headers.Topic = callbackTopic
			msg.Headers.MessageID = id
			if conn.WriteJSON(msg) != nil {
				return
			}
			var ack streamAck
			if conn.ReadJSON(&ack) != nil {
				return
			}
			acks <- ack
		}
		_, _, _ = conn.ReadMessage()
	}))
	defer server.Close()
	a.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return response(`{"endpoint":"wss://wss-open-connection.dingtalk.com/ws","ticket":"ticket"}`), nil
	})
	a.dial = func(ctx context.Context, _ string) (*websocket.Conn, error) {
		c, resp, e := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return c, e
	}
	done := make(chan error, 1)
	go func() { done <- a.Start(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("missing callback")
	}
	select {
	case ack := <-acks:
		t.Fatalf("premature ack %+v", ack)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for _, want := range []int{200, 500} {
		select {
		case ack := <-acks:
			if ack.Code != want {
				raw, _ := json.Marshal(ack)
				t.Fatalf("ack %s", raw)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing ack")
		}
	}
	_ = a.Stop(context.Background())
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stop stuck")
	}
}
