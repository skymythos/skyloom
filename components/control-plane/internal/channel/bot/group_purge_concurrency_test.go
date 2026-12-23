package botchannel

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestBotDissolutionWaitsForWriterAndRejectsNewWriterAfterCommit(t *testing.T) {
	_, s := postgresTestStore(t)
	event := testEvent("event", "group-a", "alice")
	event.Group = true
	_, session, _ := seedBotPurgeChat(t, s, event)
	p := botPurgeFixture(event)
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if err = lockBotChatWrite(t.Context(), tx, p.Provider, p.TenantID, p.ChatID); err != nil {
		t.Fatal(err)
	}
	session.Revision = 1
	session.History = append(session.History, Message{Role: "assistant", Text: "in-flight content"})
	if err = saveSession(t.Context(), tx, session); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	err = s.Dissolve(ctx, p)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Dissolve did not wait for writer: %v", err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = s.Dissolve(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if count := botChatRows(t, s, p); count != 0 {
		t.Fatal("writer body retained after dissolve", count)
	}
	session.Revision = 0
	tx, err = s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if err = saveSession(t.Context(), tx, session); !IsGroupDissolved(err) {
		t.Fatalf("old writer resurrected session: %v", err)
	}
}

func TestBotDissolutionFenceSerializesLateEnqueue(t *testing.T) {
	_, s := postgresTestStore(t)
	event := testEvent("event", "group-a", "alice")
	event.Group = true
	seedBotPurgeChat(t, s, event)
	p := botPurgeFixture(event)
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if err = markGroupPurge(t.Context(), tx, p); err != nil {
		t.Fatal(err)
	}
	if err = purgeBotChat(t.Context(), tx, p.Provider, p.TenantID, p.ChatID); err != nil {
		t.Fatal(err)
	}
	event.EventID = "late-event"
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	err = s.Enqueue(ctx, event)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("late enqueue bypassed dissolve transaction: %v", err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = s.Enqueue(t.Context(), event); !IsGroupDissolved(err) {
		t.Fatalf("late enqueue after commit: %v", err)
	}
	if count := botChatRows(t, s, p); count != 0 {
		t.Fatal("late enqueue resurrected content", count)
	}
}

func TestBotDatabaseFenceRejectsDirectContentWrites(t *testing.T) {
	_, s := postgresTestStore(t)
	event := testEvent("event", "group-a", "alice")
	event.Group = true
	p := botPurgeFixture(event)
	if err := s.Dissolve(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	writes := []string{
		`INSERT INTO lark_bot_events(event_id,payload,payload_digest) VALUES('late-event',$1,'digest')`,
		`INSERT INTO lark_bot_jobs(id,provider,tenant_id,chat_id,sender_id,event,state,available_at,created_at,updated_at) VALUES('late-job','lark','tenant-1','group-a','alice',$1,'queued',now(),now(),now())`,
		`INSERT INTO lark_bot_sessions(provider,tenant_id,chat_id,scope_id,user_id,revision,body,updated_at) VALUES('lark','tenant-1','group-a','scope','alice',1,$1,now())`,
		`INSERT INTO lark_bot_replies(id,provider,tenant_id,event,text,state,available_at,created_at,updated_at) VALUES('late-reply','lark','tenant-1',$1,'private','queued',now(),now(),now())`,
		`INSERT INTO lark_bot_routes(provider,tenant_id,chat_id,root_id,policy_revision,threaded,created_at,updated_at) SELECT 'lark','tenant-1','group-a','root',0,false,now(),now() WHERE $1::jsonb IS NOT NULL`,
	}
	for _, sql := range writes {
		if _, err = s.pool.Exec(t.Context(), sql, raw); !IsGroupDissolved(err) {
			t.Fatalf("content write bypassed database fence: %v", err)
		}
	}
	if count := botChatRows(t, s, p); count != 0 {
		t.Fatal("direct write resurrected content", count)
	}
}
