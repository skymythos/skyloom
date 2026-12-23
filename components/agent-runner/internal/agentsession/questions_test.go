package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type questionStoreProbe struct {
	mu          sync.Mutex
	question    uq.Question
	created     chan struct{}
	returned    bool
	interrupted bool
}

func (s *questionStoreProbe) CreateQuestion(_ context.Context, in uq.CreateRequest) (uq.Question, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.ExpiresAt != nil {
		return uq.Question{}, errors.New("user question must not expire")
	}
	if s.question.State != uq.StateAnswered || s.question.WaitState != uq.WaitReturned || s.question.DeliveryState != uq.DeliveryAccepted {
		s.question = uq.Question{ID: in.QuestionID, WorkspaceID: in.WorkspaceID, ConversationID: in.ConversationID, TurnID: in.TurnID, State: uq.StatePending, WaitState: uq.WaitWaiting, Schema: in.Schema}
	}
	close(s.created)
	return s.question, nil
}
func (s *questionStoreProbe) GetQuestion(context.Context, string, string, string) (uq.Question, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.question, nil
}
func (s *questionStoreProbe) MarkQuestionReturned(context.Context, string, string, uq.ReturnRequest) (uq.Question, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.returned = true
	return s.question, nil
}
func (s *questionStoreProbe) InterruptQuestion(context.Context, string, string, uq.InterruptRequest) (uq.Question, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interrupted = true
	return s.question, nil
}
func (s *questionStoreProbe) HeartbeatQuestion(context.Context, string, string, uq.HeartbeatRequest) (uq.Question, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.question, nil
}
func questionTestClient(ctx context.Context, s *questionStoreProbe) *client {
	return &client{runtime: &runtime{questions: s, questionNamespace: "instance", workspaceID: "ws", conversationID: "conv", sessionID: "native-1", exited: make(chan struct{}), current: &activeTurn{id: "turn", ctx: ctx, actionMode: "automatic"}}}
}
func questionRequest(session string) json.RawMessage {
	return json.RawMessage(`{"rpcId":123,"params":{"mode":"form","sessionId":"` + session + `","toolCallId":"tool","message":"选择方案","requestedSchema":{"type":"object","properties":{"choice":{"type":"string","enum":["A","B"]}},"required":["choice"]}}}`)
}

func TestQuestionWaitsEvenInAutomaticModeAndReturnsStructuredAnswer(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	s := &questionStoreProbe{created: make(chan struct{})}
	c := questionTestClient(ctx, s)
	result := make(chan any, 1)
	errCh := make(chan error, 1)
	go func() {
		r, e := c.HandleExtensionMethod(ctx, "_fusion/elicitation/create", questionRequest("native-1"))
		result <- r
		errCh <- e
	}()
	select {
	case <-s.created:
	case <-ctx.Done():
		t.Fatal("question not created")
	}
	select {
	case <-result:
		t.Fatal("automatically answered without user")
	default:
	}
	s.mu.Lock()
	s.question.State = uq.StateAnswered
	s.question.Answers = json.RawMessage(`{"choice":"B"}`)
	s.mu.Unlock()
	select {
	case r := <-result:
		if e := <-errCh; e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(r)
		if !strings.Contains(string(b), `"choice":"B"`) || !strings.Contains(string(b), `"action":"accept"`) {
			t.Fatalf("answer %s", b)
		}
	case <-ctx.Done():
		t.Fatal("answer not returned")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.returned || s.interrupted {
		t.Fatal("wrong wait outcome")
	}
}

func TestQuestionReturnsReusedDeliveredAnswerWithoutTouchingOldWait(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	s := &questionStoreProbe{
		created:  make(chan struct{}),
		question: uq.Question{ID: "old-question", WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", State: uq.StateAnswered, WaitState: uq.WaitReturned, DeliveryState: uq.DeliveryAccepted, WaitOwnerInstance: "old-instance", Answers: json.RawMessage(`{"choice":"B"}`)},
	}
	r, err := questionTestClient(ctx, s).HandleExtensionMethod(ctx, "_fusion/elicitation/create", questionRequest("native-1"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	if !strings.Contains(string(b), `"choice":"B"`) || !strings.Contains(string(b), `"questionId":"old-question"`) {
		t.Fatalf("answer %s", b)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.returned || s.interrupted {
		t.Fatal("reused wait was mutated")
	}
}
func TestQuestionRejectsForeignScopeAndInterruptsOriginalWait(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	s := &questionStoreProbe{created: make(chan struct{})}
	c := questionTestClient(ctx, s)
	if _, e := c.HandleExtensionMethod(ctx, "_fusion/elicitation/create", questionRequest("foreign")); e == nil {
		t.Fatal("accepted foreign session")
	}
	done := make(chan error, 1)
	go func() {
		_, e := c.HandleExtensionMethod(ctx, "_fusion/elicitation/create", questionRequest("native-1"))
		done <- e
	}()
	<-s.created
	cancel()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("interrupt lost")
		}
	case <-time.After(time.Second):
		t.Fatal("wait not cancelled")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.interrupted || s.returned || s.question.State != uq.StatePending {
		t.Fatal("question should remain pending after wait interruption")
	}
}
