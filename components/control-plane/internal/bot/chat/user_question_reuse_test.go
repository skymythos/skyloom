package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type reusedQuestionStore struct {
	workspaceagent.LocalUserQuestionStore

	question uq.Question
	returns  int
}

func (s *reusedQuestionStore) CreateUserQuestion(context.Context, string, uq.CreateRequest) (uq.Question, error) {
	return s.question, nil
}
func (s *reusedQuestionStore) ReturnUserQuestion(context.Context, string, string, string, uq.ReturnRequest) (uq.Question, error) {
	s.returns++
	return s.question, nil
}

func TestAskUserReusesDeliveredAnswerWithoutTakingOldWaitOwnership(t *testing.T) {
	store := &reusedQuestionStore{question: uq.Question{ID: "original-question", State: uq.StateAnswered, WaitState: uq.WaitReturned, DeliveryState: uq.DeliveryAccepted, WaitOwnerInstance: "old-waiter", Answers: json.RawMessage(`{"repo":"repo-a"}`)}}
	tools, err := workspaceagent.NewLocalAskUserTool(store, "user", "conversation", "turn", "new-waiter", nil)
	if err != nil {
		t.Fatal(err)
	}
	output, err := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: "workspace", TurnID: "turn", Name: workspaceagent.NativeAskUserTool, SourceCallID: "new-call", Arguments: json.RawMessage(`{"message":"仓库？","schema":{"type":"object","properties":{"repo":{"type":"string"}},"required":["repo"]}}`)})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Action     string
		QuestionID string
		Answers    map[string]string
	}
	if err = json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	if result.Action != "accept" || result.QuestionID != "original-question" || result.Answers["repo"] != "repo-a" || store.returns != 0 {
		t.Fatalf("result=%s return calls=%d", output, store.returns)
	}
}
