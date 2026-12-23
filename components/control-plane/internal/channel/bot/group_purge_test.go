package botchannel

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func botPurgeFixture(event Event) GroupPurge {
	return GroupPurge{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, NamespaceID: "namespace-a", InstallationID: "installation-a"}
}

func seedBotPurgeChat(t *testing.T, store *PostgresStore, event Event) (Job, Session, Reply) {
	t.Helper()
	if err := store.Enqueue(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(t.Context(), event.Provider, event.TenantID, "worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("claim=%+v err=%v", job, err)
	}
	session := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: event.MessageID, UserID: event.SenderID, History: []Message{{Role: "user", Text: "private session body"}}}
	reply := Reply{ID: event.EventID + "-reply", Event: event, Session: &session, Text: "private reply body", ReplyTo: event.MessageID}
	if err = store.FinishJob(t.Context(), *job, &session, nil, &reply, nil); err != nil {
		t.Fatal(err)
	}
	return *job, session, reply
}

func botChatRows(t *testing.T, s *PostgresStore, p GroupPurge) int {
	t.Helper()
	var count int
	err := s.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM lark_bot_jobs WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3)+
 (SELECT count(*) FROM lark_bot_sessions WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3)+
 (SELECT count(*) FROM lark_bot_routes WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3)+
 (SELECT count(*) FROM lark_bot_replies WHERE provider=$1 AND tenant_id=$2 AND event->>'chatId'=$3)`, p.Provider, p.TenantID, p.ChatID).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func TestBotGroupPurgeDeletesExactChatAndRecoversPendingReceipt(t *testing.T) {
	_, s := postgresTestStore(t)
	target := testEvent("target-event", "group-a", "alice")
	target.Group = true
	seedBotPurgeChat(t, s, target)
	other := testEvent("other-event", "group-a-extra", "alice")
	seedBotPurgeChat(t, s, other)
	direct := testEvent("direct-event", "direct-chat", "alice")
	seedBotPurgeChat(t, s, direct)
	tenant := testEvent("tenant-event", "group-a", "alice")
	tenant.TenantID = "another-tenant"
	seedBotPurgeChat(t, s, tenant)
	provider := testEvent("provider-event", "group-a", "alice")
	provider.Provider = "another-provider"
	seedBotPurgeChat(t, s, provider)
	p := botPurgeFixture(target)
	for range 2 {
		if err := s.Dissolve(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	if count := botChatRows(t, s, p); count != 0 {
		t.Fatal("raw group data retained", count)
	}
	for _, event := range []Event{other, direct, tenant, provider} {
		if count := botChatRows(t, s, botPurgeFixture(event)); count == 0 {
			t.Fatal("unrelated chat deleted", event.ChatID, event.TenantID, event.Provider)
		}
	}
	var payload []byte
	if err := s.pool.QueryRow(t.Context(), `SELECT payload FROM lark_bot_events WHERE event_id=$1`, target.EventID).Scan(&payload); err != nil || string(payload) != "{}" {
		t.Fatalf("receipt retained body %s err=%v", payload, err)
	}
	recovered := NewPostgresStore(s.pool)
	pending, err := recovered.PendingGroupPurges(t.Context(), 100)
	if err != nil || len(pending) != 1 || pending[0] != p {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	p.GroupChatID = "confirmed-domain-group"
	if err = recovered.CompleteGroupPurge(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	pending, err = recovered.PendingGroupPurges(t.Context(), 100)
	if err != nil || len(pending) != 0 {
		t.Fatal(pending, err)
	}
	target.EventID = "late-event"
	if err = recovered.Enqueue(t.Context(), target); !IsGroupDissolved(err) {
		t.Fatalf("completed purge lost fence: %v", err)
	}
}

func TestBotGroupPurgeRejectsStaleWorkerWrites(t *testing.T) {
	_, s := postgresTestStore(t)
	event := testEvent("event", "group-a", "alice")
	event.Group = true
	job, session, reply := seedBotPurgeChat(t, s, event)
	p := botPurgeFixture(event)
	if err := s.Dissolve(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishJob(t.Context(), job, &session, nil, &reply, nil); !IsGroupDissolved(err) {
		t.Fatal("stale FinishJob", err)
	}
	if err := s.PublishProgress(t.Context(), job, reply); !IsGroupDissolved(err) {
		t.Fatal("stale PublishProgress", err)
	}
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	session.Revision = 0
	if err = saveSession(t.Context(), tx, session); !IsGroupDissolved(err) {
		t.Fatal("stale SaveSession", err)
	}
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	operation := Job{ID: "late-operation", Event: event, Snapshot: &session, Execution: &Execution{Operation: true}}
	if err = s.EnqueueOperation(t.Context(), operation); !IsGroupDissolved(err) {
		t.Fatal("stale operation", err)
	}
	if err = s.DeleteGroupChat(t.Context(), p.Provider, p.TenantID, p.ChatID); err != nil {
		t.Fatal(err)
	}
	if count := botChatRows(t, s, p); count != 0 {
		t.Fatal("stale worker recreated group content", count)
	}
}

func TestBotGroupPurgeValidationAndDatabaseErrorIdentity(t *testing.T) {
	if validGroupPurge(GroupPurge{Provider: "lark", TenantID: "tenant", ChatID: "chat"}) {
		t.Fatal("purge lost namespace or installation")
	}
	if !IsGroupDissolved(ErrGroupDissolved) {
		t.Fatal("sentinel unrecognized")
	}
	database := &pgconn.PgError{Code: "55000", ConstraintName: "lark_bot_chat_dissolved"}
	if !IsGroupDissolved(errors.Join(errors.New("context"), database)) {
		t.Fatal("wrapped trigger error unrecognized")
	}
	database.ConstraintName = "other"
	if IsGroupDissolved(database) || IsGroupDissolved(nil) {
		t.Fatal("unrelated error treated as dissolved")
	}
	s := &PostgresStore{}
	if err := s.Dissolve(context.Background(), GroupPurge{}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}
