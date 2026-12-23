package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type crashStore struct{ pending json.RawMessage }

func (s *crashStore) SaveReplyDelivery(_ context.Context, reply imgateway.Reply, raw json.RawMessage) error {
	var checkpoint delivery
	if json.Unmarshal(raw, &checkpoint) != nil {
		return imgateway.ErrInvalid
	}
	if !checkpoint.Pending {
		return errors.New("simulated crash before completion")
	}
	if reply.DeliveryReceiptID != "" || reply.ExternalMessageID != "" {
		return imgateway.ErrInvalid
	}
	s.pending = append([]byte(nil), raw...)
	return nil
}

// 供应商已接受但完成检查点未保存时，新实例不得再发一次消息。
func TestPendingSurvivesRestartWithoutDuplicateSend(t *testing.T) {
	store := &crashStore{}
	cfg := config(&receiptStore{})
	cfg.BotReplies = store
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()
	sends := 0
	a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1.0/oauth2/accessToken" {
			return response(`{"accessToken":"token"}`), nil
		}
		sends++
		return response(`{"processQueryKey":"receipt"}`), nil
	})
	r := imgateway.Reply{ID: "reply", Provider: "dingtalk", TenantID: "app", ChatID: "group", ChatType: imgateway.ChatTypeGroup, Text: "hello", ConnectionID: "conn", ManagedAgentID: "role", ExternalScope: "app", ExternalBotID: "robot", BindingGeneration: 1}
	if err := a.SendBotReply(context.Background(), r); err == nil || sends != 1 || len(store.pending) == 0 {
		t.Fatalf("err=%v sends=%d pending=%s", err, sends, store.pending)
	}
	b, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.ready = true
	b.mu.Unlock()
	b.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		t.Error("pending delivery retried network")
		return nil, errors.New("unexpected network")
	})
	r.Delivery = store.pending
	if err := b.SendBotReply(context.Background(), r); !errors.Is(err, imgateway.ErrUnavailable) || sends != 1 {
		t.Fatalf("retry err=%v sends=%d", err, sends)
	}
}
