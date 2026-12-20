package sessiontools

import (
	"encoding/json"
	"testing"

	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func TestQuestionResultMapsTerminalStates(t *testing.T) {
	for _, tc := range []struct {
		name, state, action string
	}{
		{"accept", userquestionv1.StateAnswered, userquestionv1.ActionAccept},
		{"decline", userquestionv1.StateDeclined, userquestionv1.ActionDecline},
		{"cancel", userquestionv1.StateCancelled, userquestionv1.ActionCancel},
		{"timed out compatibility", userquestionv1.StateTimedOut, "timed_out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := QuestionResult(userquestionv1.Question{
				ID: "question-1", State: tc.state, WaitReason: "user closed the prompt",
				Answers: json.RawMessage(`{"target":"platform"}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				QuestionID string         `json:"questionId"`
				Action     string         `json:"action"`
				Reason     string         `json:"reason"`
				Answers    map[string]any `json:"answers"`
			}
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			if result.QuestionID != "question-1" || result.Action != tc.action || result.Reason != "user closed the prompt" || result.Answers["target"] != "platform" {
				t.Fatalf("result=%s decoded=%+v", raw, result)
			}
		})
	}
}
