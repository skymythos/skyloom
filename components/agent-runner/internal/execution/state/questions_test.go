package state

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

var questionSchema = json.RawMessage(`{"type":"object","properties":{"sort":{"type":"string","enum":["relevance","updated"]}},"required":["sort"]}`)

func questionFixture(t *testing.T) (*Store, dagrun.Snapshot, uq.Question) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	snapshot := dagrun.Snapshot{TaskID: "task", WorkspaceID: "workspace", CreatedByUserID: "owner", Status: dagrun.TaskRunning, ExecutionGeneration: 2, WorkNodes: []dagrun.StageSnapshot{{ID: "search", Attempt: 3, Status: dagrun.StageRunning}}}
	if _, err = s.RecordSnapshot(t.Context(), snapshot, nil, 1, true, nil); err != nil {
		t.Fatal(err)
	}
	q, err := s.CreateTaskQuestion(t.Context(), uq.Question{ID: "question", WorkspaceID: "workspace", TaskScope: &uq.TaskScope{TaskID: "task", WorkNodeID: "search", Attempt: 3, ExecutionGeneration: 2}, Message: "排序?", Schema: questionSchema})
	if err != nil {
		t.Fatal(err)
	}
	return s, snapshot, q
}

func TestTaskQuestionResponseIsAtomicAndDoesNotClaimDelivery(t *testing.T) {
	s, _, q := questionFixture(t)
	in := uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionAccept, ExpectedRevision: q.Revision, IdempotencyKey: "one", Answers: json.RawMessage(`{"sort":"updated"}`)}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			input := in
			if i == 1 {
				input.IdempotencyKey = "two"
			}
			_, err := s.RespondTaskQuestion(t.Context(), q.WorkspaceID, "user", *q.TaskScope, input)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success, conflict := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else if errors.Is(err, ErrQuestionConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("success=%d conflict=%d", success, conflict)
	}
	list, err := s.ListTaskQuestions(t.Context(), q.WorkspaceID, q.TaskScope.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if list[0].State != uq.StateAnswered || list[0].WaitState != uq.WaitWaiting || list[0].DeliveryState != uq.DeliveryPending || list[0].AnsweredByUserID != "user" {
		t.Fatalf("premature delivery: %+v", list[0])
	}
	delivered, err := s.SetTaskQuestionWait(t.Context(), q.WorkspaceID, q.TaskScope.TaskID, q.ID, uq.WaitReturned, "")
	if err != nil || delivered.DeliveryState != uq.DeliveryAccepted {
		t.Fatalf("receipt: %+v %v", delivered, err)
	}
}
func TestTaskQuestionRejectsStaleExecutionAndKeepsIdempotentAnswer(t *testing.T) {
	s, snapshot, q := questionFixture(t)
	in := uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionAccept, ExpectedRevision: 1, IdempotencyKey: "answer", Answers: json.RawMessage(`{"sort":"updated"}`)}
	wrong := *q.TaskScope
	wrong.Attempt++
	if _, err := s.RespondTaskQuestion(t.Context(), q.WorkspaceID, "user", wrong, in); !errors.Is(err, ErrQuestionConflict) {
		t.Fatalf("wrong attempt: %v", err)
	}
	invalid := in
	invalid.Answers = json.RawMessage(`{"sort":"invalid"}`)
	if _, err := s.RespondTaskQuestion(t.Context(), q.WorkspaceID, "user", *q.TaskScope, invalid); !errors.Is(err, uq.ErrInvalid) {
		t.Fatalf("invalid answer: %v", err)
	}
	if _, err := s.RespondTaskQuestion(t.Context(), "other", "user", *q.TaskScope, in); !errors.Is(err, ErrQuestionNotFound) {
		t.Fatalf("wrong scope: %v", err)
	}
	snapshot.ExecutionGeneration++
	if _, err := s.RecordSnapshot(t.Context(), snapshot, nil, 1, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RespondTaskQuestion(t.Context(), q.WorkspaceID, "user", *q.TaskScope, in); !errors.Is(err, ErrQuestionConflict) {
		t.Fatalf("stale generation: %v", err)
	}
	snapshot.ExecutionGeneration--
	s.RecordSnapshot(t.Context(), snapshot, nil, 1, true, nil)
	first, err := s.RespondTaskQuestion(t.Context(), q.WorkspaceID, "user", *q.TaskScope, in)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.ExecutionGeneration++
	s.RecordSnapshot(t.Context(), snapshot, nil, 1, true, nil)
	repeated, err := s.RespondTaskQuestion(t.Context(), q.WorkspaceID, "user", *q.TaskScope, in)
	if err != nil || repeated.Revision != first.Revision {
		t.Fatalf("retry changed answer: %+v %v", repeated, err)
	}
	in.Answers = json.RawMessage(`{"sort":"relevance"}`)
	if _, err = s.RespondTaskQuestion(t.Context(), q.WorkspaceID, "user", *q.TaskScope, in); !errors.Is(err, ErrQuestionConflict) {
		t.Fatalf("conflicting replay: %v", err)
	}
}
func TestTaskQuestionSurvivesStoreRestartAndInterruptsLostWait(t *testing.T) {
	s, _, q := questionFixture(t)
	root := s.path
	s.Close()
	reopened, err := Open(filepath.Dir(root))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.InterruptTaskQuestionWaits(context.Background()); err != nil {
		t.Fatal(err)
	}
	questions, err := reopened.ListTaskQuestions(t.Context(), q.WorkspaceID, q.TaskScope.TaskID)
	if err != nil || len(questions) != 1 || questions[0].WaitState != uq.WaitInterrupted || questions[0].State != uq.StateCancelled || questions[0].DeliveryState != uq.DeliveryPending {
		t.Fatalf("restart lost lifecycle: %+v %v", questions, err)
	}
}
