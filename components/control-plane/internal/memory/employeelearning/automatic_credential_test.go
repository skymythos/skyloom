package employeelearning

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type credentialPlannerFixture struct {
	plannerFixture
	ready bool
}

func (f *credentialPlannerFixture) CheckPersonalCredential(context.Context, iam.Principal) error {
	if !f.ready {
		return employee.ErrPersonalCredentialRequired
	}
	return nil
}

func TestAutomaticPlanningWaitsForPersonalKeyAcrossRestart(t *testing.T) {
	f := newLearningFixture(t)
	verifiedMethod(t, f, "检查构建")
	calls := 0
	planner := &credentialPlannerFixture{}
	planner.plan = func(q PlanningRequest) ([]FormationPlan, error) {
		calls++
		if !planner.ready {
			return nil, employee.ErrPersonalCredentialRequired
		}
		plans := onePlan(q)
		plans[0].OutputKind = "skill"
		return plans, nil
	}
	f.s.cfg.Planner = planner
	if _, err := f.s.Automatic(t.Context(), f.p, "root"); !errors.Is(err, employee.ErrPersonalCredentialRequired) {
		t.Fatal(err)
	}
	f.restart(t, nil)
	f.s.cfg.Planner = planner
	for range 7 {
		f.now = f.now.Add(time.Hour)
		if _, err := f.s.Automatic(t.Context(), f.p, "root"); !errors.Is(err, employee.ErrPersonalCredentialRequired) {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("missing Key consumed automatic retries: %d", calls)
	}
	planner.ready = true
	if forms, err := f.s.Automatic(t.Context(), f.p, "root"); err != nil || len(forms) != 1 || calls != 2 {
		t.Fatalf("configuration did not resume original planning: %+v %v calls=%d", forms, err, calls)
	}
}
