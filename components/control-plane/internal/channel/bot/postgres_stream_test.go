package botchannel

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

// TestPostgresStoreReplySnapshotsKeepDeliveryLeaseAndFinalState exercises one
// reply while a sender owns its delivery lease. A later delta and the terminal
// snapshot must be redelivered; the old sender may only acknowledge its own
// revision, never consume either newer snapshot.
func TestPostgresStoreReplySnapshotsKeepDeliveryLeaseAndFinalState(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("stream-event", "stream-chat", "stream-sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "job-worker", time.Now().UTC(), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob() = %#v, %v", job, err)
	}
	reply := Reply{ID: "stream-reply", Event: event, Text: "第一段", ReplyTo: event.MessageID, Threaded: true, Streaming: true}
	if err = store.PublishProgress(ctx, *job, reply); err != nil {
		t.Fatalf("PublishProgress(first delta) = %v", err)
	}
	first, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", time.Now().UTC(), time.Minute)
	if err != nil || first == nil || first.Revision != 1 || !first.Streaming || first.Text != "第一段" {
		t.Fatalf("ClaimReply(first delta) = %#v, %v", first, err)
	}

	reply.Text = "第一段\n第二段"
	if err = store.PublishProgress(ctx, *job, reply); err != nil {
		t.Fatalf("PublishProgress(second delta) = %v", err)
	}
	intent := json.RawMessage(`{"cardId":"card-1","messageId":"message-1","pending":{"sequence":0,"uuid":"op-1","kind":"create","text":"第一段"}}`)
	if err = store.SaveReplyDelivery(ctx, first.GatewayReply(), intent); err != nil {
		t.Fatalf("SaveReplyDelivery(intent) = %v", err)
	}
	delivery := json.RawMessage(`{"cardId":"card-1","messageId":"message-1","sequence":0}`)
	if err = store.SaveReplyDelivery(ctx, first.GatewayReply(), delivery); err != nil {
		t.Fatalf("SaveReplyDelivery(success) = %v", err)
	}
	if err = store.FinishReply(ctx, *first); err != nil {
		t.Fatalf("FinishReply(old revision) = %v", err)
	}
	second, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", time.Now().UTC(), time.Minute)
	if err != nil || second == nil || second.Revision != 2 || !second.Streaming || second.Text != reply.Text {
		t.Fatalf("ClaimReply(second delta) = %#v, %v", second, err)
	}
	assertJSONEqual(t, second.Delivery, delivery)

	final := reply
	final.Text = "最终回复"
	final.Streaming = false
	if err = store.FinishJob(ctx, *job, nil, nil, &final, nil); err != nil {
		t.Fatalf("FinishJob(final snapshot) = %v", err)
	}
	if err = store.FinishReply(ctx, *second); err != nil {
		t.Fatalf("FinishReply(second delta) = %v", err)
	}
	terminal, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", time.Now().UTC(), time.Minute)
	if err != nil || terminal == nil || terminal.Revision != 3 || terminal.Streaming || terminal.Text != final.Text {
		t.Fatalf("ClaimReply(final) = %#v, %v", terminal, err)
	}
	assertJSONEqual(t, terminal.Delivery, delivery)

	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin late snapshot transaction: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	late := final
	late.Streaming = true
	late.Text = "迟到的中间快照"
	if err = insertReply(ctx, tx, late, time.Now().UTC()); err != nil {
		t.Fatalf("insertReply(late streaming snapshot) = %v", err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatalf("commit late snapshot transaction: %v", err)
	}
	if err = store.FinishReply(ctx, *terminal); err != nil {
		t.Fatalf("FinishReply(final) = %v", err)
	}
	var storedText string
	var storedStreaming bool
	if err = store.pool.QueryRow(ctx, `SELECT text,streaming FROM lark_bot_replies WHERE id=$1`, terminal.ID).Scan(&storedText, &storedStreaming); err != nil {
		t.Fatalf("load terminal snapshot: %v", err)
	}
	if storedText != final.Text || storedStreaming {
		t.Fatalf("late streaming snapshot replaced terminal state: text=%q streaming=%v", storedText, storedStreaming)
	}
	if again, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", time.Now().UTC(), time.Minute); err != nil || again != nil {
		t.Fatalf("ClaimReply(after late streaming snapshot) = %#v, %v; want no redelivery", again, err)
	}
}

// TestPostgresStoreReplyDeliveryRejectsLostLease proves that a sender which
// lost its lease cannot overwrite card state after another worker may own the
// same external sequence.
func TestPostgresStoreReplyDeliveryRejectsLostLease(t *testing.T) {
	ctx, store := postgresTestStore(t)
	now := time.Now().UTC().Add(time.Second)
	event := testEvent("delivery-lease", "delivery-chat", "delivery-sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "job-worker", now, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob() = %#v, %v", job, err)
	}
	reply := Reply{ID: "delivery-reply", Event: event, Text: "reply", ReplyTo: event.MessageID, Threaded: true}
	if err = store.FinishJob(ctx, *job, nil, nil, &reply, nil); err != nil {
		t.Fatalf("FinishJob() = %v", err)
	}
	claimed, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", now.Add(time.Second), time.Minute)
	if err != nil || claimed == nil {
		t.Fatalf("ClaimReply() = %#v, %v", claimed, err)
	}
	if _, err = store.pool.Exec(ctx, `UPDATE lark_bot_replies SET lease_until=$2 WHERE id=$1`, claimed.ID, time.Now().UTC().Add(-time.Second)); err != nil {
		t.Fatalf("expire reply lease: %v", err)
	}
	err = store.SaveReplyDelivery(ctx, claimed.GatewayReply(), json.RawMessage(`{"providerCheckpoint":"late"}`))
	if !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("SaveReplyDelivery(lost lease) = %v, want ErrLeaseLost", err)
	}
}

// TestPostgresStoreReplyDeliveryKeepsOpaqueAndLegacyJSON 验证存储接受既有
// CardKit 形状与未来渠道形状的检查点，不解释任一载荷。恢复领取者读取同一回复
// 租约最后保存的 JSON 值。
func TestPostgresStoreReplyDeliveryKeepsOpaqueAndLegacyJSON(t *testing.T) {
	ctx, store := postgresTestStore(t)
	now := time.Now().UTC().Add(time.Second)
	event := testEvent("opaque-delivery", "opaque-chat", "opaque-sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "job-worker", now, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob() = %#v, %v", job, err)
	}
	reply := Reply{ID: "opaque-delivery-reply", Event: event, Text: "reply", ReplyTo: event.MessageID, Threaded: true}
	if err = store.FinishJob(ctx, *job, nil, nil, &reply, nil); err != nil {
		t.Fatalf("FinishJob() = %v", err)
	}
	claimed, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", now.Add(time.Second), time.Minute)
	if err != nil || claimed == nil {
		t.Fatalf("ClaimReply() = %#v, %v", claimed, err)
	}
	legacy := json.RawMessage(`{"cardId":"card-1","messageId":"message-1","sequence":3,"pending":{"kind":"update","uuid":"old","sequence":3}}`)
	if err = store.SaveReplyDelivery(ctx, claimed.GatewayReply(), legacy); err != nil {
		t.Fatalf("SaveReplyDelivery(legacy) = %v", err)
	}
	if err = store.FinishReply(ctx, *claimed); err != nil {
		t.Fatalf("FinishReply(legacy) = %v", err)
	}
	if _, err = store.pool.Exec(ctx, `UPDATE lark_bot_replies SET state='queued',available_at=$2 WHERE id=$1`, claimed.ID, now.Add(2*time.Second)); err != nil {
		t.Fatalf("requeue legacy reply: %v", err)
	}
	recovered, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", now.Add(3*time.Second), time.Minute)
	if err != nil || recovered == nil {
		t.Fatalf("ClaimReply(legacy recovery) = %#v, %v", recovered, err)
	}
	assertJSONEqual(t, recovered.Delivery, legacy)
	modern := json.RawMessage(`{"providerCheckpoint":{"operation":"replace","attempt":4},"extension":["future"]}`)
	if err = store.SaveReplyDelivery(ctx, recovered.GatewayReply(), modern); err != nil {
		t.Fatalf("SaveReplyDelivery(opaque) = %v", err)
	}
	if err = store.FinishReply(ctx, *recovered); err != nil {
		t.Fatalf("FinishReply(opaque) = %v", err)
	}
	if _, err = store.pool.Exec(ctx, `UPDATE lark_bot_replies SET state='queued',available_at=$2 WHERE id=$1`, recovered.ID, now.Add(4*time.Second)); err != nil {
		t.Fatalf("requeue reply: %v", err)
	}
	next, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", now.Add(5*time.Second), time.Minute)
	if err != nil || next == nil {
		t.Fatalf("ClaimReply(recovered) = %#v, %v", next, err)
	}
	assertJSONEqual(t, next.Delivery, modern)
	if err = store.SaveReplyDelivery(ctx, next.GatewayReply(), json.RawMessage(`{`)); !errors.Is(err, ErrConflict) {
		t.Fatalf("SaveReplyDelivery(invalid JSON) = %v, want ErrConflict", err)
	}
}

func assertJSONEqual(t *testing.T, got, want json.RawMessage) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("decode stored JSON %q: %v", got, err)
	}
	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatalf("decode expected JSON %q: %v", want, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("delivery JSON = %s, want %s", got, want)
	}
}

func TestPostgresStoreTerminalReplyRejectsDifferentFinalSnapshot(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("terminal-conflict", "terminal-chat", "terminal-sender")
	final := Reply{ID: "terminal-conflict-reply", Event: event, Text: "final", ReplyTo: event.MessageID, Threaded: true}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin terminal insert: %v", err)
	}
	if err = insertReply(ctx, tx, final, time.Now().UTC()); err != nil {
		t.Fatalf("insertReply(first final) = %v", err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatalf("commit first final: %v", err)
	}
	tx, err = store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin conflicting terminal insert: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	conflicting := final
	conflicting.Text = "other final"
	if err = insertReply(ctx, tx, conflicting, time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("insertReply(different final) = %v, want ErrConflict", err)
	}
}

func TestPostgresStoreDeltaRevisionKeepsBackoffButFinalWakesDelivery(t *testing.T) {
	ctx, store := postgresTestStore(t)
	// Postgres 只保存到微秒；下面按相等比较读回的时间，所以基准时间先截到微秒。
	now := time.Now().UTC().Truncate(time.Microsecond).Add(time.Second)
	event := testEvent("retry-budget", "retry-chat", "retry-sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "job-worker", now, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob() = %#v, %v", job, err)
	}
	reply := Reply{ID: "retry-budget-reply", Event: event, Text: "delta-1", ReplyTo: event.MessageID, Threaded: true, Streaming: true}
	if err = store.PublishProgress(ctx, *job, reply); err != nil {
		t.Fatalf("PublishProgress(first) = %v", err)
	}
	first, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", now.Add(time.Second), time.Minute)
	if err != nil || first == nil {
		t.Fatalf("ClaimReply(first) = %#v, %v", first, err)
	}
	firstRetry := now.Add(10 * time.Minute)
	if err = store.RetryReply(ctx, *first, firstRetry, "temporary"); err != nil {
		t.Fatalf("RetryReply(first) = %v", err)
	}
	second, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "reply-worker", firstRetry.Add(time.Second), time.Minute)
	if err != nil || second == nil || second.Attempts != 2 {
		t.Fatalf("ClaimReply(second) = %#v, %v", second, err)
	}
	reply.Text = "delta-2"
	if err = store.PublishProgress(ctx, *job, reply); err != nil {
		t.Fatalf("PublishProgress(second delta) = %v", err)
	}
	secondRetry := now.Add(20 * time.Minute)
	if err = store.RetryReply(ctx, *second, secondRetry, "temporary"); err != nil {
		t.Fatalf("RetryReply(second delta) = %v", err)
	}
	var attempts int
	var availableAt time.Time
	if err = store.pool.QueryRow(ctx, `SELECT attempts,available_at FROM lark_bot_replies WHERE id=$1`, reply.ID).Scan(&attempts, &availableAt); err != nil {
		t.Fatalf("load queued delta: %v", err)
	}
	if attempts != 2 || !availableAt.Equal(secondRetry) {
		t.Fatalf("queued delta reset retry budget: attempts=%d availableAt=%s", attempts, availableAt)
	}
	final := reply
	final.Text = "final"
	final.Streaming = false
	if err = store.PublishProgress(ctx, *job, final); err != nil {
		t.Fatalf("PublishProgress(final) = %v", err)
	}
	if err = store.pool.QueryRow(ctx, `SELECT attempts,available_at FROM lark_bot_replies WHERE id=$1`, reply.ID).Scan(&attempts, &availableAt); err != nil {
		t.Fatalf("load queued final: %v", err)
	}
	if attempts != 0 || availableAt.After(time.Now().UTC().Add(time.Second)) {
		t.Fatalf("queued final did not wake independent retry: attempts=%d availableAt=%s", attempts, availableAt)
	}
}
