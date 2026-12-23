package botchannel

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type conversationBackend struct {
	projectErr error
	*engineBackend
	views     ConversationViews
	control   func(Session, ControlInput) (Result, error)
	projected Session
	execution *Execution
}

func TestControlDispatchAuthorizesAndPreservesAllSelections(t *testing.T) {
	for _, test := range []struct {
		name   string
		values []string
		valid  bool
	}{
		{"multiple", []string{"a", "b"}, true},
		{"single", []string{"a"}, true},
		{"unauthorized second", []string{"a", "other"}, false},
		{"empty", nil, false},
		{"duplicate", []string{"a", "a"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, backend, handler, event := controlFixture(t)
			store.original.View.Control.Agents = []imgateway.AgentOption{{ID: "a"}, {ID: "b"}}
			event.Action.Action = "control_agent_dispatch"
			event.Action.Control = &imgateway.ControlAction{Revision: 5, Values: test.values, Text: "检查设计"}
			err := handler.HandleCardAction(t.Context(), event)
			if !test.valid {
				if err == nil || len(store.enqueued) != 0 {
					t.Fatalf("invalid batch enqueued: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := handler.HandleCardAction(t.Context(), event); err != nil {
				t.Fatal(err)
			}
			if len(store.enqueued) != 1 {
				t.Fatalf("duplicated batch: %d", len(store.enqueued))
			}
			backend.control = func(s Session, in ControlInput) (Result, error) {
				if !reflect.DeepEqual(in.Values, test.values) || in.Value != "" || in.Text != "检查设计" || in.IdempotencyKey == "" {
					t.Fatalf("lost batch: %#v", in)
				}
				return Result{Session: s, Text: "已派发"}, nil
			}
			engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
			if err != nil {
				t.Fatal(err)
			}
			store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0]}
			if _, err := engine.StepJob(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(store.finished) != 1 {
				t.Fatal("batch not finished")
			}
		})
	}
}

func TestUncertainDispatchKeepsRecoveringBeyondOrdinaryRetryLimit(t *testing.T) {
	store, backend, handler, event := controlFixture(t)
	store.original.View.Control.Agents = []imgateway.AgentOption{{ID: "a"}, {ID: "b"}}
	event.Action.Action = "control_agent_dispatch"
	event.Action.Control = &imgateway.ControlAction{Revision: 5, Values: []string{"a", "b"}, Text: "检查设计"}
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	unavailable := errors.New("dispatch receipt unavailable")
	backend.control = func(Session, ControlInput) (Result, error) { return Result{}, unavailable }
	engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0], Attempts: 100}
	if _, err := engine.StepJob(t.Context()); !errors.Is(err, unavailable) {
		t.Fatalf("err=%v", err)
	}
	if len(store.finished) != 0 {
		t.Fatal("不确定的成员派发被提前结束")
	}
}

func (b *conversationBackend) ValidateQuestionAnswer(json.RawMessage, json.RawMessage) error {
	return nil
}

func (b *conversationBackend) ProjectConversation(_ context.Context, _ Actor, s Session, e *Execution) (ConversationViews, error) {
	b.projected = s
	b.execution = e
	return b.views, b.projectErr
}
func (b *conversationBackend) ProcessControl(_ context.Context, _ Actor, s Session, in ControlInput) (Result, error) {
	return b.control(s, in)
}

func controlFixture(t *testing.T) (*answerActionStore, *conversationBackend, imgateway.CardActionHandler, imgateway.CardActionEvent) {
	t.Helper()
	store, base, _, event := answerActionFixture(t)
	store.original.Session.Mode = "fusion-bot"
	store.original.Session.ConversationID = "conversation"
	store.original.Session.WorkspaceID = "workspace"
	store.original.Session.ContextEpoch = 2
	store.original.Session.AnswerEpoch = 3
	store.original.Session.Revision = 5
	store.original.View = &imgateway.ConversationView{Control: &imgateway.SessionControlView{Revision: 5, Models: []imgateway.ModelOption{{ID: "model-b"}}, CanNew: true, CanClear: true}}
	store.session = *store.original.Session
	backend := &conversationBackend{engineBackend: base, views: ConversationViews{Control: &imgateway.SessionControlView{}}}
	handler, err := NewReplyActions(store, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	event.Action = imgateway.CardAction{Action: "control_model", ReplyID: store.original.ID, Control: &imgateway.ControlAction{Revision: 5, Value: "model-b"}}
	return store, backend, handler, event
}

func TestControlModelIsDurableDeduplicatedAndDoesNotExecuteModel(t *testing.T) {
	store, backend, handler, event := controlFixture(t)
	for _, id := range []string{"one", "two"} {
		event.EventID = id
		if err := handler.HandleCardAction(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	if len(store.enqueued) != 1 {
		t.Fatalf("jobs=%d", len(store.enqueued))
	}
	backend.control = func(s Session, in ControlInput) (Result, error) {
		if in.Action != "control_model" || in.Value != "model-b" || in.IdempotencyKey == "" {
			t.Fatalf("input=%#v", in)
		}
		s.ModelRef = &imgateway.ModelRef{GatewayID: "gateway", Model: "b"}
		return Result{Session: s, Text: "下次使用 B"}, nil
	}
	engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0]}
	if _, err = engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := store.finished[0]
	if backend.processCalls != 0 || got.session.ModelRef.Model != "b" || got.session.AnswerEpoch != 3 || got.session.ContextEpoch != 2 {
		t.Fatalf("result=%#v calls=%d", got, backend.processCalls)
	}
	if len(got.reply.Related) != 1 || got.reply.Related[0].View.Control.Revision != 6 || got.reply.Related[0].ID == got.reply.ID {
		t.Fatalf("missing independently versioned control: %#v", got.reply)
	}
}

func TestGroupControlKeepsOriginalSpeakerAndRechecksQueuedPermission(t *testing.T) {
	store, backend, handler, event := controlFixture(t)
	store.original.Event.Group, store.original.Session.Group, store.session.Group = true, true, true
	other := event
	other.SenderExternalID = "other-member"
	if err := handler.HandleCardAction(t.Context(), other); !errors.Is(err, imgateway.ErrForbidden) || len(store.enqueued) != 0 {
		t.Fatalf("another group member controlled the session: %v", err)
	}
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if len(store.enqueued) != 1 || !store.enqueued[0].Group {
		t.Fatal("group control lost original route")
	}
	backend.canDeliverErr = ErrUnauthorized
	backend.control = func(Session, ControlInput) (Result, error) {
		t.Fatal("revoked queued control executed")
		return Result{}, nil
	}
	engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0]}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(store.finished) != 1 || store.finished[0].session != nil {
		t.Fatal("revoked group control mutated session")
	}
}

func TestControlRejectsStaleConfigAndSpoofedLocator(t *testing.T) {
	for _, mutation := range []func(*answerActionStore, *imgateway.CardActionEvent){
		func(s *answerActionStore, _ *imgateway.CardActionEvent) { s.session.Revision++ },
		func(s *answerActionStore, _ *imgateway.CardActionEvent) { s.session.ContextEpoch++ },
		func(_ *answerActionStore, e *imgateway.CardActionEvent) { e.ExternalMessageID = "different" },
		func(_ *answerActionStore, e *imgateway.CardActionEvent) { e.Action.Control.Value = "not-in-catalog" },
	} {
		store, _, handler, event := controlFixture(t)
		mutation(store, &event)
		if err := handler.HandleCardAction(t.Context(), event); err == nil {
			t.Fatal("accepted stale/spoofed control")
		}
		if len(store.enqueued) != 0 {
			t.Fatal("invalid action enqueued")
		}
	}
}

func TestQuestionIgnoresModelConfigRevisionButKeepsOriginalExecution(t *testing.T) {
	store, backend, handler, event := controlFixture(t)
	old := &Execution{Kind: "workspace-turn", ID: "old-turn", WorkspaceID: "workspace", ConversationID: "conversation"}
	store.original.Session.LastExecution = old
	store.original.View = &imgateway.ConversationView{Question: &imgateway.UserQuestionView{ID: "question", Revision: 7, State: "pending"}}
	store.session.Revision = 12
	store.session.LastExecution = &Execution{Kind: "workspace-turn", ID: "new-turn"}
	event.Action = imgateway.CardAction{Action: "question_answer", ReplyID: store.original.ID, Control: &imgateway.ControlAction{Revision: 5, QuestionID: "question", QuestionRevision: 7, Answers: []byte(`{"choice":"yes"}`)}}
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	backend.control = func(s Session, in ControlInput) (Result, error) {
		if in.Execution == nil || in.Execution.ID != "old-turn" || in.QuestionRevision != 7 || s.Revision != 12 {
			t.Fatalf("lost question identity: %#v", in)
		}
		return Result{Session: s, Text: "已受理", Execution: &Execution{Kind: "workspace-turn", ID: "continuation", WorkspaceID: "workspace", ConversationID: "conversation"}, QuestionUpdates: []imgateway.UserQuestionView{{ID: "question", TurnID: "old-turn", Revision: 8, State: "answered", Message: "请选择"}}}, nil
	}
	engine, err := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0]}
	if _, err = engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := store.finished[0]
	if got.followup == nil || got.followup.Execution.ID != "continuation" {
		t.Fatal("continuation poll missing")
	}
	last := got.reply.Related[len(got.reply.Related)-1]
	if last.View.Question.State != "answered" || last.Session.LastExecution.ID != "old-turn" {
		t.Fatalf("terminal question missing: %#v", last)
	}
	// Follow-up poll retains the control event but must never execute its action a second time.
	store.claimJob = got.followup
	backend.control = func(Session, ControlInput) (Result, error) {
		t.Fatal("control executed again from poll")
		return Result{}, nil
	}
	backend.pollResult = PollResult{Done: true, Text: "完成"}
	if _, err = engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestOldPollProjectsLatestControlButBindsQuestionToOldTurn(t *testing.T) {
	store, backend, _, _ := controlFixture(t)
	old := &Execution{Kind: "workspace-turn", ID: "old", WorkspaceID: "workspace", ConversationID: "conversation"}
	store.session.LastExecution = &Execution{Kind: "workspace-turn", ID: "new"}
	backend.views.Questions = []imgateway.UserQuestionView{{ID: "question", Revision: 1, State: "pending", Message: "需要信息"}}
	engine, _ := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	reply, err := engine.attachConversation(t.Context(), Actor{UserID: "user"}, Job{Event: store.original.Event}, store.session, old, &Reply{Text: "执行中"}, store.session.Revision)
	if err != nil {
		t.Fatal(err)
	}
	q := reply.Related[1]
	if q.Session.LastExecution.ID != "old" || store.session.LastExecution.ID != "new" {
		t.Fatalf("question misbound %#v", q.Session)
	}
}

func TestAnswerContextEpochAllowsConfigOnlyChanges(t *testing.T) {
	store, backend, handler, event := answerActionFixture(t)
	store.original.Session.AnswerEpoch = 3
	store.session.AnswerEpoch = 3
	store.session.Revision += 4
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatalf("config revision invalidated answer: %v", err)
	}
	store.session.ContextEpoch++
	if err := handler.HandleCardAction(t.Context(), event); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("context change accepted %v", err)
	}
	_ = backend
}

func TestAcceptedExecutionKeepsPollWhenOptionalProjectionFails(t *testing.T) {
	store, backend, _, _ := controlFixture(t)
	backend.projectErr = errors.New("model catalog unavailable")
	engine, _ := NewEngine(store, backend, &engineSender{}, "lark", "tenant", "worker", "")
	execution := &Execution{Kind: "workspace-turn", ID: "accepted-turn", ConversationID: store.session.ConversationID, WorkspaceID: store.session.WorkspaceID}
	result := Result{Session: store.session, Text: "已提交执行。", Execution: execution}
	if err := engine.finishResult(t.Context(), Job{ID: "accepted", Event: store.original.Event}, Actor{UserID: "user"}, store.session, result, true); err != nil {
		t.Fatal(err)
	}
	got := store.finished[0]
	if got.followup == nil || got.followup.Execution.ID != "accepted-turn" || got.session.LastExecution.ID != "accepted-turn" || !got.reply.Streaming {
		t.Fatalf("accepted execution recovery lost: %#v", got)
	}
}
