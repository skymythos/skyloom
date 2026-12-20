package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// 发送后连接断开时模拟进程重建；租约重放必须保留 unknown，不能再发。
func TestPendingSurvivesAdapterRestart(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	a, _, _ := startTestAdapter(t, s, cfg)
	r := replyFor(cfg)
	result := make(chan error, 1)
	go func() { result <- a.SendBotReply(context.Background(), r) }()
	_ = s.next(t)
	store.mu.Lock()
	r.Delivery = append([]byte(nil), store.deliveries[0]...)
	store.mu.Unlock()
	if err := a.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, imgateway.ErrUnavailable) {
		t.Fatalf("interrupted send: %v", err)
	}
	second := newTestServer(t)
	restarted, _, _ := startTestAdapter(t, second, cfg)
	if err := restarted.SendBotReply(context.Background(), r); !errors.Is(err, imgateway.ErrUnavailable) {
		t.Fatalf("pending replay: %v", err)
	}
	select {
	case f := <-second.frames:
		t.Fatalf("unexpected resend %s", f.Command)
	default:
	}
	if store.count() != 1 {
		t.Fatal("pending replay wrote a success checkpoint")
	}
}

// 回执只代表供应商 ACK，重放相同修订时恢复回执而不再次发送。
func TestAcknowledgedReceiptRestoredOnReplay(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	a, conn, _ := startTestAdapter(t, s, cfg)
	r := replyFor(cfg)
	result := make(chan error, 1)
	go func() { result <- a.SendBotReply(context.Background(), r) }()
	f := s.next(t)
	store.mu.Lock()
	var pending delivery
	parseErr := json.Unmarshal(store.deliveries[0], &pending)
	pendingReply := store.replies[0]
	store.mu.Unlock()
	if parseErr != nil || !pending.Pending || pending.ReceiptID != "" || pendingReply.DeliveryReceiptID != "" || pendingReply.ExternalMessageID != "" {
		t.Fatal("only unconfirmed pending may be saved before ACK")
	}
	ack(t, conn, f, 0)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	first := store.replies[1]
	r.Delivery = append([]byte(nil), store.deliveries[1]...)
	store.mu.Unlock()
	if first.DeliveryReceiptID != f.Headers.RequestID || first.ExternalMessageID != "" {
		t.Fatalf("incorrect receipt %+v", first)
	}
	if err := a.SendBotReply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	replay := store.replies[2]
	store.mu.Unlock()
	if replay.DeliveryReceiptID != f.Headers.RequestID || replay.ExternalMessageID != "" {
		t.Fatalf("incorrect replay receipt %+v", replay)
	}
	select {
	case frame := <-s.frames:
		t.Fatalf("unexpected replay send %s", frame.Command)
	default:
	}
}
