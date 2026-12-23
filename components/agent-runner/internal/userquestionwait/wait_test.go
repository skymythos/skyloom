package userquestionwait

import (
	"context"
	"encoding/json"
	"testing"

	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type reusedAnswerStore struct {
	question    uq.Question
	returned    bool
	interrupted bool
	heartbeat   bool
}

func (s *reusedAnswerStore) CreateQuestion(context.Context, uq.CreateRequest) (uq.Question, error) {
	return s.question, nil
}
func (s *reusedAnswerStore) GetQuestion(context.Context, string, string, string) (uq.Question, error) {
	return s.question, nil
}
func (s *reusedAnswerStore) ListQuestions(context.Context, string, string) ([]uq.Question, error) {
	return nil, nil
}
func (s *reusedAnswerStore) RespondQuestion(context.Context, string, string, uq.RespondRequest) (uq.Question, error) {
	return s.question, nil
}
func (s *reusedAnswerStore) MarkQuestionReturned(context.Context, string, string, uq.ReturnRequest) (uq.Question, error) {
	s.returned = true
	return s.question, nil
}
func (s *reusedAnswerStore) InterruptQuestion(context.Context, string, string, uq.InterruptRequest) (uq.Question, error) {
	s.interrupted = true
	return s.question, nil
}
func (s *reusedAnswerStore) HeartbeatQuestion(context.Context, string, string, uq.HeartbeatRequest) (uq.Question, error) {
	s.heartbeat = true
	return s.question, nil
}
func (s *reusedAnswerStore) DeliverQuestion(context.Context, string, string, uq.DeliverRequest) (uq.Question, error) {
	return s.question, nil
}

func TestAwaitReturnsReusedDeliveredAnswerWithoutOwningOldWait(t *testing.T) {
	store := &reusedAnswerStore{question: uq.Question{ID: "old-question", WorkspaceID: "workspace", ConversationID: "conversation", State: uq.StateAnswered, WaitState: uq.WaitReturned, DeliveryState: uq.DeliveryAccepted, WaitOwnerInstance: "old-owner", Answers: json.RawMessage(`{"choice":"a"}`)}}
	got, err := Await(t.Context(), store, uq.CreateRequest{WorkspaceID: "workspace", ConversationID: "conversation", WaitOwnerInstance: "new-owner"})
	if err != nil || got.ID != "old-question" {
		t.Fatalf("answer %#v %v", got, err)
	}
	if store.returned || store.interrupted || store.heartbeat {
		t.Fatalf("reused wait was mutated: %#v", store)
	}
}
