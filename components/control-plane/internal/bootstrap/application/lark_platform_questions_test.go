package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	questions "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type platformQuestionRuntimeStub struct {
	questions        []questions.Question
	response         questions.RespondRequest
	delivery         workspaceagent.DeliverUserQuestionRequest
	responded        int
	delivered        int
	deliveryFailures int
}

func (stub *platformQuestionRuntimeStub) ListUserQuestions(context.Context, iam.Principal, string, string) ([]questions.Question, error) {
	return append([]questions.Question(nil), stub.questions...), nil
}

func (stub *platformQuestionRuntimeStub) RespondUserQuestion(_ context.Context, _ iam.Principal, _, _ string, request questions.RespondRequest) (questions.Question, error) {
	stub.response = request
	stub.responded++
	for i := range stub.questions {
		question := &stub.questions[i]
		if question.ID == request.QuestionID {
			if question.State != questions.StatePending {
				return *question, nil
			}
			question.Revision++
			question.State = questions.StateAnswered
			if request.Action == questions.ActionDecline {
				question.State = questions.StateDeclined
			}
			return *question, nil
		}
	}
	return questions.Question{}, conversation.ErrNotFound
}

func (stub *platformQuestionRuntimeStub) DeliverUserQuestion(_ context.Context, _ iam.Principal, request workspaceagent.DeliverUserQuestionRequest) (questions.Question, error) {
	stub.delivery = request
	stub.delivered++
	if stub.deliveryFailures > 0 {
		stub.deliveryFailures--
		return questions.Question{}, errors.New("delivery unavailable")
	}
	for i := range stub.questions {
		if stub.questions[i].ID == request.QuestionID {
			stub.questions[i].DeliveryState = questions.DeliveryAccepted
			stub.questions[i].DeliveryTurnID = "continuation-turn"
			return stub.questions[i], nil
		}
	}
	return questions.Question{}, conversation.ErrNotFound
}

func platformQuestionFixture() (iam.Principal, botchannel.Execution) {
	return iam.Principal{SubjectID: "user"}, botchannel.Execution{Kind: "workspace-turn", ID: "turn", WorkspaceID: "workspace", ConversationID: "conversation"}
}

func TestPlatformQuestionsKeepEveryMemberAndTerminalState(t *testing.T) {
	t.Parallel()
	principal, execution := platformQuestionFixture()
	schemaA := json.RawMessage(`{"type":"object","properties":{"choice":{"type":"string","enum":["a","b"]}},"required":["choice"]}`)
	schemaB := json.RawMessage(`{"type":"object","properties":{"files":{"type":"array","items":{"type":"string"}}},"required":["files"]}`)
	stub := &platformQuestionRuntimeStub{questions: []questions.Question{
		{ID: "b", ParentTurnID: "turn", MemberID: "member-b", State: questions.StatePending, Revision: 5, Schema: schemaB, CreatedAt: time.Unix(2, 0)},
		{ID: "other", TurnID: "other-turn", State: questions.StatePending},
		{ID: "a", TurnID: "turn", MemberID: "member-a", State: questions.StatePending, Revision: 3, Schema: schemaA, CreatedAt: time.Unix(1, 0)},
		{ID: "answered", TurnID: "turn", State: questions.StateAnswered, Revision: 9, CreatedAt: time.Unix(3, 0)},
	}}
	got, err := listPlatformUserQuestions(t.Context(), stub, principal, execution)
	if err != nil || len(got) != 3 || got[0].ID != "a" || got[0].MemberID != "member-a" || got[0].Revision != 3 || string(got[0].Schema) != string(schemaA) || got[1].ID != "b" || got[1].MemberID != "member-b" || got[1].Revision != 5 || string(got[1].Schema) != string(schemaB) || got[2].ID != "answered" || got[2].State != questions.StateAnswered || got[2].Revision != 9 {
		t.Fatalf("questions = %#v, %v", got, err)
	}
}

func TestPlatformQuestionAnswerNormalizesAndResumesInterruptedTurn(t *testing.T) {
	t.Parallel()
	principal, execution := platformQuestionFixture()
	stub := &platformQuestionRuntimeStub{questions: []questions.Question{{ID: "q", TurnID: "turn", State: questions.StatePending, WaitState: questions.WaitInterrupted, Revision: 7, Schema: json.RawMessage(`{"type":"object","properties":{"count":{"type":"integer","minimum":1}},"required":["count"]}`)}}}
	if _, err := respondPlatformUserQuestion(t.Context(), stub, principal, execution, "q", 7, questions.ActionAccept, json.RawMessage(`{"count":"bad"}`), "operation"); !errors.Is(err, conversation.ErrInvalid) || stub.responded != 0 {
		t.Fatalf("invalid answer consumed question: %v, calls=%d", err, stub.responded)
	}
	if _, err := respondPlatformUserQuestion(t.Context(), stub, principal, execution, "q", 6, questions.ActionAccept, json.RawMessage(`{"count":"3"}`), "operation"); !errors.Is(err, conversation.ErrConflict) || stub.responded != 0 {
		t.Fatalf("stale revision consumed question: %v, calls=%d", err, stub.responded)
	}
	got, err := respondPlatformUserQuestion(t.Context(), stub, principal, execution, "q", 7, questions.ActionAccept, json.RawMessage(`{"count":"3"}`), "operation")
	if err != nil || got.DeliveryTurnID != "continuation-turn" || string(stub.response.Answers) != `{"count":3}` || stub.response.IdempotencyKey != "operation" || stub.delivery.ExpectedRevision != 8 || stub.delivery.IdempotencyKey != "operation:deliver" || stub.delivered != 1 {
		t.Fatalf("answered=%#v response=%#v delivery=%#v err=%v", got, stub.response, stub.delivery, err)
	}
}

func TestPlatformQuestionDeclineDoesNotInventAnswerOrContinuation(t *testing.T) {
	t.Parallel()
	principal, execution := platformQuestionFixture()
	stub := &platformQuestionRuntimeStub{questions: []questions.Question{{ID: "q", ParentTurnID: "turn", State: questions.StatePending, WaitState: questions.WaitWaiting, Revision: 2}}}
	got, err := respondPlatformUserQuestion(t.Context(), stub, principal, execution, "q", 2, questions.ActionDecline, nil, "decline-op")
	if err != nil || got.State != questions.StateDeclined || len(stub.response.Answers) != 0 || stub.delivered != 0 {
		t.Fatalf("declined=%#v response=%#v delivered=%d err=%v", got, stub.response, stub.delivered, err)
	}
}

func TestPlatformQuestionRejectsOtherTurnWithoutResponding(t *testing.T) {
	t.Parallel()
	principal, execution := platformQuestionFixture()
	stub := &platformQuestionRuntimeStub{questions: []questions.Question{{ID: "q", TurnID: "other-turn", State: questions.StatePending, Revision: 2}}}
	_, err := respondPlatformUserQuestion(t.Context(), stub, principal, execution, "q", 2, questions.ActionDecline, nil, "decline-op")
	if !errors.Is(err, conversation.ErrNotFound) || stub.responded != 0 || stub.delivered != 0 {
		t.Fatalf("foreign turn response: err=%v responded=%d delivered=%d", err, stub.responded, stub.delivered)
	}
}

func TestPlatformQuestionNormalizesMultiSelectAnswer(t *testing.T) {
	t.Parallel()
	principal, execution := platformQuestionFixture()
	stub := &platformQuestionRuntimeStub{questions: []questions.Question{{ID: "q", ParentTurnID: "turn", State: questions.StatePending, WaitState: questions.WaitWaiting, Revision: 3, Schema: json.RawMessage(`{"type":"object","properties":{"choices":{"type":"array","items":{"type":"string","enum":["a","b"]}}},"required":["choices"]}`)}}}
	_, err := respondPlatformUserQuestion(t.Context(), stub, principal, execution, "q", 3, questions.ActionAccept, json.RawMessage(`{"choices":"[\"a\",\"b\"]"}`), "select-op")
	if err != nil || string(stub.response.Answers) != `{"choices":["a","b"]}` || stub.delivered != 0 {
		t.Fatalf("multi-select response = %#v, delivered=%d, err=%v", stub.response, stub.delivered, err)
	}
}

func TestPlatformQuestionRetriesDeliveryAfterAnswerWasSaved(t *testing.T) {
	t.Parallel()
	principal, execution := platformQuestionFixture()
	stub := &platformQuestionRuntimeStub{questions: []questions.Question{{ID: "q", TurnID: "turn", State: questions.StatePending, WaitState: questions.WaitInterrupted, DeliveryState: questions.DeliveryPending, Revision: 4, Schema: json.RawMessage(`{"type":"object","properties":{"choice":{"type":"string","enum":["a"]}},"required":["choice"]}`)}}, deliveryFailures: 1}
	answer := json.RawMessage(`{"choice":"a"}`)
	if _, err := respondPlatformUserQuestion(t.Context(), stub, principal, execution, "q", 4, questions.ActionAccept, answer, "retry-op"); err == nil {
		t.Fatal("first delivery should fail after durable answer")
	}
	if stub.questions[0].State != questions.StateAnswered || stub.questions[0].Revision != 5 {
		t.Fatalf("answer was not saved: %#v", stub.questions[0])
	}
	got, err := respondPlatformUserQuestion(t.Context(), stub, principal, execution, "q", 4, questions.ActionAccept, answer, "retry-op")
	if err != nil || got.DeliveryTurnID != "continuation-turn" || stub.responded != 2 || stub.delivered != 2 || stub.delivery.ExpectedRevision != 5 {
		t.Fatalf("retried delivery: question=%#v response calls=%d delivery calls=%d delivery=%#v err=%v", got, stub.responded, stub.delivered, stub.delivery, err)
	}
}
