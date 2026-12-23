package botchannel

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresStoreEventIdempotencyLeaseAndSessionCAS(t *testing.T) {
	ctx, store := postgresTestStore(t)
	now := time.Now().UTC().Add(time.Second)
	event := testEvent("event-1", "chat-1", "sender-1")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue() = %v", err)
	}
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue() replay = %v", err)
	}
	conflict := event
	conflict.Text = "different"
	if err := store.Enqueue(ctx, conflict); !errors.Is(err, ErrConflict) {
		t.Fatalf("Enqueue() payload conflict = %v, want ErrConflict", err)
	}

	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker-a", time.Now().UTC(), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob() = %#v, %v", job, err)
	}
	session := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: event.MessageID, UserID: event.SenderID}
	reply := Reply{ID: "reply-1", Event: event, Session: &session, Text: "ok", ReplyTo: event.MessageID, Threaded: true}
	if err = store.FinishJob(ctx, *job, &session, nil, &reply, nil); err != nil {
		t.Fatalf("FinishJob() = %v", err)
	}
	if err = store.RetryJob(ctx, *job, now.Add(time.Minute), "late worker"); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("RetryJob() stale lease = %v, want ErrLeaseLost", err)
	}
	loaded, err := store.LoadSession(ctx, session)
	if err != nil || loaded.Revision != 1 {
		t.Fatalf("LoadSession() = %#v, %v; want revision 1", loaded, err)
	}

	event2 := testEvent("event-2", event.ChatID, event.SenderID)
	if err = store.Enqueue(ctx, event2); err != nil {
		t.Fatalf("Enqueue(second) = %v", err)
	}
	job2, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker-b", time.Now().UTC(), time.Minute)
	if err != nil || job2 == nil {
		t.Fatalf("ClaimJob(second) = %#v, %v", job2, err)
	}
	if err = store.FinishJob(ctx, *job2, &session, nil, nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("FinishJob() stale session revision = %v, want ErrConflict", err)
	}
}

func TestPostgresStoreEnqueueFreezesRouteBeforePolicyChanges(t *testing.T) {
	ctx, store := postgresTestStore(t)
	if err := setTestPolicy(ctx, store, Policy{Provider: "lark", TenantID: "tenant-1", Threaded: true, Revision: 1}); err != nil {
		t.Fatalf("set initial policy: %v", err)
	}
	event := testEvent("route-freeze", "chat-route", "sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue(initial) = %v", err)
	}
	if err := setTestPolicy(ctx, store, Policy{Provider: "lark", TenantID: "tenant-1", Threaded: false, Revision: 2}); err != nil {
		t.Fatalf("change policy: %v", err)
	}
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatalf("Enqueue(replay after policy change) = %v", err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", time.Now().UTC().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob() = %#v, %v", job, err)
	}
	if job.ReplyTo != event.MessageID || !job.Threaded {
		t.Fatalf("job route changed after replay: replyTo=%q threaded=%v", job.ReplyTo, job.Threaded)
	}
}

func TestPostgresStorePollYieldsToCommandsAndRoutesFreeze(t *testing.T) {
	ctx, store := postgresTestStore(t)
	now := time.Now().UTC().Add(time.Second)
	first := testEvent("event-first", "chat-1", "sender-1")
	if err := store.Enqueue(ctx, first); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, first.Provider, first.TenantID, "worker-a", now, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob(first) = %#v, %v", job, err)
	}
	followup := Job{ID: "poll-1", Event: first, Execution: &Execution{Kind: "run", ID: "run-1", StartedAt: now}, ReplyTo: first.MessageID, Threaded: true}
	if err = store.FinishJob(ctx, *job, nil, nil, nil, &followup); err != nil {
		t.Fatalf("FinishJob(poll) = %v", err)
	}
	second := testEvent("event-second", first.ChatID, first.SenderID)
	if err = store.Enqueue(ctx, second); err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimJob(ctx, first.Provider, first.TenantID, "worker-b", now.Add(time.Second), time.Minute)
	if err != nil || claimed == nil || claimed.ID != second.EventID {
		t.Fatalf("ClaimJob(command after poll) = %#v, %v; want %s", claimed, err, second.EventID)
	}

	routeEvent := testEvent("event-threaded-route", "chat-threaded", "sender-1")
	threaded, err := store.ResolveRoute(ctx, routeEvent, Policy{Provider: routeEvent.Provider, TenantID: routeEvent.TenantID, Threaded: true, Revision: 1})
	if err != nil || !threaded.Threaded || threaded.RootID != routeEvent.MessageID {
		t.Fatalf("ResolveRoute(threaded) = %#v, %v", threaded, err)
	}
	off := testEvent("event-off", "chat-off", "sender-1")
	primary, err := store.ResolveRoute(ctx, off, Policy{Provider: off.Provider, TenantID: off.TenantID, Threaded: false, Revision: 2})
	if err != nil || primary.Threaded || primary.RootID != off.MessageID {
		t.Fatalf("ResolveRoute(primary) = %#v, %v", primary, err)
	}
	later := testEvent("event-later", off.ChatID, off.SenderID)
	primaryAgain, err := store.ResolveRoute(ctx, later, Policy{Provider: off.Provider, TenantID: off.TenantID, Threaded: false, Revision: 2})
	if err != nil || primaryAgain.RootID != primary.RootID {
		t.Fatalf("ResolveRoute(existing primary) = %#v, %v; want root %s", primaryAgain, err, primary.RootID)
	}
}

func TestPostgresStoreDifferentChatsAndPollRetryRemainClaimable(t *testing.T) {
	ctx, store := postgresTestStore(t)
	now := time.Now().UTC().Add(time.Second)
	first := testEvent("event-a", "chat-a", "sender")
	second := testEvent("event-b", "chat-b", "sender")
	for _, event := range []Event{first, second} {
		if err := store.Enqueue(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	claimedA, err := store.ClaimJob(ctx, first.Provider, first.TenantID, "worker-a", time.Now().UTC(), time.Minute)
	if err != nil || claimedA == nil {
		t.Fatalf("ClaimJob(first chat) = %#v, %v", claimedA, err)
	}
	claimedB, err := store.ClaimJob(ctx, first.Provider, first.TenantID, "worker-b", time.Now().UTC(), time.Minute)
	if err != nil || claimedB == nil || claimedB.Event.ChatID != second.ChatID {
		t.Fatalf("ClaimJob(other chat while first is leased) = %#v, %v", claimedB, err)
	}
	if err = store.FinishJob(ctx, *claimedB, nil, nil, nil, nil); err != nil {
		t.Fatalf("FinishJob(other chat) = %v", err)
	}

	poll := Job{ID: "poll-retry", Event: first, Execution: &Execution{Kind: "run", ID: "run-1", StartedAt: now}}
	if err = store.FinishJob(ctx, *claimedA, nil, nil, nil, &poll); err != nil {
		t.Fatalf("FinishJob(create poll) = %v", err)
	}
	for attempt := 0; attempt < maxAttempts+1; attempt++ {
		claimed, claimErr := store.ClaimJob(ctx, first.Provider, first.TenantID, "poll-worker", now.Add(time.Duration(attempt+1)*time.Minute), time.Minute)
		if claimErr != nil || claimed == nil || claimed.ID != poll.ID {
			t.Fatalf("ClaimJob(poll attempt %d) = %#v, %v", attempt, claimed, claimErr)
		}
		if retryErr := store.RetryJob(ctx, *claimed, now.Add(time.Duration(attempt+2)*time.Minute), "not done"); retryErr != nil {
			t.Fatalf("RetryJob(poll attempt %d) = %v", attempt, retryErr)
		}
	}
	defaultPolicy, err := store.LoadPolicy(ctx, first.Provider, first.TenantID)
	if err != nil || defaultPolicy.Threaded || defaultPolicy.Revision != 0 {
		t.Fatalf("LoadPolicy(missing) = %#v, %v", defaultPolicy, err)
	}
}

func postgresTestStore(t *testing.T) (context.Context, *PostgresStore) {
	t.Helper()
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	t.Cleanup(pool.Close)
	store := NewPostgresStore(pool)
	if err = store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() = %v", err)
	}
	return ctx, store
}

func setTestPolicy(ctx context.Context, store *PostgresStore, policy Policy) error {
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	_, err = store.pool.Exec(ctx, `INSERT INTO lark_bot_policies(provider,tenant_id,revision,body,updated_at)
VALUES($1,$2,$3,$4,clock_timestamp()) ON CONFLICT(provider,tenant_id) DO UPDATE SET revision=EXCLUDED.revision,body=EXCLUDED.body,updated_at=EXCLUDED.updated_at`, policy.Provider, policy.TenantID, policy.Revision, raw)
	return err
}
