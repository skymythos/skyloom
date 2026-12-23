package botchannel

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type draftValidatingBackend struct {
	*conversationBackend
	validated []imgateway.CardAction
	err       error
}

func (b *draftValidatingBackend) ValidateTaskDraftAction(_ Session, action imgateway.CardAction) error {
	b.validated = append(b.validated, action)
	return b.err
}

// taskDraftFixture 返回一张修订 3 的草稿卡片；会话 revision 5 与草稿修订号无关。
func taskDraftFixture(t *testing.T) (*answerActionStore, *conversationBackend, imgateway.CardActionEvent) {
	t.Helper()
	store, base, _, event := answerActionFixture(t)
	session := store.original.Session
	session.Mode, session.WorkspaceID, session.Revision, session.History = "fusion-task", "ws", 5, nil
	session.TaskDraft = &TaskDraft{ID: "draft-1", Revision: 3, WorkspaceID: "ws"}
	store.original.View = &imgateway.ConversationView{TaskDraft: &imgateway.TaskDraftView{
		Version: 6, DraftID: "draft-1", Revision: 3, WorkspaceID: "ws", State: imgateway.TaskDraftEditing,
		Branch:    imgateway.TaskDraftFieldView{Options: []imgateway.TaskDraftOption{{Value: "main", Label: "main"}}},
		Knowledge: imgateway.TaskDraftFieldView{Options: []imgateway.TaskDraftOption{{Value: "kb-1", Label: "Handbook"}}},
	}}
	store.session = *session
	event.Action = imgateway.CardAction{Action: "task_draft_select", ReplyID: store.original.ID, Control: &imgateway.ControlAction{DraftID: "draft-1", Revision: 3, ViewVersion: 6, Field: "branch", Value: "main"}}
	return store, &conversationBackend{engineBackend: base}, event
}

func TestTaskDraftControlIngressAuthorization(t *testing.T) {
	for _, test := range []struct {
		name    string
		mutate  func(*answerActionStore, *conversationBackend, *imgateway.CardActionEvent)
		wantErr error
	}{
		{name: "当前卡片候选内取值", mutate: func(*answerActionStore, *conversationBackend, *imgateway.CardActionEvent) {}},
		{name: "会话 revision 变化不影响草稿卡片", mutate: func(s *answerActionStore, _ *conversationBackend, _ *imgateway.CardActionEvent) {
			s.session.Revision = 9
		}},
		{name: "旧修订入队交由执行阶段刷新", mutate: func(_ *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			e.Action.Control.Revision, e.Action.Control.Value = 2, "not-offered"
		}},
		{name: "候选外取值", wantErr: imgateway.ErrInvalid, mutate: func(_ *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			e.Action.Control.Value = "not-offered"
		}},
		{name: "候选外知识库", wantErr: imgateway.ErrInvalid, mutate: func(_ *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			e.Action.Action, e.Action.Control.Field, e.Action.Control.Value, e.Action.Control.Values = "task_draft_knowledge", "", "", []string{"kb-1", "kb-x"}
		}},
		{name: "非本人点击", wantErr: imgateway.ErrForbidden, mutate: func(_ *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			e.SenderExternalID = "someone-else"
		}},
		{name: "绑定账号已变化", wantErr: imgateway.ErrForbidden, mutate: func(_ *answerActionStore, b *conversationBackend, _ *imgateway.CardActionEvent) {
			b.actor = Actor{UserID: "other-user"}
		}},
		{name: "非原卡片消息", wantErr: imgateway.ErrForbidden, mutate: func(_ *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			e.ExternalMessageID = "another-card"
		}},
		{name: "草稿已被替换", wantErr: imgateway.ErrConflict, mutate: func(s *answerActionStore, _ *conversationBackend, _ *imgateway.CardActionEvent) {
			s.session.TaskDraft = &TaskDraft{ID: "draft-2", Revision: 1}
		}},
		{name: "编辑态卡片不能确认", wantErr: imgateway.ErrConflict, mutate: func(_ *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			e.Action.Action, e.Action.Control.Field, e.Action.Control.Value = "task_draft_confirm", "", ""
		}},
		{name: "已丢弃卡片", wantErr: imgateway.ErrConflict, mutate: func(s *answerActionStore, _ *conversationBackend, _ *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftDiscarded
		}},
		{name: "创建中卡片不能刷新", wantErr: imgateway.ErrConflict, mutate: func(s *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftCreating
			e.Action.Action, e.Action.Control.Field, e.Action.Control.Value = "task_draft_refresh", "", ""
		}},
		{name: "创建中卡片不能丢弃", wantErr: imgateway.ErrConflict, mutate: func(s *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftCreating
			e.Action.Action, e.Action.Control.Field, e.Action.Control.Value = "task_draft_discard", "", ""
		}},
		{name: "创建失败卡片可返回修改", mutate: func(s *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftFailed
			e.Action.Action, e.Action.Control.Field, e.Action.Control.Value = "task_draft_back", "", ""
		}},
		{name: "创建失败卡片不能再次确认", wantErr: imgateway.ErrConflict, mutate: func(s *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftFailed
			e.Action.Action, e.Action.Control.Field, e.Action.Control.Value = "task_draft_confirm", "", ""
		}},
		{name: "结果未确认卡片可重新确认", mutate: func(s *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftTimedOut
			e.Action.Action, e.Action.Control.Field, e.Action.Control.Value = "task_draft_confirm", "", ""
		}},
		{name: "结果未确认卡片可返回修改", mutate: func(s *answerActionStore, _ *conversationBackend, e *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftTimedOut
			e.Action.Action, e.Action.Control.Field, e.Action.Control.Value = "task_draft_back", "", ""
		}},
		{name: "结果未确认卡片不能直接编辑", wantErr: imgateway.ErrConflict, mutate: func(s *answerActionStore, _ *conversationBackend, _ *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftTimedOut
		}},
		{name: "创建失败卡片不能直接编辑", wantErr: imgateway.ErrConflict, mutate: func(s *answerActionStore, _ *conversationBackend, _ *imgateway.CardActionEvent) {
			s.original.View.TaskDraft.State = imgateway.TaskDraftFailed
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, backend, event := taskDraftFixture(t)
			test.mutate(store, backend, &event)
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

func TestTaskDraftControlRepeatedClickIsIdempotentPerRendering(t *testing.T) {
	store, backend, event := taskDraftFixture(t)
	handler, err := NewReplyActions(store, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"click-1", "click-2"} {
		event.EventID = id
		if err := handler.HandleCardAction(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	if len(store.enqueued) != 1 {
		t.Fatalf("repeated click enqueued %d jobs", len(store.enqueued))
	}
	event.Action.Control.ViewVersion = 7
	if err := handler.HandleCardAction(t.Context(), event); err != nil || len(store.enqueued) != 2 {
		t.Fatalf("re-rendered card must get its own receipt: err=%v jobs=%d", err, len(store.enqueued))
	}
}

func TestTaskDraftFormValidatedBeforeEnqueue(t *testing.T) {
	store, base, event := taskDraftFixture(t)
	event.Action.Action = "task_draft_text"
	event.Action.Control.Value = ""
	event.Action.Control.Field, event.Action.Control.Inputs = "title", map[string]string{"title": ""}
	withoutValidator, err := NewReplyActions(store, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := withoutValidator.HandleCardAction(t.Context(), event); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("form accepted without validator: %v", err)
	}
	rejection := &imgateway.ActionRejection{Message: "任务名不能为空。"}
	backend := &draftValidatingBackend{conversationBackend: base, err: rejection}
	handler, err := NewReplyActions(store, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.HandleCardAction(t.Context(), event); !errors.As(err, &rejection) || len(store.enqueued) != 0 {
		t.Fatalf("err = %v enqueued = %d", err, len(store.enqueued))
	}
	if len(backend.validated) != 1 || !reflect.DeepEqual(backend.validated[0].Control.Inputs, map[string]string{"title": ""}) {
		t.Fatalf("validated = %#v", backend.validated)
	}
	backend.err = nil
	if err := handler.HandleCardAction(t.Context(), event); err != nil || len(store.enqueued) != 1 {
		t.Fatalf("valid form: err = %v enqueued = %d", err, len(store.enqueued))
	}
}

func TestTaskDraftControlProcessRefreshesSameCard(t *testing.T) {
	store, base, event := taskDraftFixture(t)
	handler, err := NewReplyActions(store, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	base.control = func(s Session, in ControlInput) (Result, error) {
		if in.Action != "task_draft_select" || in.DraftID != "draft-1" || in.ExpectedRevision != 3 || in.Field != "branch" || in.Value != "main" {
			t.Fatalf("input = %#v", in)
		}
		s.TaskDraft.Revision = 4
		return Result{Session: s, TaskDrafts: []imgateway.TaskDraftView{{DraftID: "draft-1", Revision: 4, State: imgateway.TaskDraftEditing}}}, nil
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
	if got.reply == nil || got.reply.Text != "" || len(got.reply.Related) != 1 {
		t.Fatalf("reply = %#v", got.reply)
	}
	card := got.reply.Related[0]
	wantID := taskDraftReplyID(*store.original.Session, "draft-1")
	if card.ID != wantID || card.View.TaskDraft.Version != 6 || card.Session.Revision != 6 || card.ReplyTo != store.original.ReplyTo || card.Text == "" {
		t.Fatalf("card = %#v view = %#v", card, card.View.TaskDraft)
	}
}

func TestTaskDraftControlRejectedAfterDraftDiscarded(t *testing.T) {
	store, base, event := taskDraftFixture(t)
	handler, err := NewReplyActions(store, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.HandleCardAction(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	store.session.TaskDraft = nil
	base.control = func(Session, ControlInput) (Result, error) {
		t.Fatal("discarded draft reached backend")
		return Result{}, nil
	}
	engine, err := NewEngine(store, base, &engineSender{}, "lark", "tenant", "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	store.claimJob = &Job{ID: store.enqueued[0].EventID, Event: store.enqueued[0]}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if reply := store.finished[0].reply; reply == nil || !strings.Contains(reply.Text, "/draft") {
		t.Fatalf("reply = %#v", reply)
	}
}
