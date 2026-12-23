package knowledge_test

import (
	"context"
	"errors"
	"testing"
	"time"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

type qualityReviewReader struct{ events []q.Event }

func (reader qualityReviewReader) Query(context.Context, q.Query) ([]q.Event, error) {
	return reader.events, nil
}

func TestQualityReviewRejectsForgedPersistentProjectionPayload(t *testing.T) {
	now := time.Date(2026, 9, 13, 10, 0, 0, 0, time.UTC)
	repository := knowledgetest.NewMemoryRepository()
	canonical := q.Event{ID: "event-1", Version: 1, Name: "retrieval.completed", At: now, WorkspaceID: "workspace-1", TaskID: "task-1", SubjectID: "user-1", Source: "runtime", Outcome: "succeeded"}
	if _, err := repository.SaveQualityEvent(t.Context(), canonical); err != nil {
		t.Fatal(err)
	}
	forged := canonical
	forged.Name = "evaluation.completed"
	forged.Source = "human"
	forged.Evaluation = &q.Evaluation{Source: "human", Version: "forged", AnswerCorrect: boolReviewPointer(true)}
	service := knowledge.NewTestService(repository, func() time.Time { return now }, knowledge.QualityRuntime{Reader: qualityReviewReader{events: []q.Event{forged}}})
	view, err := service.Quality(t.Context(), knowledge.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}, q.Query{WorkspaceID: "workspace-1", From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Events) != 0 {
		t.Fatalf("forged projection was not rejected: %#v", view.Events)
	}
	if view.Availability != "partial" || len(view.Warnings) == 0 {
		t.Fatalf("forged projection did not degrade availability: %#v", view)
	}
	if view.Metrics.Queries != 0 || view.Metrics.AnswerAccuracy.Denominator != 0 {
		t.Fatalf("forged projection entered metrics: %#v", view.Metrics)
	}
}

func TestQualityReviewAllowsTerminalTaskResolvedFromDurableState(t *testing.T) {
	now := time.Date(2026, 9, 13, 10, 0, 0, 0, time.UTC)
	repository := knowledgetest.NewMemoryRepository()
	event := q.Event{ID: "event-closed", Version: 1, Name: "retrieval.completed", At: now, WorkspaceID: "workspace-1", TaskID: "task-closed", SubjectID: "user-1", Source: "runtime", Outcome: "succeeded"}
	if _, err := repository.SaveQualityEvent(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	service := knowledge.NewTestService(repository, func() time.Time { return now }, knowledge.QualityRuntime{Task: func(_ context.Context, workspaceID, taskID string) (knowledge.QualityTask, error) {
		if workspaceID != "workspace-1" || taskID != "task-closed" {
			return knowledge.QualityTask{}, knowledge.ErrNotFound
		}
		return knowledge.QualityTask{RunID: "run-terminal", OwnerID: "user-1"}, nil
	}})
	view, err := service.Quality(t.Context(), knowledge.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}, q.Query{WorkspaceID: "workspace-1", TaskID: "task-closed", From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 100})
	if err != nil {
		t.Fatalf("durable closed-task quality query failed: %v", err)
	}
	if len(view.Events) != 1 || view.Events[0].ID != event.ID {
		t.Fatalf("closed-task evidence missing: %#v", view.Events)
	}
}

func TestQualityReviewDoesNotExposeOtherSubjectsEvents(t *testing.T) {
	now := time.Now().UTC()
	repository := knowledgetest.NewMemoryRepository()
	_, _ = repository.SaveQualityEvent(t.Context(), q.Event{ID: "other", Version: 1, Name: "retrieval.completed", At: now, WorkspaceID: "workspace-1", TaskID: "task-1", SubjectID: "user-2", Source: "runtime", Outcome: "succeeded"})
	service := knowledge.NewTestService(repository, func() time.Time { return now }, knowledge.QualityRuntime{})
	view, err := service.Quality(t.Context(), knowledge.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}, q.Query{WorkspaceID: "workspace-1", From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Events) != 0 {
		t.Fatalf("cross-subject events leaked: %#v", view.Events)
	}
}

func TestQualityReviewRejectsCrossWorkspaceQuery(t *testing.T) {
	service := knowledge.NewTestService(knowledgetest.NewMemoryRepository(), time.Now, knowledge.QualityRuntime{})
	_, err := service.Quality(t.Context(), knowledge.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-2"}}, q.Query{WorkspaceID: "workspace-1"})
	if !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("error=%v want ErrForbidden", err)
	}
}

func boolReviewPointer(value bool) *bool { return &value }
