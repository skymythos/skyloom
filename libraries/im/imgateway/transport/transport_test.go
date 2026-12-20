package transport

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

type plugin struct {
	config  imgateway.AdapterConfig
	start   func(context.Context) error
	send    func(context.Context, imgateway.Reply) error
	outbox  func(context.Context, imgateway.Outbox) error
	ack     func(context.Context, imgateway.Reply) error
	stopped chan struct{}
	once    sync.Once
}

func (p *plugin) Start(ctx context.Context) error {
	if p.start != nil {
		return p.start(ctx)
	}
	<-ctx.Done()
	return nil
}
func (p *plugin) Stop(context.Context) error { p.once.Do(func() { close(p.stopped) }); return nil }
func (p *plugin) SendBotReply(ctx context.Context, r imgateway.Reply) error {
	if p.send != nil {
		return p.send(ctx, r)
	}
	return nil
}
func (p *plugin) SendOutbox(ctx context.Context, o imgateway.Outbox) error {
	if p.outbox != nil {
		return p.outbox(ctx, o)
	}
	return nil
}
func (p *plugin) Acknowledge(ctx context.Context, r imgateway.Reply) error {
	if p.ack != nil {
		return p.ack(ctx, r)
	}
	return nil
}

func baseConfig() imgateway.AdapterConfig {
	return imgateway.AdapterConfig{Provider: "lark", TenantID: "tenant", AppID: "app", AppSecret: "secret",
		HandleInbound:     func(context.Context, imgateway.InboundEvent) error { return nil },
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
	}
}

type fixture struct {
	adapter *Adapter
	plugin  *plugin
	server  *grpc.Server
}

func newFixture(t *testing.T, config imgateway.AdapterConfig, configure func(*plugin)) fixture {
	t.Helper()
	listener := bufconn.Listen(4 << 20)
	server := grpc.NewServer()
	opened := make(chan *plugin, 1)
	service, err := NewServer("token", func(cfg imgateway.AdapterConfig) (imgateway.Adapter, error) {
		p := &plugin{config: cfg, stopped: make(chan struct{})}
		if configure != nil {
			configure(p)
		}
		opened <- p
		return p, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pb.RegisterIMTransportServiceServer(server, service)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	adapter, err := Open(t.Context(), "http://im.test", "token", config, grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = adapter.Stop(ctx)
	})
	return fixture{adapter, <-opened, server}
}

func awaitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for lifecycle signal")
	}
}

func TestReentrantInboundCallsReplyAndPersistsCheckpoint(t *testing.T) {
	config := baseConfig()
	delivery := &replyStore{delivery: make(chan deliveryRecord, 1)}
	config.BotReplies = delivery
	var adapter *Adapter
	inbound := make(chan struct{})
	config.InboundHook = func(ctx context.Context, event imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
		event.Text = "normalized"
		return event, false, nil
	}
	config.HandleInbound = func(ctx context.Context, event imgateway.InboundEvent) error {
		if event.Text != "normalized" {
			return imgateway.ErrInvalid
		}
		err := adapter.SendBotReply(ctx, richReply())
		close(inbound)
		return err
	}
	f := newFixture(t, config, func(p *plugin) {
		p.start = func(ctx context.Context) error {
			event := imgateway.InboundEvent{Provider: "lark", TenantID: "tenant", Text: "raw"}
			updated, handled, err := p.config.InboundHook(ctx, event)
			if err != nil || handled {
				return imgateway.ErrInvalid
			}
			if err = p.config.HandleInbound(ctx, updated); err != nil {
				return err
			}
			<-ctx.Done()
			return nil
		}
		p.send = func(ctx context.Context, reply imgateway.Reply) error {
			if !reflect.DeepEqual(reply, richReply()) {
				return imgateway.ErrInvalid
			}
			return p.config.BotReplies.SaveReplyDelivery(ctx, reply, json.RawMessage(`{"messageId":"om_1","sequence":17}`))
		}
	})
	adapter = f.adapter
	done := make(chan error, 1)
	go func() { done <- adapter.Start(t.Context()) }()
	awaitSignal(t, inbound)
	select {
	case saved := <-delivery.delivery:
		if saved.Reply.LeaseToken != "lease" || saved.Reply.Revision != 9 || string(saved.Delivery) != `{"messageId":"om_1","sequence":17}` {
			t.Fatalf("checkpoint changed: %+v", saved)
		}
	case <-time.After(time.Second):
		t.Fatal("checkpoint was not saved")
	}
	if err := adapter.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Start did not exit")
	}
	awaitSignal(t, f.plugin.stopped)
}

func richReply() imgateway.Reply {
	return imgateway.Reply{ID: "reply", Provider: "lark", TenantID: "tenant", ChatID: "chat", ChatType: imgateway.ChatTypeDirect, Text: "answer", Revision: 9, LeaseToken: "lease", Delivery: json.RawMessage(`{"cardId":"card"}`),
		Interaction: &imgateway.InteractionView{Title: "approval", Actions: []imgateway.InteractionButton{{Label: "confirm", ActionToken: "opaque"}}},
		View:        &imgateway.ConversationView{Question: &imgateway.UserQuestionView{ID: "question", Revision: 1 << 54, Schema: json.RawMessage(`{"type":"object"}`)}, TaskDraft: &imgateway.TaskDraftView{Version: 1 << 55, DraftID: "draft", Revision: 7}},
	}
}

type replyStore struct {
	delivery chan deliveryRecord
	err      error
}

func (s *replyStore) SaveReplyDelivery(_ context.Context, reply imgateway.Reply, delivery json.RawMessage) error {
	if s.err != nil {
		return s.err
	}
	s.delivery <- deliveryRecord{reply, delivery}
	return nil
}

type progressStore struct {
	message string
	key     imgateway.ProgressKey
	at      time.Time
}

func (s *progressStore) ProgressCardMessageID(_ context.Context, key imgateway.ProgressKey) (string, error) {
	s.key = key
	if s.message == "" {
		return "", imgateway.ErrNotFound
	}
	return s.message, nil
}
func (s *progressStore) RecordProgressCardMessageID(_ context.Context, key imgateway.ProgressKey, id string, at time.Time) error {
	s.key, s.message, s.at = key, id, at
	return nil
}

type actionHandler func(context.Context, imgateway.CardActionEvent) error

func (f actionHandler) HandleCardAction(ctx context.Context, event imgateway.CardActionEvent) error {
	return f(ctx, event)
}

func TestCallbacksPreserveCardsActionsStateAndAcknowledgements(t *testing.T) {
	config := baseConfig()
	store := &progressStore{}
	config.Cards = store
	group := make(chan struct{})
	state := make(chan struct{})
	config.GroupLifecycle = func(_ context.Context, event imgateway.GroupLifecycleEvent) error {
		if event.Kind != imgateway.GroupLifecycleDisbanded {
			return imgateway.ErrInvalid
		}
		close(group)
		return nil
	}
	config.OnState = func(value string, err error) {
		if value == imgateway.StateConnected && err == nil {
			close(state)
		}
	}
	config.ThreadPolicy = func(_ context.Context, _, _, chat, thread string) (bool, error) {
		return chat == "chat" && thread == "root", nil
	}
	config.Actions = actionHandler(func(context.Context, imgateway.CardActionEvent) error {
		return &imgateway.ActionRejection{Message: "此操作已过期。"}
	})
	acked := make(chan struct{})
	f := newFixture(t, config, func(p *plugin) {
		p.ack = func(context.Context, imgateway.Reply) error { close(acked); return nil }
		p.outbox = func(ctx context.Context, outbox imgateway.Outbox) error {
			if err := p.config.AuthorizeDelivery(ctx, outbox); err != nil {
				return err
			}
			threaded, err := p.config.ThreadPolicy(ctx, "lark", "tenant", "chat", "root")
			if err != nil || !threaded {
				return imgateway.ErrInvalid
			}
			key := imgateway.ProgressKey{Provider: "lark", TenantID: "tenant", TurnID: "turn"}
			_, err = p.config.Cards.ProgressCardMessageID(ctx, key)
			if !errors.Is(err, imgateway.ErrNotFound) {
				return imgateway.ErrInvalid
			}
			if err = p.config.Cards.RecordProgressCardMessageID(ctx, key, "om_card", time.Unix(20, 0).UTC()); err != nil {
				return err
			}
			p.config.OnState(imgateway.StateConnected, nil)
			return p.config.GroupLifecycle(ctx, imgateway.GroupLifecycleEvent{Provider: "lark", TenantID: "tenant", AppID: "app", ExternalChatID: "chat", EventID: "disbanded-event", Kind: imgateway.GroupLifecycleDisbanded})
		}
	})
	if err := f.adapter.SendOutbox(t.Context(), imgateway.Outbox{Payload: []byte(`{"provider":"lark","tenantId":"tenant"}`)}); err != nil {
		t.Fatal(err)
	}
	if store.message != "om_card" || !store.at.Equal(time.Unix(20, 0)) {
		t.Fatalf("card checkpoint not recorded: %+v", store)
	}
	awaitSignal(t, state)
	awaitSignal(t, group)
	if err := f.adapter.Acknowledge(t.Context(), richReply()); err != nil {
		t.Fatal(err)
	}
	awaitSignal(t, acked)
	err := f.plugin.config.Actions.HandleCardAction(t.Context(), imgateway.CardActionEvent{Provider: "lark", TenantID: "tenant"})
	var rejection *imgateway.ActionRejection
	if !errors.As(err, &rejection) || rejection.Message != "此操作已过期。" {
		t.Fatalf("action rejection changed: %v", err)
	}
}

func TestCheckpointFailureIsNotAcknowledgedAsSuccessfulDelivery(t *testing.T) {
	config := baseConfig()
	config.BotReplies = &replyStore{err: imgateway.ErrLeaseLost}
	f := newFixture(t, config, func(p *plugin) {
		p.send = func(ctx context.Context, reply imgateway.Reply) error {
			return p.config.BotReplies.SaveReplyDelivery(ctx, reply, json.RawMessage(`{"messageId":"sent-but-uncheckpointed"}`))
		}
	})
	if err := f.adapter.SendBotReply(t.Context(), richReply()); !errors.Is(err, imgateway.ErrLeaseLost) {
		t.Fatalf("lost lease incorrectly confirmed: %v", err)
	}
}
