package wecom

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// 认证响应没有 errcode 时不能因 Go 零值而开放连接，也不能泄露凭据。
func TestSubscriptionRequiresExplicitSuccess(t *testing.T) {
	s := newTestServer(t)
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), &testStore{})
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.url = "ws" + strings.TrimPrefix(s.server.URL, "http")
	result := make(chan error, 1)
	go func() { result <- a.Start(context.Background()) }()
	conn := <-s.conn
	f := s.next(t)
	ack(t, conn, f, nil)
	select {
	case err := <-result:
		if !errors.Is(err, imgateway.ErrUnavailable) || strings.Contains(err.Error(), cfg.BotSecret) {
			t.Fatalf("invalid authentication result %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("authentication did not fail")
	}
	if err := a.SendBotReply(context.Background(), replyFor(cfg)); !errors.Is(err, imgateway.ErrIdentityUnverified) {
		t.Fatalf("gate open: %v", err)
	}
}

func TestHeartbeatAndUnknownSendOutcome(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	a, conn, _ := startTestAdapter(t, s, cfg)
	// 启动后不修改定时器，直接验证心跳请求的 wire 格式。
	ping := make(chan error, 1)
	go func() { ping <- a.request(context.Background(), "ping", nil) }()
	f := s.next(t)
	if f.Command != "ping" || len(f.Body) != 0 {
		t.Fatalf("invalid heartbeat %+v", f)
	}
	ack(t, conn, f, 0)
	if err := <-ping; err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- a.SendBotReply(context.Background(), replyFor(cfg)) }()
	f = s.next(t)
	if f.Command != "aibot_send_msg" {
		t.Fatalf("unexpected command %s", f.Command)
	}
	if err := <-result; !errors.Is(err, imgateway.ErrUnavailable) {
		t.Fatalf("timeout: %v", err)
	}
	if store.count() != 1 {
		t.Fatal("unknown outcome missing pending checkpoint")
	}
	select {
	case f := <-s.frames:
		t.Fatalf("unexpected automatic retry: %s", f.Command)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestRejectUnsupportedOperationsAndMismatchedCheckpoint(t *testing.T) {
	s := newTestServer(t)
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), &testStore{})
	a, _, _ := startTestAdapter(t, s, cfg)
	for _, change := range []func(*imgateway.Reply){
		func(r *imgateway.Reply) { r.Threaded = true },
		func(r *imgateway.Reply) { r.ChatType = "" },
		func(r *imgateway.Reply) { r.Setup = &imgateway.RoleSetupCard{} },
		func(r *imgateway.Reply) { r.AnswerActions = true },
		func(r *imgateway.Reply) {
			r.Delivery = []byte(`{"replyId":"other","chatId":"user","chatType":"direct","revision":1}`)
		},
	} {
		r := replyFor(cfg)
		change(&r)
		if err := a.SendBotReply(context.Background(), r); !errors.Is(err, imgateway.ErrInvalid) {
			t.Fatalf("unsupported reply returned %v", err)
		}
	}
	select {
	case f := <-s.frames:
		t.Fatalf("unexpected send %s", f.Command)
	default:
	}
}
