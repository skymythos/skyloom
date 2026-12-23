package imtransport

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

type checkpoints struct{ saved chan imgateway.Reply }

func (c checkpoints) SaveReplyDelivery(_ context.Context, reply imgateway.Reply, delivery json.RawMessage) error {
	var value struct {
		MessageID string `json:"messageId"`
		Closed    bool   `json:"closed"`
	}
	if err := json.Unmarshal(delivery, &value); err != nil || value.MessageID != "om_sent" || !value.Closed {
		return imgateway.ErrInvalid
	}
	c.saved <- reply
	return nil
}

// 真实注册表与官方 Lark 插件通过本地供应商 HTTP fixture 发送，不能用空实现替代。
func TestRegisteredServiceRunsOriginalLarkPluginAndCallbacks(t *testing.T) {
	var replies, reactions atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"fixture-token","expire":7200}`))
		case "/open-apis/im/v1/messages/om_root/reply":
			replies.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_sent"}}`))
		case "/open-apis/im/v1/messages/om_root/reactions":
			reactions.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"data":{"reaction_id":"reaction"}}`))
		default:
			t.Errorf("unexpected provider request: %s", r.URL.Path)
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	defer provider.Close()
	listener := bufconn.Listen(4 << 20)
	server := grpc.NewServer()
	if err := Register(server, "fixture-token"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	defer func() { _ = listener.Close() }()
	store := checkpoints{saved: make(chan imgateway.Reply, 1)}
	cfg := imgateway.AdapterConfig{Provider: "feishu", TenantID: "tenant", AppID: "gateway-integration-app", AppSecret: "secret", Domain: provider.URL, BotReplies: store,
		HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil }, AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil }}
	adapter, err := transport.Open(t.Context(), "http://im.test", "fixture-token", cfg, grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = adapter.Stop(ctx)
	}()
	reply := imgateway.Reply{ID: "durable-reply", PlainText: true, Provider: "feishu", TenantID: "tenant", ChatID: "chat", ReplyTo: "om_root", Text: "answer", LeaseToken: "lease", Revision: 23}
	if err := adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	select {
	case saved := <-store.saved:
		if saved.LeaseToken != "lease" || saved.Revision != 23 {
			t.Fatalf("checkpoint identity changed: %+v", saved)
		}
	default:
		t.Fatal("send returned before CP checkpoint was saved")
	}
	reply.Streaming = true
	if err := adapter.Acknowledge(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if replies.Load() != 1 || reactions.Load() != 1 {
		t.Fatalf("original plugin did not deliver: replies=%d reactions=%d", replies.Load(), reactions.Load())
	}
}

func TestRegistrationRequiresAuthentication(t *testing.T) {
	if err := Register(grpc.NewServer(), ""); err == nil {
		t.Fatal("anonymous service registered")
	}
}
