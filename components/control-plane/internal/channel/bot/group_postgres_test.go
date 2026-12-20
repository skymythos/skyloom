package botchannel

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

type groupTestBackend struct {
	*engineBackend
	workspaces map[string]string
	revoked    map[string]bool
}

func (b *groupTestBackend) Resolve(_ context.Context, event Event) (Actor, error) {
	return Actor{UserID: event.SenderID}, nil
}
func (b *groupTestBackend) CanDeliver(_ context.Context, actor Actor, session Session) error {
	if b.revoked[actor.UserID] || session.UserID != actor.UserID || session.WorkspaceID != "" && session.WorkspaceID != b.workspaces[actor.UserID] {
		return ErrUnauthorized
	}
	return nil
}

type groupTestSender struct{ replies []Reply }

func (s *groupTestSender) SendBotReply(_ context.Context, reply Reply) error {
	s.replies = append(s.replies, reply)
	return nil
}

func TestPostgresGroupDifferentWorkspacesStayIsolatedAcrossWorkers(t *testing.T) {
	for _, threaded := range []bool{false, true} {
		name := "thread-off"
		if threaded {
			name = "thread-on"
		}
		t.Run(name, func(t *testing.T) {
			ctx, store := postgresTestStore(t)
			if err := setTestPolicy(ctx, store, Policy{Provider: "lark", TenantID: "tenant-1", Threaded: threaded, Revision: 1}); err != nil {
				t.Fatal(err)
			}
			backend := &groupTestBackend{engineBackend: &engineBackend{}, workspaces: map[string]string{"alice": "workspace-a", "bob": "workspace-b"}, revoked: map[string]bool{}}
			backend.processFn = func(_ context.Context, actor Actor, session Session, input Input) (Result, error) {
				if !session.Group || session.UserID != actor.UserID {
					t.Fatalf("invalid speaker session: %#v %#v", actor, session)
				}
				for _, prior := range session.History {
					if !strings.HasPrefix(prior.Text, actor.UserID+":") {
						t.Fatalf("other member history leaked: %#v", session)
					}
				}
				if session.WorkspaceID != "" && session.WorkspaceID != backend.workspaces[actor.UserID] {
					t.Fatalf("other member workspace inherited: %#v", session)
				}
				session.WorkspaceID = backend.workspaces[actor.UserID]
				session.History = append(session.History, Message{Role: "user", Text: input.Text})
				session.Group = false // 后端返回值不能改写真实渠道边界。
				return Result{Session: session, Text: input.Text + " result"}, nil
			}
			sender := &groupTestSender{}
			engine, err := NewEngine(store, backend, sender, "lark", "tenant-1", "first-worker", "")
			if err != nil {
				t.Fatal(err)
			}
			first := testEvent("alice-1", "same-group", "alice")
			first.Group, first.Text = true, "alice:1"
			for i, event := range []Event{first, testEvent("bob-1", first.ChatID, "bob"), testEvent("alice-2", first.ChatID, "alice")} {
				if i > 0 {
					event.Group, event.ThreadID, event.Text = true, first.MessageID, fmt.Sprintf("%s:%d", event.SenderID, i+1)
				}
				if err := store.Enqueue(ctx, event); err != nil {
					t.Fatal(err)
				}
				if err := store.Enqueue(ctx, event); err != nil {
					t.Fatal(err)
				}
				if worked, err := engine.StepJob(ctx); !worked || err != nil {
					t.Fatalf("StepJob=%v %v", worked, err)
				}
			}
			if backend.processCalls != 3 {
				t.Fatalf("event replay reprocessed: %d", backend.processCalls)
			}
			for user, count := range map[string]int{"alice": 2, "bob": 1} {
				loaded, err := store.LoadSession(ctx, Session{Provider: "lark", TenantID: "tenant-1", ChatID: first.ChatID, ScopeID: first.MessageID, UserID: user})
				if err != nil || !loaded.Group || loaded.WorkspaceID != backend.workspaces[user] || len(loaded.History) != count {
					t.Fatalf("%s durable session=%#v err=%v", user, loaded, err)
				}
			}
			// 重建 Worker 后仍从 PG 读取 Bob 自己的状态，Alice 撤权不影响 Bob。
			backend.revoked["alice"] = true
			engine, err = NewEngine(store, backend, sender, "lark", "tenant-1", "restart-worker", "")
			if err != nil {
				t.Fatal(err)
			}
			next := testEvent("bob-2", first.ChatID, "bob")
			next.Group, next.ThreadID, next.Text = true, first.MessageID, "bob:2"
			if err := store.Enqueue(ctx, next); err != nil {
				t.Fatal(err)
			}
			if _, err := engine.StepJob(ctx); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 12; i++ {
				worked, err := engine.StepReply(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !worked {
					break
				}
			}
			if len(sender.replies) == 0 {
				t.Fatal("Bob received no replies after another member was revoked")
			}
			for _, reply := range sender.replies {
				if reply.Event.SenderID != "bob" || reply.Session == nil || reply.Session.UserID != "bob" || reply.Event.ChatID != first.ChatID || reply.ReplyTo != first.MessageID || reply.Threaded != threaded {
					t.Fatalf("revoked delivery or changed route: %#v", reply)
				}
			}
		})
	}
}

func TestPostgresExplicitGroupTopicRegistersContinuationRoute(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("existing-topic-mention", "new-group", "alice")
	event.Group, event.ThreadID = true, "existing-topic"
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	route, err := store.LookupRoute(ctx, event.Provider, event.TenantID, event.ChatID, event.ThreadID)
	if err != nil || !route.Threaded || route.RootID != event.ThreadID {
		t.Fatalf("explicit mention did not register topic: %#v %v", route, err)
	}
}
