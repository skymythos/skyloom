package employeelearning

import (
	"context"
	"errors"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// revalidateDiagnostic 保留历史采用事实，但当前可用状态必须经当前权限和最新真人反馈证明。
func (s *Service) revalidateDiagnostic(ctx context.Context, p iam.Principal, v StoredExperience) (StoredExperience, error) {
	if v.Experience.Executable == nil {
		return v, nil
	}
	if v.persisted == nil {
		persisted := v
		v.persisted = &persisted
	}
	v.ValidationWorks = nil
	v.Experience.Generalized = false
	for _, validation := range v.DiagnosticValidations {
		valid, err := s.diagnosticValidationCurrent(ctx, p, v.Experience, validation)
		if err != nil {
			return StoredExperience{}, err
		}
		if !valid {
			continue
		}
		e := validation.Evidence
		if !slices.Contains(v.ValidationWorks, e.WorkID) {
			v.ValidationWorks = append(v.ValidationWorks, e.WorkID)
		}
		if diagnosticValidationGeneralizes(v, e.Source) {
			v.Experience.Generalized = true
		}
	}
	if v.Experience.State == "active" && len(v.ValidationWorks) == 0 {
		v.Experience.State = "candidate"
	}
	return v, nil
}

func (s *Service) diagnosticValidationCurrent(ctx context.Context, p iam.Principal, entry employee.Experience, validation DiagnosticValidation) (bool, error) {
	e := validation.Evidence
	resolved, err := s.cfg.Sources.Resolve(ctx, p, e.Source)
	if err != nil {
		return diagnosticValidationResult(err)
	}
	if !evidenceMatches(validation.EmployeeID, e, resolved) {
		return false, nil
	}
	entry.EmployeeID, entry.ID, entry.Revision = validation.EmployeeID, validation.EntryID, validation.EntryRevision
	return diagnosticValidationResult(s.verifyApplication(ctx, p, entry, e, resolved))
}

func diagnosticValidationResult(err error) (bool, error) {
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, employee.ErrNotReady), errors.Is(err, employee.ErrNotFound), errors.Is(err, employee.ErrForbidden):
		return false, nil
	default:
		return false, err
	}
}

func (s *Service) diagnosticSuccessfulWorks(ctx context.Context, p iam.Principal, v StoredExperience) (map[string]bool, error) {
	current, err := s.revalidateDiagnostic(ctx, p, v)
	if err != nil {
		return nil, err
	}
	works := map[string]bool{}
	for _, work := range current.ValidationWorks {
		works[work] = true
	}
	return works, nil
}

func appendDiagnosticValidations(values, additions []DiagnosticValidation) []DiagnosticValidation {
	for _, next := range additions {
		found := slices.ContainsFunc(values, func(prior DiagnosticValidation) bool {
			return prior.EmployeeID == next.EmployeeID && prior.EntryID == next.EntryID && prior.EntryRevision == next.EntryRevision && prior.Evidence.ID == next.Evidence.ID
		})
		if !found {
			values = append(values, next)
		}
	}
	return values
}

func diagnosticValidationGeneralizes(v StoredExperience, source Source) bool {
	if source.AudienceKind == "group" || v.Experience.AudienceKind == "group" {
		return false
	}
	if v.Experience.WorkspaceID == source.WorkspaceID && v.Experience.ProjectID == source.ProjectID {
		return false
	}
	return projectNeutralMethod(v.Experience, v.Sources, source)
}
