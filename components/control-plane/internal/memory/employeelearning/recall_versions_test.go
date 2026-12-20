package employeelearning

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

func TestRecallVersionPersistsAfterCorrectionExclusionAndRestart(t *testing.T) {
	f := newLearningFixture(t)
	original := f.candidate(t)
	if _, err := f.s.Recall(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}}, "发布"); err != nil {
		t.Fatal(err)
	}
	corrected, err := f.s.CorrectExperience(t.Context(), f.p, "correct-recall", employee.CorrectExperienceRequest{EmployeeID: "root", EntryID: original.ID, ExpectedRevision: original.Revision, Title: "new", Content: "new content", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.ExcludeExperience(t.Context(), f.p, "exclude-recall", employee.ExcludeExperienceRequest{EmployeeID: "root", EntryID: original.ID, ExpectedRevision: corrected.Revision, ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}})
	if err != nil {
		t.Fatal(err)
	}
	f.restart(t, nil)
	historical, found, err := f.s.RecallVersion(t.Context(), f.p, "root", original.ID, original.Revision)
	if err != nil || !found || historical.Experience.Content != original.Content || historical.Experience.State != "candidate" {
		t.Fatalf("history lost %+v %v %v", historical, found, err)
	}
	_, found, err = f.s.RecallVersion(t.Context(), f.p, "root", original.ID, 999)
	if err != nil || found {
		t.Fatalf("missing revision fell back %v %v", found, err)
	}
	other := f.p
	other.SubjectID = "other"
	if _, _, err = f.s.RecallVersion(t.Context(), other, "root", original.ID, original.Revision); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("owner bypass %v", err)
	}
	evidence, err := f.s.RecallEvidence(t.Context(), f.p, "root")
	if err != nil || len(evidence) != 1 {
		t.Fatalf("evidence lost %v %v", evidence, err)
	}
}
