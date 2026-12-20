package application

import (
	"encoding/json"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	question "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func TestConversationLearningUsesLatestPersistedConfirmation(t *testing.T) {
	t.Parallel()
	event := func(state, decision string, revision uint64) chat.Event {
		answers, _ := json.Marshal(map[string]string{"decision": decision})
		raw, _ := json.Marshal(question.Question{ID: "q", TurnID: "turn", State: state, WaitState: question.WaitReturned, DeliveryState: question.DeliveryAccepted, Revision: revision, Answers: answers})
		return chat.Event{TurnID: "turn", Type: "question.updated", Data: raw}
	}
	for _, tc := range []struct {
		name    string
		events  []chat.Event
		blocked bool
	}{
		{"no questions", nil, false},
		{"confirmed", []chat.Event{event(question.StateAnswered, "confirm", 2), event(question.StatePending, "", 1)}, false},
		{"cancelled", []chat.Event{event(question.StateAnswered, "confirm", 1), event(question.StateCancelled, "", 2)}, true},
		{"declined", []chat.Event{event(question.StateDeclined, "", 2)}, true},
		{"cancel answer", []chat.Event{event(question.StateAnswered, "cancel", 2)}, true},
		{"pending", []chat.Event{event(question.StatePending, "", 1)}, true},
		{"malformed", []chat.Event{{TurnID: "turn", Type: "question.updated", Data: json.RawMessage(`{}`)}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := conversationHasUnconfirmedQuestions(chat.ConversationDetail{Events: tc.events}, "turn"); got != tc.blocked {
				t.Fatalf("learning blocked=%v want %v", got, tc.blocked)
			}
		})
	}
	if conversationHasUnconfirmedQuestions(chat.ConversationDetail{Events: []chat.Event{event(question.StateCancelled, "", 2)}}, "another-turn") {
		t.Fatal("another turn's cancellation blocked this source")
	}
}

func TestConversationLearningAcknowledgesCancelledTurnWithoutDistillation(t *testing.T) {
	t.Parallel()
	local := &learningLocalFake{source: api.LearningSource{WorkspaceID: "ws", ConversationID: "c", TurnID: "t"}}
	memory := &learningMemoryFake{}
	history := &learningChatFake{detail: chat.ConversationDetail{Conversation: chat.Conversation{ID: "c", UserID: "u", WorkspaceID: "ws", Type: chat.ConversationTypeAgentSession}, Events: []chat.Event{{TurnID: "t", Type: "question.updated", Data: json.RawMessage(`{"id":"q","turnId":"t","state":"cancelled","revision":2}`)}}}}
	learner := conversationLearning{local: local, chat: history, principals: &learningPrincipalsFake{p: iam.Principal{SubjectID: "u", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}, memory: memory}
	if err := learner.reconcile(t.Context(), "u"); err != nil || local.acks != 1 || memory.request.IdempotencyKey != "" {
		t.Fatalf("cancelled source was learned or retried: %v acks=%d request=%+v", err, local.acks, memory.request)
	}
}

func TestHostedLearningDoesNotRetryCancelledConfirmation(t *testing.T) {
	t.Parallel()
	history := &learningChatFake{detail: chat.ConversationDetail{Conversation: chat.Conversation{ID: "c", UserID: "u", WorkspaceID: "ws", Type: chat.ConversationTypeAssistantChat}, Turns: []chat.Turn{{ID: "t", Status: chat.TurnSucceeded}}, Events: []chat.Event{{TurnID: "t", Type: "question.updated", Data: json.RawMessage(`{"id":"q","turnId":"t","state":"cancelled","revision":2}`)}}}}
	learner := conversationLearning{chat: history, principals: &learningPrincipalsFake{p: iam.Principal{SubjectID: "u", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}}
	if err := learner.captureHostedReference(t.Context(), chat.HostedLearningReference{UserID: "u", WorkspaceID: "ws", ConversationID: "c", TurnID: "t"}); err != nil {
		t.Fatalf("cancelled source would retry: %v", err)
	}
}
