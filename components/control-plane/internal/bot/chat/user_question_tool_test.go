package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type questionWaitFailureStore struct {
	workspaceagent.LocalUserQuestionStore

	failure                        error
	heartbeatCalls, interruptCalls int
	question                       uq.Question
}

func (s *questionWaitFailureStore) HeartbeatUserQuestion(context.Context, string, string, string, uq.HeartbeatRequest) (uq.Question, error) {
	s.heartbeatCalls++
	return s.question, s.failure
}
func (s *questionWaitFailureStore) GetUserQuestion(context.Context, string, string, string, string) (uq.Question, error) {
	return s.question, s.failure
}
func (s *questionWaitFailureStore) InterruptUserQuestion(ctx context.Context, _, _, _ string, _ uq.InterruptRequest) (uq.Question, error) {
	s.interruptCalls++
	return s.question, ctx.Err()
}

func TestQuestionRefreshChecksAuthorizationAndHeartbeat(t *testing.T) {
	revoked := errors.New("revoked")
	store := &questionWaitFailureStore{question: uq.Question{ID: "question"}}
	waiter := workspaceagent.LocalQuestionWaiterForTest(workspaceagent.TestLocalQuestionWaiter{Store: store})
	past := time.Now().Add(-time.Second)
	question, next, err := waiter.RefreshForTest(t.Context(), "question", past)
	if err != nil || question.ID != "question" || !next.After(past) || store.heartbeatCalls != 1 {
		t.Fatalf("heartbeat refresh: %+v %v", question, err)
	}
	store.failure = revoked
	if _, _, err = waiter.RefreshForTest(t.Context(), "question", past); !errors.Is(err, revoked) {
		t.Fatalf("heartbeat failure: %v", err)
	}
	(*waiter.AuthorizePtrForTest()) = func(context.Context) error { return revoked }
	if _, _, err = waiter.RefreshForTest(t.Context(), "question", past); !errors.Is(err, revoked) || store.heartbeatCalls != 2 {
		t.Fatalf("authorization failure: %v", err)
	}
}

func TestQuestionCancellationStillCleansUpWait(t *testing.T) {
	store := &questionWaitFailureStore{}
	waiter := workspaceagent.LocalQuestionWaiterForTest(workspaceagent.TestLocalQuestionWaiter{Store: store})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := waiter.WaitForTest(ctx, uq.Question{State: uq.StatePending}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	waiter.InterruptForTest(ctx, "question")
	if store.interruptCalls != 1 {
		t.Fatal("cancelled wait was not interrupted")
	}
	if _, err := waiter.WaitForTest(t.Context(), uq.Question{WaitState: uq.WaitInterrupted}); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatal(err)
	}
}

func TestQuestionResultKeepsDeclineTimeoutAndReason(t *testing.T) {
	for _, state := range []string{uq.StateDeclined, uq.StateTimedOut} {
		raw, err := workspaceagent.LocalQuestionResult(uq.Question{ID: "question", State: state, WaitReason: "closed", Answers: json.RawMessage(`{"target":"platform"}`)})
		if err != nil {
			t.Fatal(err)
		}
		var value map[string]any
		if json.Unmarshal(raw, &value) != nil || value["reason"] != "closed" || value["answers"] == nil {
			t.Fatalf("result: %s", raw)
		}
		if state == uq.StateTimedOut && value["action"] != "timed_out" {
			t.Fatalf("timeout: %s", raw)
		}
	}
}
