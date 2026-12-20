package employeelearning

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

func TestFormationRetainsPersonalCredentialReasonAndResumesOnlyOnExplicitRetry(t *testing.T) {
	f := newLearningFixture(t)
	f.restart(t, &publisherFixture{})
	entry := verifiedMethod(t, f, "检查构建")
	calls := 0
	f.s.cfg.Planner = plannerFixture{plan: func(PlanningRequest) ([]FormationPlan, error) {
		calls++
		return nil, employee.ErrPersonalCredentialRequired
	}}
	queued, err := f.s.Form(t.Context(), f.p, "form", FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", Intent: "形成检查方法", Name: "检查", ExperienceIDs: []string{entry.ID}})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := f.s.Process(t.Context(), f.p, "root", queued.ID)
	if !errors.Is(err, employee.ErrPersonalCredentialRequired) || failed.State != "failed" || failed.FailureCode != "learning.personal_credential_required" {
		t.Fatalf("missing configuration reason: %+v %v", failed, err)
	}
	if pending, err := f.s.Pending(t.Context(), f.p, "root"); err != nil || len(pending) != 0 {
		t.Fatalf("failed formation auto-requeued: %+v %v", pending, err)
	}
	if _, err = f.s.Process(t.Context(), f.p, "root", queued.ID); !errors.Is(err, employee.ErrRevisionConflict) || calls != 1 {
		t.Fatalf("missing key automatically retried: %v calls=%d", err, calls)
	}
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		calls++
		plans := onePlan(q)
		plans[0].OutputKind = "skill"
		return plans, nil
	}}
	if _, err = f.s.Retry(t.Context(), f.p, "root", queued.ID, "retry", failed.Revision); err != nil {
		t.Fatal(err)
	}
	completed, err := f.s.Process(t.Context(), f.p, "root", queued.ID)
	if err != nil || completed.State != "completed" || completed.ID != failed.ID || calls != 2 {
		t.Fatalf("explicit retry did not resume: %+v %v calls=%d", completed, err, calls)
	}
}
