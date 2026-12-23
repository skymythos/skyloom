package employeelearning

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// TrainingTarget 保存训练开始时的当前配置与并发写入基线。
type TrainingTarget struct {
	EmployeeRevision uint64                 `json:"employeeRevision"`
	Configuration    employee.Configuration `json:"configuration"`
}

// TrainingPublisher 保留 Skill 审核边界，确认后以 Formation.ID 幂等更新当前员工配置。
type TrainingPublisher interface {
	TrainingSkill(context.Context, iam.Principal, Formation, []employee.Experience) (Artifact, error)
	TrainingRole(context.Context, iam.Principal, Formation, []employee.Experience, []Artifact) (Artifact, error)
	ApplyTraining(context.Context, iam.Principal, Formation, Artifact) (string, error)
}

func (s *Service) trainingEmployee(ctx context.Context, p iam.Principal, q FormRequest) (employee.View, error) {
	v, err := s.cfg.Employees.Get(ctx, p, q.EmployeeID, employee.ExecutionScope{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID})
	if err != nil {
		return v, err
	}
	// CanTrain 已按当前调用者计算维护权；直接雇佣和只读实例在此被拒绝。
	if v.Kind != employee.Professional || v.Lifecycle != employee.Active || v.ReadOnly || v.Configuration == nil || !v.CanTrain {
		return v, employee.ErrForbidden
	}
	return v, nil
}

func (s *Service) freezeTraining(ctx context.Context, p iam.Principal, q FormRequest) (*TrainingTarget, error) {
	if !q.Training {
		return nil, nil
	}
	if !validTrainingRequest(q) {
		return nil, employee.ErrInvalid
	}
	v, err := s.trainingEmployee(ctx, p, q)
	if err != nil {
		return nil, err
	}
	if v.Revision != q.ExpectedEmployeeRevision {
		return nil, employee.ErrRevisionConflict
	}
	return &TrainingTarget{EmployeeRevision: v.Revision, Configuration: *v.Configuration}, nil
}

func (s *Service) validateTraining(ctx context.Context, p iam.Principal, f Formation) error {
	if !f.Request.Training {
		return nil
	}
	if f.TrainingTarget == nil {
		return employee.ErrInvalid
	}
	value, err := s.trainingEmployee(ctx, p, f.Request)
	if err != nil {
		return err
	}
	if value.Revision == f.TrainingTarget.EmployeeRevision {
		return nil
	}
	for _, artifact := range f.Artifacts {
		if artifact.Kind != "employee" || artifact.Configuration == nil {
			continue
		}
		expected := employee.Instance{EmployeeID: value.EmployeeID, Configuration: artifact.Configuration}
		if value.ExecutionReference() == expected.ExecutionReference() {
			return nil
		}
	}
	return employee.ErrRevisionConflict
}

func (s *Service) publishFormationRole(ctx context.Context, p iam.Principal, f Formation, entries []employee.Experience, skills []Artifact) (Artifact, error) {
	if err := s.validatePublicationSources(ctx, p, f); err != nil {
		return Artifact{}, err
	}
	if f.Request.Training {
		publisher, ok := s.cfg.Publisher.(TrainingPublisher)
		if !ok {
			return Artifact{}, employee.ErrUnavailable
		}
		return publisher.TrainingRole(ctx, p, f, entries, skills)
	}
	if publisher, ok := s.cfg.Publisher.(MultiSkillPublisher); ok && f.Plan != nil {
		return publisher.RoleWithSkills(ctx, p, f, entries, skills)
	}
	return s.cfg.Publisher.Role(ctx, p, f, entries, skills[0])
}
func (s *Service) applyFormationEmployee(ctx context.Context, p iam.Principal, f Formation, role Artifact) (string, error) {
	if err := s.validatePublicationSources(ctx, p, f); err != nil {
		return "", err
	}
	if f.Request.Training {
		publisher, ok := s.cfg.Publisher.(TrainingPublisher)
		if !ok {
			return "", employee.ErrUnavailable
		}
		return publisher.ApplyTraining(ctx, p, f, role)
	}
	return s.cfg.Publisher.Hire(ctx, p, f, role)
}
func (s *Service) publishFormationSkill(ctx context.Context, p iam.Principal, f Formation, entries []employee.Experience) (Artifact, error) {
	if err := s.validateExecutableEntries(ctx, p, entries); err != nil {
		return Artifact{}, err
	}
	if f.Request.Training {
		publisher, ok := s.cfg.Publisher.(TrainingPublisher)
		if !ok {
			return Artifact{}, employee.ErrUnavailable
		}
		return publisher.TrainingSkill(ctx, p, f, entries)
	}
	return s.cfg.Publisher.Skill(ctx, p, f, entries)
}

func formationFailureCode(f Formation, err error) string {
	if f.Request.Training && errors.Is(err, employee.ErrRevisionConflict) {
		return "learning.training_conflict"
	}
	if f.Request.Training && errors.Is(err, employee.ErrForbidden) {
		return "learning.training_forbidden"
	}
	return "learning.dependency_failed"
}

func validTrainingRequest(q FormRequest) bool {
	return q.RequireConfirmation && q.EmployeeID != "" && q.ExpectedEmployeeRevision > 0
}
