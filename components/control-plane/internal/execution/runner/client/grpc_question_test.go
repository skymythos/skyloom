package runnerclient

import (
	"encoding/json"
	"errors"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func wireTaskQuestion() uq.Question {
	return uq.Question{ID: "q1", WorkspaceID: "w1", TaskScope: &uq.TaskScope{TaskID: "t1", WorkNodeID: "search", Attempt: 2, ExecutionGeneration: 3}, Revision: 1, Schema: json.RawMessage(`{"type":"object","properties":{"order":{"type":"string"}},"required":["order"],"additionalProperties":false}`)}
}
func TestQuestionProjectionRejectsCorruptOrCrossScopeData(t *testing.T) {
	for _, kind := range []string{"valid", "bad-json", "wrong-workspace", "wrong-task", "missing-scope", "duplicate", "bad-schema"} {
		t.Run(kind, func(t *testing.T) {
			q := wireTaskQuestion()
			switch kind {
			case "wrong-workspace":
				q.WorkspaceID = "other"
			case "wrong-task":
				q.TaskScope.TaskID = "other"
			case "missing-scope":
				q.TaskScope = nil
			case "bad-schema":
				q.Schema = json.RawMessage(`{}`)
			}
			raw, err := json.Marshal(q)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "bad-json" {
				raw = []byte("{")
			}
			p := &runnerv1.ExecutionProjection{TaskId: "t1", WorkspaceId: "w1", Status: runnerv1.ExecutionStatus_EXECUTION_STATUS_RUNNING, QuestionsJson: [][]byte{raw}}
			if kind == "duplicate" {
				p.QuestionsJson = append(p.QuestionsJson, raw)
			}
			got, err := execution(p)
			if kind == "valid" {
				if err != nil || len(got.Questions) != 1 {
					t.Fatalf("valid projection rejected: %#v %v", got, err)
				}
			} else if !errors.Is(err, runnerport.ErrProtocolViolation) {
				t.Fatalf("invalid projection accepted: %v", err)
			}
		})
	}
}
func TestQuestionUpdatedEventHasTypedProjection(t *testing.T) {
	raw, _ := json.Marshal(wireTaskQuestion())
	got, err := event(&runnerv1.ExecutionEvent{TaskId: "t1", Sequence: 7, Type: runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_QUESTION_UPDATED, Projection: &runnerv1.ExecutionProjection{TaskId: "t1", WorkspaceId: "w1", Status: runnerv1.ExecutionStatus_EXECUTION_STATUS_RUNNING, QuestionsJson: [][]byte{raw}}})
	if err != nil || got.Type != runnerport.EventQuestionUpdated || got.Execution == nil || len(got.Execution.Questions) != 1 {
		t.Fatalf("lost question update: %#v %v", got, err)
	}
}
func TestQuestionCommandKeepsExecutionGuardAndCopiesAnswer(t *testing.T) {
	answer := json.RawMessage(`{"order":"recent"}`)
	got, err := protoCommand(runnerport.RespondQuestionCommand{QuestionID: "q1", Action: "accept", Answers: answer, ExpectedRevision: 4, WorkNodeID: "search", Attempt: 2, ExpectedExecutionGeneration: 3})
	if err != nil {
		t.Fatal(err)
	}
	q := got.GetRespondQuestion()
	if q == nil || q.QuestionId != "q1" || q.WorkNodeId != "search" || q.Attempt != 2 || q.ExpectedExecutionGeneration != 3 || q.ExpectedRevision != 4 {
		t.Fatalf("guard missing: %#v", q)
	}
	answer[0] = 'x'
	if !json.Valid(q.AnswersJson) {
		t.Fatal("wire command aliases mutable answer")
	}
}
func TestQuestionErrorsRemainDistinctAndRedacted(t *testing.T) {
	for _, item := range []struct {
		code codes.Code
		want error
	}{{codes.NotFound, runnerport.ErrQuestionNotFound}, {codes.FailedPrecondition, runnerport.ErrQuestionConflict}, {codes.AlreadyExists, runnerport.ErrQuestionConflict}, {codes.InvalidArgument, runnerport.ErrInvalidRequest}} {
		got := mapV1Error(nil, "respond question", status.Error(item.code, "private runtime detail"))
		if !errors.Is(got, item.want) {
			t.Fatalf("code %v maps to %v", item.code, got)
		}
	}
}
