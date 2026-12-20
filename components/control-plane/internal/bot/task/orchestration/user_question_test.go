package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type questionRunner struct {
	fakeRunner
	result runnerport.Execution
	err    error
	calls  int
}

func (r *questionRunner) GetExecution(context.Context, runnerport.ExecutionScope) (runnerport.Execution, error) {
	return r.result, r.err
}
func (r *questionRunner) ApplyCommand(_ context.Context, input runnerport.ApplyCommandRequest) (runnerport.Execution, error) {
	r.calls++
	r.applied = input
	return r.result, r.err
}
func workflowQuestion() uq.Question {
	return uq.Question{ID: "q1", WorkspaceID: "w1", TaskScope: &uq.TaskScope{TaskID: "t1", WorkNodeID: "search", Attempt: 2, ExecutionGeneration: 3}, Schema: json.RawMessage(`{"type":"object","properties":{"order":{"type":"string"}},"required":["order"],"additionalProperties":false}`), Answers: json.RawMessage(`{"order":"recent"}`), Revision: 2, State: uq.StateAnswered, WaitState: uq.WaitWaiting, DeliveryState: uq.DeliveryPending}
}
func questionResponse() taskcontract.TaskQuestionResponse {
	return taskcontract.TaskQuestionResponse{WorkspaceID: "w1", TaskID: "t1", RequestedByUserID: "real-user", WorkNodeID: "search", Attempt: 2, ExpectedExecutionGeneration: 3, RespondRequest: uq.RespondRequest{QuestionID: "q1", Action: uq.ActionAccept, Answers: json.RawMessage(`{"order":"recent"}`), ExpectedRevision: 1, IdempotencyKey: "answer-intent-1"}}
}
func questionManager(r *questionRunner) *Manager {
	return &Manager{routes: map[string]*route{"t1": {workspaceID: "w1", runner: r}}}
}
func TestTaskQuestionRespondPreservesIntentAndDeliveryReceipt(t *testing.T) {
	r := &questionRunner{result: runnerport.Execution{Questions: []uq.Question{workflowQuestion()}}}
	m := questionManager(r)
	got, err := m.RespondTaskQuestion(context.Background(), questionResponse())
	if err != nil {
		t.Fatal(err)
	}
	command, ok := r.applied.Command.(runnerport.RespondQuestionCommand)
	if !ok || r.applied.RequestedByUserID != "real-user" || r.applied.IdempotencyKey != "answer-intent-1" || r.applied.WorkspaceID != "w1" || r.applied.TaskID != "t1" || command.WorkNodeID != "search" || command.Attempt != 2 || command.ExpectedExecutionGeneration != 3 || command.ExpectedRevision != 1 {
		t.Fatalf("incorrect scope or intent: %#v %#v", r.applied, command)
	}
	if got.WaitState != uq.WaitWaiting || got.DeliveryState != uq.DeliveryPending {
		t.Fatalf("saved answer must not imply consumed: %#v", got)
	}
}
func TestTaskQuestionRespondRejectsWrongWorkspaceBeforeRunner(t *testing.T) {
	r := &questionRunner{}
	m := questionManager(r)
	input := questionResponse()
	input.WorkspaceID = "other"
	if _, err := m.RespondTaskQuestion(context.Background(), input); err == nil || r.calls != 0 {
		t.Fatalf("cross workspace response reached runner: %v / %d", err, r.calls)
	}
}
func TestTaskQuestionRespondRequiresMatchingReceipt(t *testing.T) {
	for _, kind := range []string{"missing", "wrong-attempt", "wrong-node", "wrong-generation"} {
		t.Run(kind, func(t *testing.T) {
			q := workflowQuestion()
			switch kind {
			case "wrong-attempt":
				q.TaskScope.Attempt++
			case "wrong-node":
				q.TaskScope.WorkNodeID = "other"
			case "wrong-generation":
				q.TaskScope.ExecutionGeneration++
			}
			r := &questionRunner{result: runnerport.Execution{Questions: []uq.Question{q}}}
			if kind == "missing" {
				r.result.Questions = nil
			}
			_, err := questionManager(r).RespondTaskQuestion(context.Background(), questionResponse())
			if !errors.Is(err, runnerport.ErrProtocolViolation) {
				t.Fatalf("unverified receipt accepted: %v", err)
			}
		})
	}
}
func TestArchivedTaskQuestionsRemainReadableButCannotResume(t *testing.T) {
	q := workflowQuestion()
	q.WaitState = uq.WaitReturned
	q.DeliveryState = uq.DeliveryAccepted
	m := &Manager{routes: map[string]*route{"t1": {workspaceID: "w1", archived: true, last: TaskSnapshot{Status: TaskCompleted, Questions: []uq.Question{q}}}}}
	got, err := m.ListTaskQuestions(context.Background(), "w1", "t1")
	if err != nil || len(got) != 1 {
		t.Fatalf("archived list: %#v %v", got, err)
	}
	got[0].TaskScope.Attempt = 99
	got[0].Answers[0] = 'x'
	again, _ := m.ListTaskQuestions(context.Background(), "w1", "t1")
	if again[0].TaskScope.Attempt != 2 || !json.Valid(again[0].Answers) {
		t.Fatal("archived snapshot was mutated by caller")
	}
	if _, err := m.RespondTaskQuestion(context.Background(), questionResponse()); !errors.Is(err, runnerport.ErrQuestionConflict) {
		t.Fatalf("archived task response: %v", err)
	}
}
func TestTaskQuestionListDoesNotHideRunnerFailure(t *testing.T) {
	r := &questionRunner{err: runnerport.ErrRemoteFailure}
	_, err := questionManager(r).ListTaskQuestions(context.Background(), "w1", "t1")
	if !errors.Is(err, runnerport.ErrRemoteFailure) {
		t.Fatalf("offline became empty success: %v", err)
	}
}
func TestQuestionEventProjectionSurvivesTaskHydration(t *testing.T) {
	q := workflowQuestion()
	event := taskEvent(runnerport.Event{TaskID: "t1", Type: runnerport.EventQuestionUpdated, Execution: &runnerport.Execution{TaskID: "t1", WorkspaceID: "w1", Status: runnerport.ExecutionRunning, Questions: []uq.Question{q}}})
	if event.Type != "task.question.updated" || event.Snapshot == nil {
		t.Fatalf("lost question event: %#v", event)
	}
	snapshot := hydrateRunnerSnapshot(TaskSnapshot{TaskID: "t1", Title: "搜索优化"}, *event.Snapshot)
	if snapshot.Title != "搜索优化" || len(snapshot.Questions) != 1 || snapshot.Questions[0].Revision != 2 {
		t.Fatalf("hydration lost metadata or question: %#v", snapshot)
	}
	snapshot.Questions[0].TaskScope.Attempt = 9
	if event.Snapshot.Questions[0].TaskScope.Attempt != 2 {
		t.Fatal("hydration aliases question scope")
	}
}

func TestArchivedTaskQuestionReadRequiresWorkspaceScope(t *testing.T) {
	m := &Manager{routes: map[string]*route{"t1": {workspaceID: "w1", archived: true, last: TaskSnapshot{Questions: []uq.Question{workflowQuestion()}}}}}
	for _, workspace := range []string{"", "other"} {
		if got, err := m.ListTaskQuestions(context.Background(), workspace, "t1"); err == nil || got != nil {
			t.Fatalf("unscoped archived questions exposed: %#v %v", got, err)
		}
	}
}

func TestTerminalTaskQuestionsFallbackToSnapshotWhenRunnerLostOrNotFound(t *testing.T) {
	q := workflowQuestion()
	q.WaitState = uq.WaitReturned
	q.DeliveryState = uq.DeliveryAccepted
	for _, tc := range []struct {
		name  string
		route *route
	}{
		{
			name:  "runner lost on completed task",
			route: &route{workspaceID: "w1", lost: true, runner: &questionRunner{}, last: TaskSnapshot{Status: TaskCompleted, Questions: []uq.Question{q}}},
		},
		{
			name:  "runner reclaimed execution on completed task",
			route: &route{workspaceID: "w1", runner: &questionRunner{err: runnerport.ErrTaskNotFound}, last: TaskSnapshot{Status: TaskCompleted, Questions: []uq.Question{q}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Manager{routes: map[string]*route{"t1": tc.route}}
			got, err := m.ListTaskQuestions(context.Background(), "w1", "t1")
			if err != nil || len(got) != 1 || got[0].ID != q.ID {
				t.Fatalf("ListTaskQuestions(%s) = (%#v, %v), want snapshot question", tc.name, got, err)
			}
		})
	}
}

func TestCreatingTaskQuestionsReturnEmptyWithout404(t *testing.T) {
	m := &Manager{
		routes: map[string]*route{},
		records: map[string]persistedRecord{
			"t-creating": {
				TaskID:      "t-creating",
				WorkspaceID: "w1",
				Creation:    CreationState{Status: CreationRunning},
			},
		},
	}
	got, err := m.ListTaskQuestions(context.Background(), "w1", "t-creating")
	if err != nil || len(got) != 0 {
		t.Fatalf("expected empty questions without error while creating, got %#v err=%v", got, err)
	}
	m.routes["t-creating"] = &route{workspaceID: "w1", last: TaskSnapshot{Status: TaskCreating}}
	got, err = m.ListTaskQuestions(context.Background(), "w1", "t-creating")
	if err != nil || len(got) != 0 {
		t.Fatalf("expected empty questions before runner published while creating, got %#v err=%v", got, err)
	}
}
