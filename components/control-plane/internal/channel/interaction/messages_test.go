package interaction

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	core "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
	"time"
)

type channelSource struct {
	denied   bool
	prepared int
}

func (s *channelSource) Prepare(context.Context, core.Intent) (core.PreparedAction, error) {
	s.prepared++
	return core.PreparedAction{SchemaVersion: 1, Payload: json.RawMessage(`{"approval":"bound"}`)}, nil
}
func (s *channelSource) Authorize(context.Context, core.Operation) error { return nil }
func (s *channelSource) Apply(context.Context, core.Operation) (core.Resolution, error) {
	return core.Resolution{State: core.Confirmed, Outcome: json.RawMessage(`{"decision":"approve"}`)}, nil
}
func (s *channelSource) Lookup(context.Context, core.Operation) (core.LookupResult, error) {
	return core.LookupResult{State: core.OutcomeNotFound, ReplaySafe: true}, nil
}
func (s *channelSource) AuthorizeItem(context.Context, core.Scope, core.Item) error {
	if s.denied {
		return core.ErrForbidden
	}
	return nil
}
func (s *channelSource) RefreshItem(_ context.Context, item core.Item) (core.Item, error) {
	return item, nil
}

type replySenderFunc func(context.Context, imgateway.Reply) error

func (f replySenderFunc) SendBotReply(ctx context.Context, r imgateway.Reply) error { return f(ctx, r) }
func TestMessageConfirmationTokenIdentityAndDurableInbox(t *testing.T) {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	messages, _ := NewMessageStore(pool)
	operations, _ := core.NewPostgresStore(pool)
	itemsStore, _ := core.NewPostgresItemStore(pool)
	inbox, _ := conversation.NewPostgresRepository(pool)
	for _, migrate := range []func(context.Context) error{messages.Migrate, messages.Migrate, operations.Migrate, operations.MigrateDeliveries, itemsStore.Migrate, inbox.Migrate} {
		if err = migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	source := &channelSource{}
	authorize := func(context.Context, core.Scope) error { return nil }
	service, _ := core.NewService(operations, map[string]core.Source{"task": source}, authorize)
	items, _ := core.NewItemService(itemsStore, service, map[string]core.ItemSource{"task": source}, authorize)
	item := core.Item{ItemID: "item", WorkspaceID: "workspace", SourceKind: "task", RequestVersion: "version-1", State: "pending", Freshness: "fresh", Title: "交付审核", Actions: []core.Action{{ActionID: "approve", Label: "批准"}, {ActionID: "reject", Label: "拒绝", RequiresReason: true}}, RequestedAt: time.Now().UTC(), ObservedAt: time.Now().UTC()}
	if err = itemsStore.UpsertItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	target, err := core.CanonicalDeliveryTarget(core.DeliveryTarget{Channel: "lark", DestinationKind: "direct_message", Provider: "lark", TenantID: "tenant", ChatID: "chat", UserID: "user", ExternalActorID: "external-user", BindingRevision: 2})
	if err != nil {
		t.Fatal(err)
	}
	event := core.NotificationEvent{WorkspaceID: "workspace", SourceKey: "source", ItemID: "item", Revision: 1, Title: "审核更新"}
	if err = operations.PlanDeliveries(ctx, event, []core.DeliveryTarget{target}); err != nil {
		t.Fatal(err)
	}
	delivery, err := operations.ClaimDelivery(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	actor := "user"
	actions, _ := NewActions(messages, items, func(context.Context, imgateway.CardActionEvent, core.DeliveryTarget, string) (string, error) {
		return actor, nil
	}, inbox)
	var captured imgateway.Reply
	var callback imgateway.CardActionEvent
	sender := ExternalSender{Store: messages, Items: items, Sender: replySenderFunc(func(ctx context.Context, r imgateway.Reply) error {
		captured = r
		callback = imgateway.CardActionEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalMessageID: "message", SenderExternalID: "external-user", Action: imgateway.CardAction{Action: "interaction", ActionToken: r.Interaction.Actions[0].ActionToken}}
		if err := actions.HandleCardAction(ctx, callback); !errors.Is(err, core.ErrUnavailable) {
			t.Fatalf("pending message executed: %v", err)
		}
		r.ExternalMessageID = "message"
		if err := messages.SaveReplyDelivery(ctx, r, json.RawMessage(`{"opaque":"provider-state"}`)); err != nil {
			return err
		}
		if err := actions.HandleCardAction(ctx, callback); !errors.Is(err, core.ErrUnavailable) {
			t.Fatalf("checkpoint activated token early: %v", err)
		}
		return nil
	})}
	receipt, err := sender.SendNotification(ctx, delivery)
	if err != nil || len(receipt) == 0 {
		t.Fatalf("send %s %v", receipt, err)
	}
	prepared, err := messages.PrepareReply(ctx, delivery, item)
	if err != nil || prepared.Interaction.Actions[0].ActionToken != captured.Interaction.Actions[0].ActionToken {
		t.Fatal("rerender changed token", err)
	}
	forwarded := callback
	forwarded.ExternalChatID = "other"
	if err = actions.HandleCardAction(ctx, forwarded); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatal("forward accepted", err)
	}
	actor = "other"
	if err = actions.HandleCardAction(ctx, callback); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatal("wrong actor accepted", err)
	}
	actor = "user"
	invalid := callback
	invalid.Action.Inputs = map[string]string{"extra": "ignored"}
	if err = actions.HandleCardAction(ctx, invalid); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatal("extra inputs accepted", err)
	}
	for range 2 {
		if err = actions.HandleCardAction(ctx, callback); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := inbox.ClaimCardActions(ctx, "lark", "tenant", time.Now().UTC(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("inbox dedupe %d %v", len(jobs), err)
	}
	if jobs[0].Event.Action.ActionToken == callback.Action.ActionToken {
		t.Fatal("raw token copied to inbox")
	}
	if err = actions.ExecuteQueued(ctx, jobs[0]); err != nil {
		t.Fatal(err)
	}
	if err = actions.ExecuteQueued(ctx, jobs[0]); err != nil {
		t.Fatal(err)
	}
	if source.prepared != 1 {
		t.Fatal("duplicate core intent", source.prepared)
	}
	op, err := service.Lookup(ctx, core.Scope{WorkspaceID: "workspace", ActorUserID: "user"}, jobs[0].ID)
	if err != nil || op.State != core.Accepted {
		t.Fatalf("public receipt missing %+v %v", op, err)
	}
	source.denied = true
	if err = actions.HandleCardAction(ctx, callback); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatal("revoked source accepted", err)
	}
	source.denied = false
	changed := callback
	changed.Action.Inputs = map[string]string{"reason": "changed"}
	if err = actions.HandleCardAction(ctx, changed); !errors.Is(err, conversation.ErrIdempotencyConflict) {
		t.Fatal("same token changed intent", err)
	}
	// 新render revision失效旧token的新意图，但已受理操作仍能沿同键取得回执。
	if _, err = pool.Exec(ctx, `UPDATE channel_interaction_messages SET revision=2 WHERE id=$1`, delivery.ID); err != nil {
		t.Fatal(err)
	}
	stale := callback
	stale.Action.ActionToken = captured.Interaction.Actions[1].ActionToken
	stale.Action.Inputs = map[string]string{"reason": "obsolete"}
	if err = actions.HandleCardAction(ctx, stale); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatal("stale render token accepted", err)
	}
	if err = actions.HandleCardAction(ctx, callback); err != nil {
		t.Fatal("existing receipt could not replay", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE channel_interaction_messages SET revision=1 WHERE id=$1`, delivery.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE interaction_notification_deliveries SET lease_until=now()-interval '1 second' WHERE id=$1`, delivery.ID); err != nil {
		t.Fatal(err)
	}
	if err = messages.SaveReplyDelivery(ctx, captured, json.RawMessage(`{}`)); !errors.Is(err, core.ErrLeaseLost) {
		t.Fatal("expired worker updated card", err)
	}
}
