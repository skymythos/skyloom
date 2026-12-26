package transport

import (
	"context"
	"encoding/json"
	"time"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func callbacks(config imgateway.AdapterConfig) []pb.Operation {
	result := []pb.Operation{pb.Operation_OPERATION_HANDLE_INBOUND, pb.Operation_OPERATION_AUTHORIZE_DELIVERY}
	optional := []struct {
		enabled    bool
		operations []pb.Operation
	}{
		{config.OnState != nil, []pb.Operation{pb.Operation_OPERATION_STATE}},
		{config.InboundHook != nil, []pb.Operation{pb.Operation_OPERATION_INBOUND_HOOK}},
		{config.ThreadPolicy != nil, []pb.Operation{pb.Operation_OPERATION_THREAD_POLICY}},
		{config.Cards != nil, []pb.Operation{pb.Operation_OPERATION_CARD_MESSAGE_ID, pb.Operation_OPERATION_RECORD_CARD_MESSAGE_ID}},
		{config.Actions != nil, []pb.Operation{pb.Operation_OPERATION_CARD_ACTION}},
		{config.BotReplies != nil, []pb.Operation{pb.Operation_OPERATION_SAVE_REPLY_DELIVERY}},
		{config.GroupLifecycle != nil, []pb.Operation{pb.Operation_OPERATION_GROUP_LIFECYCLE}},
	}
	for _, entry := range optional {
		if entry.enabled {
			result = append(result, entry.operations...)
		}
	}
	return result
}

type callbackProxy struct{ peer *peer }

func (c callbackProxy) ProgressCardMessageID(ctx context.Context, key imgateway.ProgressKey) (string, error) {
	var result string
	err := c.peer.call(ctx, pb.Operation_OPERATION_CARD_MESSAGE_ID, key, &result)
	return result, err
}
func (c callbackProxy) RecordProgressCardMessageID(ctx context.Context, key imgateway.ProgressKey, message string, at time.Time) error {
	return c.peer.call(ctx, pb.Operation_OPERATION_RECORD_CARD_MESSAGE_ID, cardRecord{key, message, at}, &empty{})
}
func (c callbackProxy) SaveReplyDelivery(ctx context.Context, reply imgateway.Reply, delivery json.RawMessage) error {
	return c.peer.call(ctx, pb.Operation_OPERATION_SAVE_REPLY_DELIVERY, deliveryRecord{reply, delivery}, &empty{})
}
func (c callbackProxy) HandleCardAction(ctx context.Context, event imgateway.CardActionEvent) error {
	return c.peer.call(ctx, pb.Operation_OPERATION_CARD_ACTION, event, &empty{})
}
func (c callbackProxy) inboundHook(config imgateway.AdapterConfig) func(context.Context, imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
	return func(ctx context.Context, event imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
		var result hookResult
		err := c.peer.call(ctx, pb.Operation_OPERATION_INBOUND_HOOK, event, &result)
		if err == nil && !result.Handled && !scoped(config, result.Event.Provider, result.Event.TenantID) {
			err = imgateway.ErrForbidden
		}
		return result.Event, result.Handled, err
	}
}

// configureCallbacks 仅恢复首帧声明的能力；缺失的可选端口仍为 nil。
func configureCallbacks(config *imgateway.AdapterConfig, p *peer, enabled map[pb.Operation]bool) {
	proxy := callbackProxy{p}
	config.HandleInbound = func(ctx context.Context, event imgateway.InboundEvent) error {
		return p.call(ctx, pb.Operation_OPERATION_HANDLE_INBOUND, event, &empty{})
	}
	config.AuthorizeDelivery = func(ctx context.Context, outbox imgateway.Outbox) error {
		return p.call(ctx, pb.Operation_OPERATION_AUTHORIZE_DELIVERY, outbox, &empty{})
	}
	if enabled[pb.Operation_OPERATION_STATE] {
		config.OnState = func(state string, err error) {
			if callErr := p.call(p.ctx, pb.Operation_OPERATION_STATE, stateReport{state, wireError(err)}, &empty{}); callErr != nil {
				p.stop()
			}
		}
	}
	if enabled[pb.Operation_OPERATION_INBOUND_HOOK] {
		config.InboundHook = proxy.inboundHook(*config)
	}
	if enabled[pb.Operation_OPERATION_THREAD_POLICY] {
		config.ThreadPolicy = func(ctx context.Context, provider, tenant, chat, thread string) (bool, error) {
			var result bool
			err := p.call(ctx, pb.Operation_OPERATION_THREAD_POLICY, threadInput{provider, tenant, chat, thread}, &result)
			return result, err
		}
	}
	if enabled[pb.Operation_OPERATION_CARD_MESSAGE_ID] {
		config.Cards = proxy
	}
	if enabled[pb.Operation_OPERATION_CARD_ACTION] {
		config.Actions = proxy
	}
	if enabled[pb.Operation_OPERATION_SAVE_REPLY_DELIVERY] {
		config.BotReplies = proxy
	}
	if enabled[pb.Operation_OPERATION_GROUP_LIFECYCLE] {
		config.GroupLifecycle = func(ctx context.Context, event imgateway.GroupLifecycleEvent) error {
			return p.call(ctx, pb.Operation_OPERATION_GROUP_LIFECYCLE, event, &empty{})
		}
	}
}

func scoped(config imgateway.AdapterConfig, provider, tenant string) bool {
	return config.Provider == provider && config.TenantID == tenant
}

type controlCallbacks struct{ config imgateway.AdapterConfig }

func callbackHandler(config imgateway.AdapterConfig) dispatch {
	c := controlCallbacks{config}
	handlers := map[pb.Operation]func(context.Context, []byte) (any, error){
		pb.Operation_OPERATION_HANDLE_INBOUND:         c.inbound,
		pb.Operation_OPERATION_INBOUND_HOOK:           c.hook,
		pb.Operation_OPERATION_AUTHORIZE_DELIVERY:     c.authorize,
		pb.Operation_OPERATION_THREAD_POLICY:          c.thread,
		pb.Operation_OPERATION_STATE:                  c.state,
		pb.Operation_OPERATION_CARD_MESSAGE_ID:        c.card,
		pb.Operation_OPERATION_RECORD_CARD_MESSAGE_ID: c.recordCard,
		pb.Operation_OPERATION_CARD_ACTION:            c.action,
		pb.Operation_OPERATION_SAVE_REPLY_DELIVERY:    c.delivery,
		pb.Operation_OPERATION_GROUP_LIFECYCLE:        c.group,
	}
	enabled := make(map[pb.Operation]bool)
	for _, op := range callbacks(config) {
		enabled[op] = true
	}
	return func(ctx context.Context, op pb.Operation, data []byte) (any, error) {
		handler := handlers[op]
		if !enabled[op] || handler == nil {
			return nil, imgateway.ErrForbidden
		}
		return handler(ctx, data)
	}
}

func (c controlCallbacks) inbound(ctx context.Context, data []byte) (any, error) {
	return effect(ctx, data, func(ctx context.Context, event imgateway.InboundEvent) error {
		if !scoped(c.config, event.Provider, event.TenantID) {
			return imgateway.ErrForbidden
		}
		return c.config.HandleInbound(ctx, event)
	})
}
func (c controlCallbacks) hook(ctx context.Context, data []byte) (any, error) {
	return invoke(ctx, data, func(ctx context.Context, event imgateway.InboundEvent) (any, error) {
		if !scoped(c.config, event.Provider, event.TenantID) {
			return nil, imgateway.ErrForbidden
		}
		updated, handled, err := c.config.InboundHook(ctx, event)
		return hookResult{updated, handled}, err
	})
}
func (c controlCallbacks) authorize(ctx context.Context, data []byte) (any, error) {
	return effect(ctx, data, c.config.AuthorizeDelivery)
}
func (c controlCallbacks) thread(ctx context.Context, data []byte) (any, error) {
	return invoke(ctx, data, func(ctx context.Context, input threadInput) (any, error) {
		if !scoped(c.config, input.Provider, input.TenantID) {
			return nil, imgateway.ErrForbidden
		}
		return c.config.ThreadPolicy(ctx, input.Provider, input.TenantID, input.ChatID, input.ThreadID)
	})
}
func (c controlCallbacks) state(ctx context.Context, data []byte) (any, error) {
	return effect(ctx, data, func(_ context.Context, input stateReport) error {
		c.config.OnState(input.State, localError(input.Error))
		return nil
	})
}
func (c controlCallbacks) card(ctx context.Context, data []byte) (any, error) {
	return invoke(ctx, data, func(ctx context.Context, key imgateway.ProgressKey) (any, error) {
		if !scoped(c.config, key.Provider, key.TenantID) {
			return nil, imgateway.ErrForbidden
		}
		return c.config.Cards.ProgressCardMessageID(ctx, key)
	})
}
func (c controlCallbacks) recordCard(ctx context.Context, data []byte) (any, error) {
	return effect(ctx, data, func(ctx context.Context, value cardRecord) error {
		if !scoped(c.config, value.Key.Provider, value.Key.TenantID) {
			return imgateway.ErrForbidden
		}
		return c.config.Cards.RecordProgressCardMessageID(ctx, value.Key, value.MessageID, value.At)
	})
}
func (c controlCallbacks) action(ctx context.Context, data []byte) (any, error) {
	return effect(ctx, data, func(ctx context.Context, value imgateway.CardActionEvent) error {
		if !scoped(c.config, value.Provider, value.TenantID) {
			return imgateway.ErrForbidden
		}
		return c.config.Actions.HandleCardAction(ctx, value)
	})
}
func (c controlCallbacks) delivery(ctx context.Context, data []byte) (any, error) {
	return effect(ctx, data, func(ctx context.Context, value deliveryRecord) error {
		if !scoped(c.config, value.Reply.Provider, value.Reply.TenantID) || !json.Valid(value.Delivery) {
			return imgateway.ErrForbidden
		}
		return c.config.BotReplies.SaveReplyDelivery(ctx, value.Reply, value.Delivery)
	})
}
func (c controlCallbacks) group(ctx context.Context, data []byte) (any, error) {
	return effect(ctx, data, func(ctx context.Context, value imgateway.GroupLifecycleEvent) error {
		validKind := value.Kind == imgateway.GroupLifecycleDisbanded || value.Kind == imgateway.GroupLifecycleBotAdded || value.Kind == imgateway.GroupLifecycleBotRemoved
		if !scoped(c.config, value.Provider, value.TenantID) || value.AppID != c.config.AppID || !validKind || value.EventID == "" || value.ExternalChatID == "" {
			return imgateway.ErrForbidden
		}
		return c.config.GroupLifecycle(ctx, value)
	})
}
