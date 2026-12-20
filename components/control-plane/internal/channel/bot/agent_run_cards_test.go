package botchannel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// agentRunFixture 返回一张运行卡：节点 review 待审批且查看者可以决定。会话处于其他模式，
// 用来固定运行卡不依赖会话当前目标。
func agentRunFixture(t *testing.T) (*answerActionStore, *conversationBackend, imgateway.CardActionEvent) {
	t.Helper()
	store, base, _, event := answerActionFixture(t)
	store.original.View = &imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{
		Version: 7, RunID: "run-1", WorkspaceID: "ws", Status: "waiting",
		Waits: []imgateway.AgentRunWaitView{{ID: "run-1:review", NodeID: "review", CanDecide: true}, {ID: "run-1:legal", NodeID: "legal"}},
	}}
	event.Action = imgateway.CardAction{Action: imgateway.AgentRunApprove, ReplyID: store.original.ID, Control: &imgateway.ControlAction{Value: "run-1:review", ViewVersion: 7}}
	return store, &conversationBackend{engineBackend: base}, event
}

func TestAgentRunControlIngressAuthorization(t *testing.T) {
	for _, test := range []struct {
		name    string
		mutate  func(*answerActionStore, *imgateway.CardActionEvent)
		wantErr error
	}{
		{name: "旧卡片批准被移除", wantErr: imgateway.ErrConflict, mutate: func(*answerActionStore, *imgateway.CardActionEvent) {}},
		{name: "旧卡片拒绝被移除", wantErr: imgateway.ErrConflict, mutate: func(_ *answerActionStore, e *imgateway.CardActionEvent) { e.Action.Action = imgateway.AgentRunReject }},
		{name: "刷新本次运行", mutate: func(_ *answerActionStore, e *imgateway.CardActionEvent) {
			e.Action.Action, e.Action.Control.Value = imgateway.AgentRunRefresh, "run-1"
		}},
		{name: "刷新其他运行", wantErr: imgateway.ErrConflict, mutate: func(_ *answerActionStore, e *imgateway.CardActionEvent) {
			e.Action.Action, e.Action.Control.Value = imgateway.AgentRunRefresh, "run-2"
		}},
		{name: "其他运行的等待项", wantErr: imgateway.ErrConflict, mutate: func(_ *answerActionStore, e *imgateway.CardActionEvent) {
			e.Action.Control.Value = "run-2:review"
		}},
		{name: "不能决定的等待项", wantErr: imgateway.ErrConflict, mutate: func(_ *answerActionStore, e *imgateway.CardActionEvent) {
			e.Action.Control.Value = "run-1:legal"
		}},
		{name: "卡片上没有的等待项", wantErr: imgateway.ErrConflict, mutate: func(_ *answerActionStore, e *imgateway.CardActionEvent) {
			e.Action.Control.Value = "run-1:deploy"
		}},
		{name: "不是运行卡", wantErr: imgateway.ErrConflict, mutate: func(s *answerActionStore, _ *imgateway.CardActionEvent) {
			s.original.View = &imgateway.ConversationView{TaskDraft: &imgateway.TaskDraftView{DraftID: "draft-1", Revision: 1}}
		}},
		{name: "非本人点击", wantErr: imgateway.ErrForbidden, mutate: func(_ *answerActionStore, e *imgateway.CardActionEvent) {
			e.SenderExternalID = "someone-else"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, backend, event := agentRunFixture(t)
			test.mutate(store, &event)
			handler, err := NewReplyActions(store, backend, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = handler.HandleCardAction(t.Context(), event)
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) || len(store.enqueued) != 0 {
					t.Fatalf("err = %v enqueued = %d, want %v", err, len(store.enqueued), test.wantErr)
				}
				return
			}
			if err != nil || len(store.enqueued) != 1 {
				t.Fatalf("err = %v enqueued = %d", err, len(store.enqueued))
			}
		})
	}
}

func TestAgentRunControlUpdatesCardWithoutSavingSession(t *testing.T) {
	store, base, event := agentRunFixture(t)
	event.Action.Action, event.Action.Control.Value = imgateway.AgentRunRefresh, "run-1"
	// 会话在 Fusion Bot 模式时，只刷新运行卡也不能带上按未保存 revision 投影的控制卡。
	store.session.Mode = "fusion-bot"
	base.views = ConversationViews{Control: &imgateway.SessionControlView{Revision: 1}}
	handler, err := NewReplyActions(store, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	base.control = func(s Session, in ControlInput) (Result, error) {
		if in.Action != imgateway.AgentRunRefresh || in.Value != "run-1" || in.Card == nil || in.Card.AgentRun == nil || in.Card.AgentRun.WorkspaceID != "ws" {
			t.Fatalf("input = %#v", in)
		}
		return Result{Session: s, KeepSession: true, AgentRuns: []imgateway.AgentRunView{{Version: 9, RunID: "run-1", Notice: "已刷新"}}}, nil
	}
	engine, err := NewEngine(store, base, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0]}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := store.finished[0]
	if got.session != nil || got.reply == nil || len(got.reply.Related) != 1 {
		t.Fatalf("finished = %#v", got)
	}
	if base.projected.UserID != "" {
		t.Fatalf("conversation projected for a card-only result: %#v", base.projected)
	}
	card := got.reply.Related[0]
	if card.ID != agentRunReplyID(*store.original.Session, "run-1") || card.View.AgentRun.Version != 9 || card.Session.Revision != store.session.Revision || card.Text == "" {
		t.Fatalf("card = %#v", card)
	}
}

func TestControlFailureTextNamesRecoveryCommand(t *testing.T) {
	for action, want := range map[string]string{"task_draft_run": "/draft", imgateway.AgentRunApprove: "/automations", "control_refresh": "/context"} {
		if text := controlFailureText(action); !strings.Contains(text, want) {
			t.Fatalf("controlFailureText(%s) = %q", action, text)
		}
	}
}

func TestSameConversationCardKeepsKindAndTarget(t *testing.T) {
	run := func(id string) imgateway.ConversationView {
		return imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{RunID: id}}
	}
	question := func(id string) imgateway.ConversationView {
		return imgateway.ConversationView{Question: &imgateway.UserQuestionView{ID: id}}
	}
	draft := imgateway.ConversationView{TaskDraft: &imgateway.TaskDraftView{DraftID: "draft-1"}}
	control := imgateway.ConversationView{Control: &imgateway.SessionControlView{}}
	for _, test := range []struct {
		name           string
		previous, next imgateway.ConversationView
		same           bool
	}{
		{"same run", run("run-1"), run("run-1"), true},
		{"other run", run("run-1"), run("run-2"), false},
		{"run replaces draft", draft, run("run-1"), false},
		{"same draft", draft, draft, true},
		{"other question", question("q-1"), question("q-2"), false},
		{"control", control, control, true},
	} {
		if got := sameConversationCard(test.previous, test.next); got != test.same {
			t.Fatalf("%s: sameConversationCard = %v", test.name, got)
		}
	}
}

func TestAgentRunRefreshJobFollowsCard(t *testing.T) {
	session := Session{Provider: "lark", TenantID: "tenant", ChatID: "chat", ScopeID: "root", UserID: "user", Revision: 3}
	card := Reply{ID: "agent-run:1", Event: testEvent("event-1", "chat", "sender"), Session: &session, ReplyTo: "root", Threaded: true,
		View: &imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{RunID: "run-1", WorkspaceID: "ws", Digest: "old"}}}
	now := time.Unix(100, 0).UTC()
	job, ok := AgentRunRefreshJob(card, "new", now)
	execution := job.Execution
	if !ok || execution == nil || !execution.Operation || execution.Kind != AgentRunRefreshOperation || execution.ID != "run-1" || execution.WorkspaceID != "ws" || !execution.StartedAt.Equal(now) {
		t.Fatalf("job = %#v", job)
	}
	if job.Snapshot == nil || job.Snapshot.UserID != "user" || job.ReplyTo != "root" || !job.Threaded || job.Event.SenderID != "sender" {
		t.Fatalf("job route = %#v", job)
	}
	again, _ := AgentRunRefreshJob(card, "new", now.Add(time.Minute))
	other, _ := AgentRunRefreshJob(card, "newer", now)
	if again.ID != job.ID || other.ID == job.ID {
		t.Fatalf("job ids: %s %s %s", job.ID, again.ID, other.ID)
	}
	card.View = &imgateway.ConversationView{TaskDraft: &imgateway.TaskDraftView{DraftID: "draft-1"}}
	if _, ok := AgentRunRefreshJob(card, "new", now); ok {
		t.Fatal("refresh job derived from a draft card")
	}
}

type agentRunOperationBackend struct {
	*operationEngineBackend
}

func (b *agentRunOperationBackend) AdvanceOperation(_ context.Context, _ Actor, session Session, operation Execution) (Result, error) {
	return Result{Session: session, KeepSession: true, AgentRuns: []imgateway.AgentRunView{{Version: 5, RunID: operation.ID}}}, nil
}

func TestEngineAgentRunRefreshUpdatesCardOnly(t *testing.T) {
	store, base, sender := newEngineFakes()
	backend := &agentRunOperationBackend{operationEngineBackend: &operationEngineBackend{engineBackend: base}}
	engine, err := NewEngine(store, backend, sender, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.loadSessionErr = nil
	store.session = Session{Provider: "lark", TenantID: "tenant", ChatID: "chat", ScopeID: "root", UserID: "user", Revision: 4, Mode: "assistant"}
	snapshot := store.session
	store.claimJob = &Job{ID: "refresh-1", Event: testJob("event", "").Event, Snapshot: &snapshot, ReplyTo: "root", Execution: &Execution{Kind: AgentRunRefreshOperation, ID: "run-1", WorkspaceID: "ws", Operation: true}}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	done := store.finished[0]
	if done.session != nil || done.reply == nil || len(done.reply.Related) != 1 || done.reply.Related[0].ID != agentRunReplyID(store.session, "run-1") || done.reply.Related[0].ReplyTo != "root" {
		t.Fatalf("refresh = %#v", done)
	}
}

func TestPostgresAgentRunCardsAreScannedAndRefreshedOnce(t *testing.T) {
	ctx, store := postgresTestStore(t)
	now := time.Now().UTC().Add(time.Second)
	event := testEvent("event-1", "chat-1", "sender-1")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", now, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("ClaimJob() = %#v, %v", job, err)
	}
	session := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: event.MessageID, UserID: event.SenderID}
	card := func(runID string, version uint64, terminal bool) Reply {
		view := &imgateway.AgentRunView{Version: version, RunID: runID, WorkspaceID: "ws", Digest: "d1", Terminal: terminal}
		return Reply{ID: agentRunReplyID(session, runID), Event: event, Session: &session, Text: "Automations 运行", View: &imgateway.ConversationView{AgentRun: view}}
	}
	reply := Reply{Related: []Reply{card("run-1", 5, false), card("run-2", 5, false), card("run-3", 5, true)}}
	if err = store.FinishJob(ctx, *job, &session, nil, &reply, nil); err != nil {
		t.Fatalf("FinishJob() = %v", err)
	}
	open, err := store.ListOpenAgentRunCards(ctx, event.Provider, event.TenantID, "", time.Now().UTC(), 10)
	if err != nil || len(open) != 2 || open[0].View.AgentRun == nil || open[0].Session == nil {
		t.Fatalf("open cards = %#v, %v", open, err)
	}
	page, err := store.ListOpenAgentRunCards(ctx, event.Provider, event.TenantID, open[0].ID, time.Now().UTC(), 10)
	if err != nil || len(page) != 1 || page[0].ID != open[1].ID {
		t.Fatalf("second page = %#v, %v", page, err)
	}
	if expired, err := store.ListOpenAgentRunCards(ctx, event.Provider, event.TenantID, "", time.Now().UTC().Add(AgentRunCardWindow+time.Hour), 10); err != nil || len(expired) != 0 {
		t.Fatalf("expired cards = %#v, %v", expired, err)
	}

	refresh, ok := AgentRunRefreshJob(open[0], "d2", now)
	if !ok {
		t.Fatal("refresh job not derived")
	}
	for range 2 {
		if err = store.EnqueueOperation(ctx, refresh); err != nil {
			t.Fatalf("EnqueueOperation() = %v", err)
		}
	}
	claimed, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", now.Add(time.Second), time.Minute)
	if err != nil || claimed == nil || claimed.ID != refresh.ID || claimed.Execution == nil || !claimed.Execution.Operation {
		t.Fatalf("claimed refresh = %#v, %v", claimed, err)
	}
	if next, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", now.Add(time.Second), time.Minute); err != nil || next != nil {
		t.Fatalf("duplicate refresh claimed = %#v, %v", next, err)
	}
	if err = store.EnqueueOperation(ctx, Job{ID: "bad"}); err == nil {
		t.Fatal("operation without execution accepted")
	}

	updated := card("run-1", 6, true)
	stale := card("run-1", 4, false)
	stale.View.AgentRun.Digest = "stale"
	if err = store.FinishJob(ctx, *claimed, nil, nil, &Reply{Related: []Reply{updated, stale}}, nil); err != nil {
		t.Fatalf("FinishJob(refresh) = %v", err)
	}
	saved, err := store.FindReply(ctx, updated.ID)
	if err != nil || saved.View.AgentRun.Version != 6 || !saved.View.AgentRun.Terminal {
		t.Fatalf("saved card = %#v, %v", saved.View, err)
	}
	if open, err = store.ListOpenAgentRunCards(ctx, event.Provider, event.TenantID, "", time.Now().UTC(), 10); err != nil || len(open) != 1 {
		t.Fatalf("open after terminal = %#v, %v", open, err)
	}
}
