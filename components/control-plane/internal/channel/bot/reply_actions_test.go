package botchannel

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type answerActionStore struct {
	*engineStore
	original Reply
	enqueued []Event
	findErr  error
}

func (s *answerActionStore) FindReply(_ context.Context, id string) (Reply, error) {
	if s.findErr != nil {
		return Reply{}, s.findErr
	}
	if id != s.original.ID {
		return Reply{}, ErrNotFound
	}
	return s.original, nil
}
func (s *answerActionStore) Enqueue(_ context.Context, event Event) error {
	for _, existing := range s.enqueued {
		if existing.EventID == event.EventID {
			if !reflect.DeepEqual(existing, event) {
				return ErrConflict
			}
			return nil
		}
	}
	s.enqueued = append(s.enqueued, event)
	return nil
}
func answerActionFixture(t *testing.T) (*answerActionStore, *engineBackend, imgateway.CardActionHandler, imgateway.CardActionEvent) {
	t.Helper()
	base, backend, _ := newEngineFakes()
	session := Session{Provider: "lark", TenantID: "tenant", ChatID: "chat", ScopeID: "root", UserID: "user", Mode: "assistant", Revision: 4, History: []Message{{Role: "user", Text: "先前问题"}, {Role: "assistant", Text: "先前回答"}, {Role: "user", Text: "原问题"}, {Role: "assistant", Text: "原回答"}}}
	original := Reply{ID: "original", Event: Event{Provider: "lark", TenantID: "tenant", ChatID: "chat", SenderID: "sender", MessageID: "question", EventID: "incoming", Text: "原问题"}, Session: &session, Text: "原回答", ReplyTo: "root", Threaded: true, ExternalMessageID: "card-message"}
	base.session = session
	base.session.Revision++
	base.loadSessionErr = nil
	store := &answerActionStore{engineStore: base, original: original}
	handler, err := NewReplyActions(store, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	event := imgateway.CardActionEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalMessageID: "card-message", SenderExternalID: "sender", EventID: "click", Action: imgateway.CardAction{Action: "reply_regenerate", ReplyID: "original"}}
	return store, backend, handler, event
}
func TestReplyActionEnqueuesOnceAndRegeneratesOriginalQuestion(t *testing.T) {
	store, backend, handler, event := answerActionFixture(t)
	for _, id := range []string{"first", "redelivery", "double-click"} {
		event.EventID = id
		if err := handler.HandleCardAction(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	if len(store.enqueued) != 1 || backend.processCalls != 0 {
		t.Fatalf("enqueue=%d process=%d", len(store.enqueued), backend.processCalls)
	}
	accepted := store.enqueued[0]
	if accepted.ThreadID != "root" || accepted.Text != "原问题" {
		t.Fatalf("lost frozen question/route: %#v", accepted)
	}
	backend.processFn = func(ctx context.Context, _ Actor, session Session, input Input) (Result, error) {
		if input.Command != "" || input.Text != "原问题" || len(session.History) != 2 || session.Revision != 5 {
			t.Fatalf("regenerate input=%#v session=%#v", input, session)
		}
		if input.Progress == nil {
			t.Fatal("missing actual progress callback")
		}
		if err := input.Progress(ctx, "新的"); err != nil {
			return Result{}, err
		}
		session.History = append(session.History, Message{Role: "user", Text: input.Text}, Message{Role: "assistant", Text: "新的回答"})
		return Result{Session: session, Text: "新的回答"}, nil
	}
	engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: accepted.EventID, Event: accepted, ReplyTo: "wrong", Threaded: false}
	if _, err = engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := store.finished[0]
	if got.reply.ID == store.original.ID || got.reply.ReplyTo != "root" || !got.reply.Threaded || got.reply.Text != "新的回答" || !got.reply.GatewayReply().AnswerActions {
		t.Fatalf("final=%#v", got.reply)
	}
	if len(store.progress) < 2 || len(store.original.Session.History) != 4 || store.original.Text != "原回答" {
		t.Fatal("progress missing or original answer mutated")
	}
}

func TestGroupAnswerActionsRemainOwnedByOriginalSpeaker(t *testing.T) {
	for _, test := range []struct {
		name           string
		other, revoked bool
	}{{name: "owner"}, {name: "other member", other: true}, {name: "revoked", revoked: true}} {
		t.Run(test.name, func(t *testing.T) {
			store, backend, handler, event := answerActionFixture(t)
			store.original.Event.Group, store.original.Session.Group, store.session.Group = true, true, true
			if !store.original.GatewayReply().AnswerActions {
				t.Fatal("group owner's answer actions are hidden")
			}
			if test.other {
				event.SenderExternalID = "other-member"
			}
			if test.revoked {
				backend.canDeliverErr = ErrUnauthorized
			}
			err := handler.HandleCardAction(t.Context(), event)
			if test.other || test.revoked {
				if !errors.Is(err, imgateway.ErrForbidden) || len(store.enqueued) != 0 {
					t.Fatalf("unauthorized group action: err=%v jobs=%#v", err, store.enqueued)
				}
				return
			}
			if err != nil || len(store.enqueued) != 1 || !store.enqueued[0].Group {
				t.Fatalf("owner action lost trusted group: %v %#v", err, store.enqueued)
			}
			backend.processFn = func(_ context.Context, actor Actor, session Session, _ Input) (Result, error) {
				if actor.UserID != store.original.Session.UserID || !session.Group || session.ScopeID != "root" {
					t.Fatalf("owner action changed session: %#v %#v", actor, session)
				}
				return Result{Session: session, Text: "群内重新回答"}, nil
			}
			engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
			if err != nil {
				t.Fatal(err)
			}
			store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0]}
			if _, err := engine.StepJob(t.Context()); err != nil {
				t.Fatal(err)
			}
			if backend.processCalls != 1 || !store.finished[0].session.Group {
				t.Fatal("group owner action did not execute")
			}
		})
	}
}
func TestReplyFollowupIsLiteralInputAndPreservesAnswerContext(t *testing.T) {
	store, backend, handler, event := answerActionFixture(t)
	event.Action.Action = "reply_followup"
	event.Action.Answer = "/clear 请解释这个命令"
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	backend.processFn = func(_ context.Context, _ Actor, session Session, input Input) (Result, error) {
		if input.Command != "" || input.Text != event.Action.Answer || len(session.History) != 4 || session.History[3].Text != "原回答" {
			t.Fatalf("followup unexpectedly interpreted: %#v %#v", input, session)
		}
		return Result{Session: session, Text: "追问答复"}, nil
	}
	engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0]}
	if _, err = engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if backend.processCalls != 1 {
		t.Fatal("followup did not execute")
	}
}
func TestReplyActionsRejectSpoofedStaleAndUnauthorizedClicks(t *testing.T) {
	cases := map[string]func(*answerActionStore, *engineBackend, *imgateway.CardActionEvent){
		"message": func(_ *answerActionStore, _ *engineBackend, e *imgateway.CardActionEvent) {
			e.ExternalMessageID = "other"
		},
		"sender": func(_ *answerActionStore, _ *engineBackend, e *imgateway.CardActionEvent) {
			e.SenderExternalID = "other"
		},
		"tenant":       func(_ *answerActionStore, _ *engineBackend, e *imgateway.CardActionEvent) { e.TenantID = "other" },
		"chat":         func(_ *answerActionStore, _ *engineBackend, e *imgateway.CardActionEvent) { e.ExternalChatID = "other" },
		"user rebound": func(_ *answerActionStore, b *engineBackend, _ *imgateway.CardActionEvent) { b.actor.UserID = "other" },
		"permission revoked": func(_ *answerActionStore, b *engineBackend, _ *imgateway.CardActionEvent) {
			b.canDeliverErr = ErrUnauthorized
		},
		"streaming": func(s *answerActionStore, _ *engineBackend, _ *imgateway.CardActionEvent) {
			s.original.Streaming = true
		},
		"session changed": func(s *answerActionStore, _ *engineBackend, _ *imgateway.CardActionEvent) { s.session.Revision++ },
		"execution mode": func(s *answerActionStore, _ *engineBackend, _ *imgateway.CardActionEvent) {
			s.original.Session.Mode = "fusion-bot"
		},
		"mixed contract": func(_ *answerActionStore, _ *engineBackend, e *imgateway.CardActionEvent) { e.Action.TurnID = "turn" },
		"empty followup": func(_ *answerActionStore, _ *engineBackend, e *imgateway.CardActionEvent) {
			e.Action.Action = "reply_followup"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			store, backend, handler, event := answerActionFixture(t)
			mutate(store, backend, &event)
			if err := handler.HandleCardAction(t.Context(), event); err == nil {
				t.Fatal("accepted invalid action")
			}
			if len(store.enqueued) != 0 || backend.processCalls != 0 {
				t.Fatal("rejected action had side effects")
			}
		})
	}
}
func TestReplyActionRechecksSessionAfterEnqueue(t *testing.T) {
	store, backend, handler, event := answerActionFixture(t)
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	store.session.Revision++
	store.session.Mode = "fusion-bot"
	engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0], ReplyTo: "root", Threaded: true}
	if _, err = engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if backend.processCalls != 0 || len(store.finished) != 1 || store.finished[0].session != nil {
		t.Fatal("stale queued action mutated the session")
	}
}
func TestReplyActionDependencyFailureDoesNotBecomeAuthorizationRejection(t *testing.T) {
	store, _, handler, event := answerActionFixture(t)
	unavailable := errors.New("database unavailable")
	store.findErr = unavailable
	if err := handler.HandleCardAction(t.Context(), event); !errors.Is(err, unavailable) {
		t.Fatalf("got %v", err)
	}
}

// 经过真实事务、最终快照、外部消息定位和 inbox 去重验证完整按钮路径。
func TestPostgresReplyActionRoundTrip(t *testing.T) {
	ctx, store := postgresTestStore(t)
	backend := &engineBackend{actor: Actor{UserID: "user"}}
	backend.processFn = func(ctx context.Context, _ Actor, session Session, input Input) (Result, error) {
		answer := "第一版回答"
		if backend.processCalls > 1 {
			answer = "第二版回答"
		}
		if input.Progress != nil {
			if err := input.Progress(ctx, "生成中"); err != nil {
				return Result{}, err
			}
		}
		session.History = append(session.History, Message{Role: "user", Text: input.Text}, Message{Role: "assistant", Text: answer})
		return Result{Session: session, Text: answer}, nil
	}
	engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	event := Event{Provider: "lark", TenantID: "tenant", ChatID: "action-roundtrip", SenderID: "sender", EventID: "original-event", MessageID: "original-message", Text: "原始问题"}
	if err = store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	if worked, err := engine.StepJob(ctx); err != nil || !worked {
		t.Fatalf("first job=%v %v", worked, err)
	}
	original, err := store.ClaimReply(ctx, "lark", "tenant", "delivery", time.Now().UTC().Add(time.Second), time.Minute)
	if err != nil || original == nil {
		t.Fatalf("reply=%#v %v", original, err)
	}
	if !original.GatewayReply().AnswerActions {
		t.Fatalf("final snapshot missing answer actions: %#v", original)
	}
	outgoing := original.GatewayReply()
	outgoing.ExternalMessageID = "delivered-message"
	if err = store.SaveReplyDelivery(ctx, outgoing, json.RawMessage(`{"opaque":true}`)); err != nil {
		t.Fatal(err)
	}
	if err = store.FinishReply(ctx, *original); err != nil {
		t.Fatal(err)
	}
	handler, err := NewReplyActions(store, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	click := imgateway.CardActionEvent{Provider: "lark", TenantID: "tenant", ExternalChatID: event.ChatID, ExternalMessageID: "delivered-message", SenderExternalID: "sender", EventID: "click", Action: imgateway.CardAction{Action: "reply_regenerate", ReplyID: original.ID}}
	if err = handler.HandleCardAction(ctx, click); err != nil {
		t.Fatal(err)
	}
	click.EventID = "redelivery"
	if err = handler.HandleCardAction(ctx, click); err != nil {
		t.Fatal(err)
	}
	if worked, err := engine.StepJob(ctx); err != nil || !worked {
		t.Fatalf("regenerate=%v %v", worked, err)
	}
	if worked, err := engine.StepJob(ctx); err != nil || worked {
		t.Fatalf("duplicate executed=%v %v", worked, err)
	}
	current, err := store.LoadSession(ctx, *original.Session)
	if err != nil || len(current.History) != 2 || current.History[0].Text != "原始问题" || current.History[1].Text != "第二版回答" {
		t.Fatalf("regenerated session=%#v err=%v", current, err)
	}
	stored, err := store.FindReply(ctx, original.ID)
	if err != nil || stored.Text != "第一版回答" {
		t.Fatalf("original overwritten: %#v %v", stored, err)
	}
	if err = handler.HandleCardAction(ctx, click); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("old answer still active: %v", err)
	}
}
