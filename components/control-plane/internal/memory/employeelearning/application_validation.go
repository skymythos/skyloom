package employeelearning

import (
	"context"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func adoptionRevisionEligible(source Source, proofRevision, headRevision uint64) bool {
	if source.DiagnosticExecutionID == "" {
		return proofRevision == headRevision
	}
	return proofRevision > 0 && proofRevision <= headRevision
}

// applicationMethodRevision 只允许语义未变的方法接续旧执行版本；头修订仍由提交时 CAS 核对。
func (s *Service) applicationMethodRevision(ctx context.Context, p iam.Principal, emp string, head StoredExperience, proofRevision uint64) (employee.Experience, error) {
	current := head.Experience
	if proofRevision == current.Revision {
		return current, nil
	}
	if current.Executable == nil || proofRevision == 0 || proofRevision >= current.Revision {
		return employee.Experience{}, employee.ErrNotReady
	}
	old, found, err := s.RecallVersion(ctx, p, emp, current.ID, proofRevision)
	if err != nil {
		return employee.Experience{}, err
	}
	if !found || old.Excluded || old.Experience.Executable == nil || executableMethodSemantics(old.Experience) != executableMethodSemantics(current) {
		return employee.Experience{}, employee.ErrNotReady
	}
	return old.Experience, nil
}

func executableMethodSemantics(method employee.Experience) string {
	return stable(method.Title, method.Content, method.Kind, method.WorkspaceID, method.ProjectID,
		method.AudienceKind, method.AudienceID, executableRevision(method.Executable))
}

func (s *Service) applicationHead(ctx context.Context, p iam.Principal, emp, id string, revision uint64, source Source) (StoredExperience, error) {
	all, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: emp, EntryID: id, ExecutionScope: employee.ExecutionScope{AudienceKind: source.AudienceKind, AudienceID: source.AudienceID}}, false)
	if err != nil {
		return StoredExperience{}, err
	}
	if len(all) != 1 {
		return StoredExperience{}, employee.ErrNotFound
	}
	v := all[0]
	if !audienceMatches(v.Experience.AudienceKind, v.Experience.AudienceID, source.AudienceKind, source.AudienceID) {
		return StoredExperience{}, employee.ErrForbidden
	}
	if v.Experience.Revision != revision {
		return StoredExperience{}, employee.ErrRevisionConflict
	}
	return v, nil
}

func (s *Service) independentApplicationWork(ctx context.Context, p iam.Principal, v StoredExperience, e Evidence) error {
	if slices.Contains(v.Experience.EvidenceIDs, e.ID) {
		return employee.ErrNotReady
	}
	for _, source := range v.Sources {
		prior, err := s.cfg.Sources.Resolve(ctx, p, source)
		if err != nil {
			return err
		}
		if prior.WorkID == e.WorkID {
			return employee.ErrNotReady
		}
	}
	return nil
}

func (s *Service) commitApplication(ctx context.Context, p iam.Principal, emp, id string, revision, proofRevision uint64, e Evidence, v StoredExperience) error {
	if err := s.recordValidationInput(ctx, p, emp, v); err != nil {
		return err
	}

	if !slices.Contains(v.ValidationWorks, e.WorkID) {
		v.ValidationWorks = append(v.ValidationWorks, e.WorkID)
	}
	if e.Source.AudienceKind != "group" && v.Experience.AudienceKind != "group" && projectNeutralMethod(v.Experience, v.Sources, e.Source) && (v.Experience.WorkspaceID != e.Source.WorkspaceID || v.Experience.ProjectID != e.Source.ProjectID) {
		v.Experience.Generalized = true
	}
	if v.Experience.Executable != nil {
		v.DiagnosticValidations = append(v.DiagnosticValidations, DiagnosticValidation{EmployeeID: emp, EntryID: id, EntryRevision: proofRevision, Evidence: e})
	}
	v.Experience.State = "active"
	v.Experience.Revision = revision + 1
	v.Sources = append(v.Sources, e.Source)
	v.Experience.EvidenceIDs = append(v.Experience.EvidenceIDs, e.ID)
	_, err := s.save(ctx, p, emp, "experience", id, v.Experience.Title, "validation-"+id+e.ID, revision, v)
	return err
}
