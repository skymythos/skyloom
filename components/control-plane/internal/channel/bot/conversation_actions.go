package botchannel

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

var errControlAccepted = errors.New("control action already accepted")

type controlReceiptStore interface {
	HasControlReceipt(context.Context, string) (bool, error)
}

func controlEventID(action imgateway.CardAction) string {
	raw, _ := json.Marshal(action)
	return stableID("control-action", action.ReplyID+"\x00"+string(raw))
}

func (actions *replyActions) enqueueControl(ctx context.Context, in imgateway.CardActionEvent) error {
	if !imgateway.ValidCardAction(in) {
		return imgateway.ErrInvalid
	}
	event := Event{Provider: in.Provider, TenantID: in.TenantID, ChatID: in.ExternalChatID, SenderID: in.SenderExternalID, ControlAction: &in.Action, ControlMessageID: in.ExternalMessageID}
	original, _, current, err := authorizeControl(ctx, actions.store, actions.backend, event, true)
	if errors.Is(err, errControlAccepted) {
		return nil
	}
	if err != nil {
		return err
	}
	if in.Action.Action == "task_draft_text" || in.Action.Action == "task_draft_inputs" {
		validator, ok := actions.backend.(TaskDraftActionValidator)
		if !ok {
			return imgateway.ErrInvalid
		}
		if err := validator.ValidateTaskDraftAction(current, in.Action); err != nil {
			return err
		}
	}
	if in.Action.Action == "question_answer" {
		validator, ok := actions.backend.(QuestionAnswerValidator)
		if !ok {
			return imgateway.ErrInvalid
		}
		if err := validator.ValidateQuestionAnswer(original.View.Question.Schema, in.Action.Control.Answers); err != nil {
			return err
		}
	}
	event.EventID = controlEventID(in.Action)
	event.MessageID = original.Event.MessageID
	event.ThreadID = original.Session.ScopeID
	event.Group = original.Event.Group
	return actions.store.Enqueue(ctx, event)
}

// authorizeControl 同时校验原消息、主体、会话边界与操作对应的服务器投影。
// 控制配置用会话 CAS；问题用自己的版本，切模型不会使待回答问题失效。
func authorizeControl(ctx context.Context, store Store, backend Backend, event Event, ingress bool) (Reply, Actor, Session, error) {
	fail := func(err error) (Reply, Actor, Session, error) { return Reply{}, Actor{}, Session{}, err }
	if event.ControlAction == nil {
		return fail(imgateway.ErrInvalid)
	}
	a := *event.ControlAction
	if !imgateway.ValidCardAction(imgateway.CardActionEvent{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ChatID, ExternalMessageID: event.ControlMessageID, SenderExternalID: event.SenderID, Action: a}) {
		return fail(imgateway.ErrInvalid)
	}
	reader, ok := store.(ReplyActionStore)
	if !ok {
		return fail(imgateway.ErrInvalid)
	}
	original, err := reader.FindReply(ctx, a.ReplyID)
	if errors.Is(err, ErrNotFound) {
		return fail(imgateway.ErrNotFound)
	}
	if err != nil {
		return fail(err)
	}
	if original.Session == nil || original.Session.Group != original.Event.Group || original.View == nil || original.ExternalMessageID == "" || original.ExternalMessageID != event.ControlMessageID || original.Event.Provider != event.Provider || original.Event.TenantID != event.TenantID || original.Event.ChatID != event.ChatID || original.Event.SenderID != event.SenderID {
		return fail(imgateway.ErrForbidden)
	}
	event.Group = original.Event.Group
	actor, err := backend.Resolve(ctx, event)
	if err != nil {
		return fail(replyAuthorizationError(err))
	}
	if actor.UserID != original.Session.UserID {
		return fail(imgateway.ErrForbidden)
	}
	if err = backend.CanDeliver(ctx, actor, *original.Session); err != nil {
		return fail(replyAuthorizationError(err))
	}
	if ingress {
		if receipts, ok := store.(controlReceiptStore); ok {
			accepted, err := receipts.HasControlReceipt(ctx, controlEventID(a))
			if err != nil {
				return fail(err)
			}
			if accepted {
				return fail(errControlAccepted)
			}
		}
	}
	current, err := store.LoadSession(ctx, *original.Session)
	if errors.Is(err, ErrNotFound) {
		return fail(imgateway.ErrConflict)
	}
	if err != nil {
		return fail(err)
	}
	if strings.HasPrefix(a.Action, "assistant_") {
		if err := authorizeAssistantControl(original, current, a, ingress); err != nil {
			return fail(err)
		}
		return original, actor, current, nil
	}
	if authorize := cardControlAuthorization(a.Action); authorize != nil {
		if err := authorize(original, current, a, ingress); err != nil {
			return fail(err)
		}
		return original, actor, current, nil
	}
	if !sameConversationBoundary(current, *original.Session) || current.Mode != "fusion-bot" {
		return fail(imgateway.ErrConflict)
	}
	c := a.Control
	if strings.HasPrefix(a.Action, "question_") {
		q := original.View.Question
		if q == nil || q.ID != c.QuestionID || (ingress && a.Action == "question_decline" && !q.CanDecline) || c.QuestionRevision > q.Revision || ingress && (q.State != "pending" || q.Revision != c.QuestionRevision) {
			return fail(imgateway.ErrConflict)
		}
	} else {
		view := original.View.Control
		if view == nil || view.Revision != c.Revision || current.Revision != c.Revision {
			return fail(imgateway.ErrConflict)
		}
		if ingress {
			switch a.Action {
			case "control_clear":
				if !view.CanClear {
					return fail(imgateway.ErrForbidden)
				}
			case "control_new":
				if !view.CanNew {
					return fail(imgateway.ErrForbidden)
				}
			case "control_model":
				found := false
				for _, m := range view.Models {
					if m.ID == c.Value {
						found = true
					}
				}
				if !found {
					return fail(imgateway.ErrInvalid)
				}
			case "control_agent_dispatch":
				selected := c.Values
				if len(selected) == 0 {
					selected = []string{c.Value}
				}
				for _, value := range selected {
					found := false
					for _, m := range view.Agents {
						if m.ID == value {
							found = true
							break
						}
					}
					if !found {
						return fail(imgateway.ErrInvalid)
					}
				}
			case "control_agent_leave", "control_agent_accept", "control_agent_reject":
				found := false
				for _, m := range view.Members {
					if m.ID == c.Value && m.Revision == c.MemberRevision && (a.Action == "control_agent_leave" && m.CanLeave || a.Action != "control_agent_leave" && m.CanDecide) {
						found = true
					}
				}
				if !found {
					return fail(imgateway.ErrConflict)
				}
			}
		}
	}
	return original, actor, current, nil
}

// authorizeTaskDraftControl 以草稿 ID 与修订号定位，不绑定会话 revision，查看状态等无关输入
// 不会让草稿卡片失效。修订号过期的操作照常入队，由执行阶段把卡片刷新到最新并提示；
// 修订号仍是当前值时，入队前再核对卡片状态与所选值是否在卡片展示的候选内；创建中的卡片没有可用操作。
// 已提交的卡片只接受重复确认，由草稿服务返回同一 TaskID。
func authorizeTaskDraftControl(original Reply, current Session, a imgateway.CardAction, ingress bool) error {
	view, c := original.View.TaskDraft, a.Control
	if view == nil || view.DraftID != c.DraftID || current.TaskDraft == nil || current.TaskDraft.ID != c.DraftID || view.State == imgateway.TaskDraftDiscarded {
		return imgateway.ErrConflict
	}
	if view.State == imgateway.TaskDraftSubmitted {
		if a.Action != "task_draft_confirm" {
			return imgateway.ErrConflict
		}
		return nil
	}
	if !ingress || c.Revision != view.Revision {
		return nil
	}
	switch a.Action {
	case "task_draft_confirm":
		if view.State != imgateway.TaskDraftConfirming && view.State != imgateway.TaskDraftTimedOut {
			return imgateway.ErrConflict
		}
	case "task_draft_back":
		if view.State != imgateway.TaskDraftConfirming && view.State != imgateway.TaskDraftFailed && view.State != imgateway.TaskDraftTimedOut {
			return imgateway.ErrConflict
		}
	case "task_draft_refresh", "task_draft_discard":
		if view.State == imgateway.TaskDraftCreating {
			return imgateway.ErrConflict
		}
	default:
		if view.State != imgateway.TaskDraftEditing {
			return imgateway.ErrConflict
		}
	}
	switch a.Action {
	case "task_draft_select":
		if !taskDraftOffered(taskDraftField(*view, c.Field), c.Value) {
			return imgateway.ErrInvalid
		}
	case "task_draft_knowledge":
		for _, value := range c.Values {
			if !taskDraftOffered(view.Knowledge, value) {
				return imgateway.ErrInvalid
			}
		}
	}
	return nil
}

func taskDraftField(view imgateway.TaskDraftView, field string) imgateway.TaskDraftFieldView {
	switch field {
	case "git":
		return view.Git
	case "repo":
		return view.Repository
	case "branch":
		return view.Branch
	case "flow":
		return view.Flow
	case "version":
		return view.FlowVersion
	case "model":
		return view.Model
	}
	return imgateway.TaskDraftFieldView{}
}

func taskDraftOffered(field imgateway.TaskDraftFieldView, value string) bool {
	for _, option := range field.Options {
		if option.Value == value {
			return true
		}
	}
	return false
}

func (engine *Engine) processControl(ctx context.Context, job Job) error {
	original, actor, session, err := authorizeControl(ctx, engine.store, engine.backend, job.Event, false)
	if err != nil {
		if errors.Is(err, imgateway.ErrConflict) || errors.Is(err, imgateway.ErrForbidden) || errors.Is(err, imgateway.ErrNotFound) || errors.Is(err, imgateway.ErrInvalid) {
			return engine.finishText(ctx, job, nil, nil, controlFailureText(job.Event.ControlAction.Action))
		}
		return err
	}
	backend, ok := engine.backend.(ConversationBackend)
	if !ok {
		return imgateway.ErrInvalid
	}
	job.ReplyTo, job.Threaded = original.ReplyTo, original.Threaded
	a, c := job.Event.ControlAction, job.Event.ControlAction.Control
	result, err := backend.ProcessControl(ctx, actor, session, ControlInput{Action: a.Action, Value: c.Value, Values: append([]string(nil), c.Values...), Text: c.Text, ExpectedRevision: c.Revision, MemberRevision: c.MemberRevision, QuestionRevision: c.QuestionRevision, QuestionID: c.QuestionID, Answers: c.Answers, IdempotencyKey: stableID("input", job.ID), Execution: original.Session.LastExecution, DraftID: c.DraftID, Field: c.Field, Inputs: c.Inputs, Card: original.View})
	if errors.Is(err, ErrUnauthorized) {
		return engine.finishText(ctx, job, nil, nil, "当前资源权限已变化，请重新选择会话。")
	}
	if errors.Is(err, imgateway.ErrInvalid) {
		return engine.finishText(ctx, job, nil, nil, "提交内容不符合要求，请检查输入后重新提交。")
	}
	if errors.Is(err, imgateway.ErrConflict) || errors.Is(err, ErrConflict) {
		return engine.finishText(ctx, job, nil, nil, "会话或问题状态已变化，操作未继续。请使用 /context 获取最新状态。")
	}
	if errors.Is(err, imgateway.ErrForbidden) || errors.Is(err, imgateway.ErrNotFound) {
		return engine.finishText(ctx, job, nil, nil, "当前操作不可用或资源权限已变化，请重新选择会话。")
	}
	if err != nil {
		return err
	}
	return engine.finishResult(ctx, job, actor, session, result, false)
}

func sameConversationBoundary(a, b Session) bool {
	return a.Group == b.Group && a.Mode == b.Mode && a.WorkspaceID == b.WorkspaceID && a.MachineID == b.MachineID && a.EnvironmentID == b.EnvironmentID && a.ProjectID == b.ProjectID && a.TargetID == b.TargetID && a.ConversationID == b.ConversationID && a.RuntimeID == b.RuntimeID && a.ContextEpoch == b.ContextEpoch
}

// attachConversation 将配置和问题展开为独立持久 Reply；一次事务保存全部卡片。
// sessionRevision 是保存后的版本。旧轮询只读取当前配置，不能写回提交时旧模型。
func (engine *Engine) attachConversation(ctx context.Context, actor Actor, job Job, session Session, execution *Execution, reply *Reply, sessionRevision uint64) (*Reply, error) {
	backend, ok := engine.backend.(ConversationBackend)
	if !ok || session.Mode != "fusion-bot" {
		return reply, nil
	}
	views, err := backend.ProjectConversation(ctx, actor, session, execution)
	if err != nil {
		return nil, err
	}
	if reply == nil {
		reply = &Reply{}
	}
	if views.Answer != nil && reply.Text != "" {
		reply.View = &imgateway.ConversationView{Answer: views.Answer}
	}
	identity := session.Provider + "\x00" + session.TenantID + "\x00" + session.ChatID + "\x00" + session.ScopeID + "\x00" + session.UserID
	boundary, _ := json.Marshal([]any{session.Mode, session.WorkspaceID, session.MachineID, session.EnvironmentID, session.ProjectID, session.TargetID, session.ConversationID, session.RuntimeID, session.ContextEpoch})
	makeRelated := func(id, text string, view *imgateway.ConversationView) Reply {
		snapshot := session
		snapshot.Revision = sessionRevision
		return Reply{ID: id, Event: job.Event, Session: &snapshot, Text: text, ReplyTo: job.ReplyTo, Threaded: job.Threaded, View: view}
	}
	if views.Control != nil {
		views.Control.Revision = sessionRevision
		reply.Related = append(reply.Related, makeRelated(stableID("control", identity+"\x00"+string(boundary)), "会话控制", &imgateway.ConversationView{Control: views.Control}))
	}
	for i := range views.Questions {
		q := views.Questions[i]
		related := makeRelated(stableID("question", identity+"\x00"+q.ID), q.Message, &imgateway.ConversationView{Question: &q})
		related.Session.LastExecution = execution
		if q.TurnID != "" {
			related.Session.LastExecution = &Execution{Kind: "workspace-turn", ID: q.TurnID, WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID}
		}
		reply.Related = append(reply.Related, related)
	}
	return reply, nil
}

// 问题响应或成员派发可能已写入领域但尚未拿到回执；按原幂等键持续恢复，
// 不能因普通命令重试耗尽而丢掉已开始执行的成员。派发仍保留普通输入顺序。
func durableControlJob(job Job) bool {
	return job.Event.ControlAction != nil && (job.Event.ControlAction.Action == "question_answer" || job.Event.ControlAction.Action == "question_decline" || job.Event.ControlAction.Action == "control_agent_dispatch")
}
