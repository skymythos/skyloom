package employeelearning

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type trainingDirectory struct {
	employeeDirectoryFixture
	target employee.View
	draft  bool
}

func (d *trainingDirectory) Get(ctx context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	if id == d.target.EmployeeID && p.SubjectID == d.target.OwnerUserID {
		return d.target, nil
	}
	return d.employeeDirectoryFixture.Get(ctx, p, id, scope)
}

type trainingPublisherFixture struct {
	publisherFixture
	target                                      *trainingDirectory
	trainingSkills, trainingRoles, applications int
	failRole, failConfiguration                 bool
}

func (x *trainingPublisherFixture) TrainingSkill(context.Context, iam.Principal, Formation, []employee.Experience) (Artifact, error) {
	x.trainingSkills++
	return Artifact{Kind: "skill", ID: "trained-skill", Name: "trained-method", Version: "2.0.0", Digest: "skill", IsDraft: false}, nil
}
func (x *trainingPublisherFixture) TrainingRole(context.Context, iam.Principal, Formation, []employee.Experience, []Artifact) (Artifact, error) {
	x.trainingRoles++
	if x.failRole {
		return Artifact{}, employee.ErrUnavailable
	}
	config := *x.target.target.Configuration
	config.Instructions = "trained prompt"
	return Artifact{Kind: "employee", ID: x.target.target.EmployeeID, Configuration: &config}, nil
}
func (x *trainingPublisherFixture) ApplyTraining(_ context.Context, _ iam.Principal, f Formation, role Artifact) (string, error) {
	if x.target.target.Configuration.Instructions != role.Configuration.Instructions {
		x.target.target.Configuration = role.Configuration
		x.target.target.Revision++
		x.applications++
	}
	if x.failConfiguration {
		return f.EmployeeID, employee.ErrUnavailable
	}
	return f.EmployeeID, nil
}
func trainingFixture(t *testing.T) (*learningFixture, *trainingDirectory, *trainingPublisherFixture, FormRequest) {
	t.Helper()
	f, _, entry := confirmationFixture(t)
	dir := &trainingDirectory{target: employee.View{Instance: employee.Instance{EmployeeID: "own-employee", OwnerUserID: "alice", Kind: employee.Professional, Lifecycle: employee.Active, Revision: 3, DisplayName: "我的发布员", Configuration: &employee.Configuration{Instructions: "original prompt", Capabilities: []employee.CapabilityRef{}}}, CanTrain: true, AgentAuthorUserID: "alice"}}
	pub := &trainingPublisherFixture{target: dir}
	f.s.cfg.Employees = dir
	f.s.cfg.Publisher = pub
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		if q.NewEmployee || len(q.Employees) != 1 || q.Employees[0].EmployeeID != dir.target.EmployeeID {
			t.Errorf("training target lost: %+v", q)
		}
		return onePlan(q), nil
	}}
	q := confirmationRequest(entry)
	q.EmployeeID = dir.target.EmployeeID
	q.Training = true
	q.ExpectedEmployeeRevision = 3
	return f, dir, pub, q
}
func trainingPreview(t *testing.T, f *learningFixture, q FormRequest) Formation {
	t.Helper()
	form, err := f.s.Form(t.Context(), f.p, "train", q)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := f.s.Process(t.Context(), f.p, q.EmployeeID, form.ID)
	if err != nil || preview.State != "awaiting_confirmation" {
		t.Fatalf("preview %+v %v", preview, err)
	}
	if preview.TrainingTarget == nil || preview.TrainingTarget.EmployeeRevision != 3 || preview.Plan.ExistingEmployeeID != q.EmployeeID {
		t.Fatalf("unfrozen target: %+v", preview)
	}
	return preview
}
func TestTrainingUpdatesSameEmployeeAfterConfirmation(t *testing.T) {
	f, target, publisher, request := trainingFixture(t)
	preview := trainingPreview(t, f, request)
	confirmed, err := f.s.Confirm(t.Context(), f.p, request.EmployeeID, preview.ID, "confirm", preview.Revision)
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.s.Process(t.Context(), f.p, request.EmployeeID, confirmed.ID)
	if err != nil || result.State != "completed" || result.FormedEmployeeID != target.target.EmployeeID || target.target.Configuration.Instructions != "trained prompt" || publisher.applications != 1 {
		t.Fatalf("trained: %#v %v", result, err)
	}
	if publisher.skills != 0 || publisher.roles != 0 || publisher.hires != 0 {
		t.Fatal("training recreated the employee")
	}
}

func TestTrainingRejectsConcurrentConfigurationChange(t *testing.T) {
	f, target, _, request := trainingFixture(t)
	preview := trainingPreview(t, f, request)
	target.target.Revision++
	if _, err := f.s.Confirm(t.Context(), f.p, request.EmployeeID, preview.ID, "confirm", preview.Revision); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("concurrent change: %v", err)
	}
}
