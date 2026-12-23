package botchannel

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestPostgresStoreReplyIdentityAndFinalSession(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("reply-identity-event", "reply-identity-chat", "reply-identity-user")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "job-worker", time.Now().UTC(), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob() = %#v, %v", job, err)
	}
	initialSession := &Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: event.MessageID, UserID: event.SenderID, Mode: "chat", ConversationID: "initial"}
	reply := Reply{ID: "reply-identity", Event: event, Session: initialSession, PlainText: true, Text: "partial", ReplyTo: event.MessageID, Threaded: true, Streaming: true}
	if err := store.PublishProgress(ctx, *job, reply); err != nil {
		t.Fatalf("PublishProgress() = %v", err)
	}
	claimed, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", time.Now().UTC(), time.Minute)
	if err != nil || claimed == nil || !claimed.PlainText || claimed.ExternalMessageID != "" {
		t.Fatalf("ClaimReply(initial) = %#v, %v", claimed, err)
	}

	checkpoint := json.RawMessage(`{"opaque":{"provider":"lark","sequence":1}}`)
	deliveryReply := claimed.GatewayReply()
	deliveryReply.ExternalMessageID = "external-message-1"
	if err := store.SaveReplyDelivery(ctx, deliveryReply, checkpoint); err != nil {
		t.Fatalf("SaveReplyDelivery(first locator) = %v", err)
	}
	deliveryReply.ExternalMessageID = "external-message-2"
	if err := store.SaveReplyDelivery(ctx, deliveryReply, json.RawMessage(`{"changed":true}`)); !errors.Is(err, ErrConflict) {
		t.Fatalf("SaveReplyDelivery(changed locator) = %v, want ErrConflict", err)
	}
	deliveryReply.ExternalMessageID = ""
	if err := store.SaveReplyDelivery(ctx, deliveryReply, checkpoint); err != nil {
		t.Fatalf("SaveReplyDelivery(empty locator) = %v", err)
	}

	found, err := store.FindReply(ctx, reply.ID)
	if err != nil {
		t.Fatalf("FindReply(initial) = %v", err)
	}
	if found.ExternalMessageID != "external-message-1" || found.ID != reply.ID || found.Text != reply.Text || !found.Streaming || found.Revision != 1 || !found.Threaded || found.ReplyTo != reply.ReplyTo || found.LeaseToken != claimed.LeaseToken || !reflect.DeepEqual(found.Event, event) || !reflect.DeepEqual(found.Session, initialSession) {
		t.Fatalf("FindReply(initial) = %#v", found)
	}
	assertJSONEqual(t, found.Delivery, checkpoint)
	if _, err := store.FindReply(ctx, "missing-reply"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindReply(missing) = %v, want ErrNotFound", err)
	}

	final := reply
	final.Text = "final answer"
	final.Streaming = false
	final.Event.Text = "final event text"
	final.Session = &Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: event.MessageID, UserID: event.SenderID, Mode: "chat", ConversationID: "answer-conversation", History: []Message{{Role: "assistant", Text: final.Text}}}
	if err := store.FinishJob(ctx, *job, nil, nil, &final, nil); err != nil {
		t.Fatalf("FinishJob(final) = %v", err)
	}
	stored, err := store.FindReply(ctx, reply.ID)
	if err != nil {
		t.Fatalf("FindReply(final) = %v", err)
	}
	if stored.Text != final.Text || stored.Streaming || stored.Revision != 2 || stored.Event.Text != final.Event.Text || !reflect.DeepEqual(stored.Session, final.Session) || stored.ExternalMessageID != "external-message-1" {
		t.Fatalf("FindReply(final) = %#v", stored)
	}
	assertJSONEqual(t, stored.Delivery, checkpoint)

	if err := store.FinishReply(ctx, *claimed); err != nil {
		t.Fatalf("FinishReply(old revision) = %v", err)
	}
	reclaimed, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "new-worker", time.Now().UTC(), time.Minute)
	if err != nil || reclaimed == nil || reclaimed.ExternalMessageID != "external-message-1" || reclaimed.Revision != 2 {
		t.Fatalf("ClaimReply(final) = %#v, %v", reclaimed, err)
	}
	stale := claimed.GatewayReply()
	stale.ExternalMessageID = "external-message-stale"
	if err := store.SaveReplyDelivery(ctx, stale, checkpoint); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("SaveReplyDelivery(stale lease) = %v, want ErrLeaseLost", err)
	}

	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin late snapshot: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	late := reply
	late.Text = "late partial"
	if err := insertReply(ctx, tx, late, time.Now().UTC()); err != nil {
		t.Fatalf("insertReply(late streaming) = %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit late snapshot: %v", err)
	}
	unchanged, err := store.FindReply(ctx, reply.ID)
	if err != nil || unchanged.Text != final.Text || unchanged.Streaming || unchanged.Revision != 2 || !reflect.DeepEqual(unchanged.Session, final.Session) || unchanged.ExternalMessageID != "external-message-1" {
		t.Fatalf("FindReply(after late snapshot) = %#v, %v", unchanged, err)
	}
}
