package workspaceagent_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func TestResumedNativePlanUsesAcceptedQuestionBindingAndLatestVisiblePlan(t *testing.T) {
	now := time.Date(2026, time.September, 11, 9, 0, 0, 0, time.UTC)
	accepted, _ := json.Marshal(struct {
		Status           string                           `json:"status"`
		QuestionResponse *workspaceagent.QuestionResponse `json:"questionResponse,omitempty"`
	}{Status: "queued", QuestionResponse: &workspaceagent.QuestionResponse{TurnID: "source", QuestionID: "question-1", Action: workspaceagent.QuestionResponseAccept, Answer: "继续"}})
	question, _ := json.Marshal(agentruntime.NativeQuestion{ID: "question-1", Message: "是否继续？"})
	firstPlan := json.RawMessage(`{"entries":[{"id":"step-1","content":"准备","status":"in_progress","priority":"high"}]}`)
	latestPlan := json.RawMessage(`{"entries":[{"id":"step-1","content":"准备","status":"completed","priority":"high"},{"content":"验证","status":"pending","priority":"medium"}]}`)
	detail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "conversation"},
		Turns:        []workspaceagent.Turn{{ID: "source", ConversationID: "conversation", Status: workspaceagent.TurnSucceeded}, {ID: "answer", ConversationID: "conversation"}},
		Events: []workspaceagent.Event{
			{Cursor: 1, TurnID: "source", Type: workspaceagent.EventPlanUpdated, Data: firstPlan, OccurredAt: now},
			{Cursor: 2, TurnID: "source", Type: workspaceagent.EventQuestionRequested, Data: question, OccurredAt: now.Add(time.Second)},
			{Cursor: 3, TurnID: "source", Type: workspaceagent.EventPlanUpdated, Data: latestPlan, OccurredAt: now.Add(2 * time.Second)},
			{Cursor: 4, TurnID: "answer", Type: workspaceagent.EventTurnAccepted, Data: accepted, OccurredAt: now.Add(3 * time.Second)},
		},
	}
	got := workspaceagent.ResumedNativePlan(detail, detail.Turns[1])
	if len(got) != 2 || got[0].ID != "step-1" || got[0].Status != "completed" || got[1].ID != "" || got[1].Content != "验证" {
		t.Fatalf("resumed plan = %#v", got)
	}
	got[0].Content = "mutated"
	if again := workspaceagent.ResumedNativePlan(detail, detail.Turns[1]); again[0].Content != "准备" {
		t.Fatalf("result must be a copy: %#v", again)
	}
}

func TestResumedNativePlanRejectsUnboundOrInvisibleSources(t *testing.T) {
	now := time.Date(2026, time.September, 11, 9, 0, 0, 0, time.UTC)
	validPlan := json.RawMessage(`{"entries":[{"content":"验证","status":"pending","priority":"high"}]}`)
	question, _ := json.Marshal(agentruntime.NativeQuestion{ID: "question-1", Message: "继续？"})
	response := func(action workspaceagent.QuestionResponseAction) json.RawMessage {
		value, _ := json.Marshal(struct {
			Status           string                           `json:"status"`
			QuestionResponse *workspaceagent.QuestionResponse `json:"questionResponse,omitempty"`
		}{Status: "queued", QuestionResponse: &workspaceagent.QuestionResponse{TurnID: "source", QuestionID: "question-1", Action: action, Answer: map[workspaceagent.QuestionResponseAction]string{workspaceagent.QuestionResponseAccept: "yes"}[action]}})
		return value
	}
	base := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "conversation"}, Turns: []workspaceagent.Turn{{ID: "source", ConversationID: "conversation", Status: workspaceagent.TurnSucceeded}, {ID: "answer", ConversationID: "conversation"}}, Events: []workspaceagent.Event{{TurnID: "source", Type: workspaceagent.EventQuestionRequested, Data: question, OccurredAt: now}, {TurnID: "source", Type: workspaceagent.EventPlanUpdated, Data: validPlan, OccurredAt: now.Add(time.Second)}}}
	for _, test := range []struct {
		name   string
		mutate func(*workspaceagent.ConversationDetail)
	}{
		{name: "普通新消息没有接受事件", mutate: func(*workspaceagent.ConversationDetail) {}},
		{name: "拒绝", mutate: func(detail *workspaceagent.ConversationDetail) {
			detail.Events = append(detail.Events, workspaceagent.Event{TurnID: "answer", Type: workspaceagent.EventTurnAccepted, Data: response(workspaceagent.QuestionResponseDecline), OccurredAt: now.Add(2 * time.Second)})
		}},
		{name: "取消", mutate: func(detail *workspaceagent.ConversationDetail) {
			detail.Events = append(detail.Events, workspaceagent.Event{TurnID: "answer", Type: workspaceagent.EventTurnAccepted, Data: response(workspaceagent.QuestionResponseCancel), OccurredAt: now.Add(2 * time.Second)})
		}},
		{name: "未关联问题", mutate: func(detail *workspaceagent.ConversationDetail) {
			detail.Events = append(detail.Events, workspaceagent.Event{TurnID: "answer", Type: workspaceagent.EventTurnAccepted, Data: json.RawMessage(`{"status":"queued","questionResponse":{"turnId":"source","questionId":"other","action":"accept","answer":"yes"}}`), OccurredAt: now.Add(2 * time.Second)})
		}},
		{name: "上下文边界前计划", mutate: func(detail *workspaceagent.ConversationDetail) {
			reset := now.Add(2 * time.Second)
			detail.Conversation.ContextStartAt = &reset
			detail.Events = append(detail.Events, workspaceagent.Event{TurnID: "answer", Type: workspaceagent.EventTurnAccepted, Data: response(workspaceagent.QuestionResponseAccept), OccurredAt: now.Add(3 * time.Second)})
		}},
		{name: "其他会话 Turn", mutate: func(detail *workspaceagent.ConversationDetail) {
			detail.Turns[0].ConversationID = "other"
			detail.Events = append(detail.Events, workspaceagent.Event{TurnID: "answer", Type: workspaceagent.EventTurnAccepted, Data: response(workspaceagent.QuestionResponseAccept), OccurredAt: now.Add(2 * time.Second)})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			detail := base
			detail.Turns = append([]workspaceagent.Turn(nil), base.Turns...)
			detail.Events = append([]workspaceagent.Event(nil), base.Events...)
			test.mutate(&detail)
			if got := workspaceagent.ResumedNativePlan(detail, detail.Turns[1]); got != nil {
				t.Fatalf("unexpected resumed plan: %#v", got)
			}
		})
	}
}

func TestResumedNativePlanRejectsMissingOrInvalidSourcePlan(t *testing.T) {
	now := time.Date(2026, time.September, 11, 9, 0, 0, 0, time.UTC)
	accepted := json.RawMessage(`{"status":"queued","questionResponse":{"turnId":"source","questionId":"question-1","action":"accept","answer":"yes"}}`)
	question := json.RawMessage(`{"id":"question-1","message":"继续？"}`)
	base := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "conversation"}, Turns: []workspaceagent.Turn{{ID: "source", ConversationID: "conversation", Status: workspaceagent.TurnSucceeded}, {ID: "answer", ConversationID: "conversation"}}, Events: []workspaceagent.Event{{TurnID: "source", Type: workspaceagent.EventQuestionRequested, Data: question, OccurredAt: now}, {TurnID: "answer", Type: workspaceagent.EventTurnAccepted, Data: accepted, OccurredAt: now.Add(time.Second)}}}
	for _, test := range []struct {
		name string
		data json.RawMessage
	}{
		{name: "没有计划"},
		{name: "无效计划", data: json.RawMessage(`{"entries":[{"content":"","status":"pending","priority":"high"}]}`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			detail := base
			detail.Events = append([]workspaceagent.Event(nil), base.Events...)
			if test.data != nil {
				detail.Events = append(detail.Events, workspaceagent.Event{TurnID: "source", Type: workspaceagent.EventPlanUpdated, Data: test.data, OccurredAt: now.Add(time.Millisecond)})
			}
			if got := workspaceagent.ResumedNativePlan(detail, detail.Turns[1]); got != nil {
				t.Fatalf("unexpected resumed plan: %#v", got)
			}
		})
	}
}
