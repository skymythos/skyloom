package employeelearning

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ImproveEmployee 复用已授权、已验证的原经验并保留证据，不将方法降格成无来源的交代。
// 写入独立来源槽，永不覆盖目标员工自行积累的条目；逐项业务 CAS 允许部分成功后幂等重试。
func (s *Service) ImproveEmployee(ctx context.Context, p iam.Principal, f Formation, entries []employee.Experience, targetID string) error {
	target, err := s.cfg.Employees.Get(ctx, p, targetID, employee.ExecutionScope{WorkspaceID: f.Request.WorkspaceID, ProjectID: f.Request.ProjectID})
	if err != nil {
		return err
	}
	if target.OwnerUserID != p.SubjectID || target.Kind != employee.Professional || target.Lifecycle != employee.Active {
		return employee.ErrForbidden
	}
	for _, entry := range entries {
		if entry.EmployeeID == targetID {
			continue
		}
		source, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: entry.EmployeeID, EntryID: entry.ID}, false)
		if err != nil {
			return err
		}
		if len(source) != 1 {
			return employee.ErrForbidden
		}
		if source[0].Experience.Revision != entry.Revision {
			return employee.ErrRevisionConflict
		}
		current := source[0].Experience
		if !current.Generalized && (current.WorkspaceID != "" && current.WorkspaceID != f.Request.WorkspaceID || current.ProjectID != "" && current.ProjectID != f.Request.ProjectID) {
			return employee.ErrForbidden
		}
		if source[0].Experience.State != "active" {
			return employee.ErrNotReady
		}
		if current.AudienceKind == "group" || !current.Generalized && (current.Kind != "instruction" || current.ProjectID != "") {
			return employee.ErrNotReady
		}
		for attempt := 0; attempt < 3; attempt++ {
			err = s.importExperience(ctx, p, targetID, source[0])
			if !errors.Is(err, employee.ErrRevisionConflict) {
				break
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) importExperience(ctx context.Context, p iam.Principal, target string, source StoredExperience) error {
	origin := source.Experience
	id := stable(target, "formation-import", origin.EmployeeID, origin.ID)
	values, err := s.list(ctx, p, target, "experience")
	if err != nil {
		return err
	}
	var prior *StoredExperience
	var rev uint64
	for _, item := range values {
		if item.ID == id {
			var v StoredExperience
			if json.Unmarshal([]byte(item.Content), &v) != nil {
				return employee.ErrUnavailable
			}
			prior = &v
			rev = item.Revision
			break
		}
	}
	if prior != nil {
		// 被消费者排除或编辑后不可由后台重新启用或覆盖。
		if prior.Excluded || prior.LastCommandID != "" || prior.Experience.Content != origin.Content || prior.Experience.Title != origin.Title {
			return nil
		}
		unchanged := true
		for _, e := range origin.EvidenceIDs {
			if !slices.Contains(prior.Experience.EvidenceIDs, e) {
				unchanged = false
			}
		}
		if unchanged {
			return nil
		}

	}
	if prior != nil {
		merged := *prior
		for _, e := range source.Experience.EvidenceIDs {
			if !slices.Contains(merged.Experience.EvidenceIDs, e) {
				merged.Experience.EvidenceIDs = append(merged.Experience.EvidenceIDs, e)
			}
		}
		for _, ref := range source.Sources {
			if !slices.Contains(merged.Sources, ref) {
				merged.Sources = append(merged.Sources, ref)
			}
		}
		for _, work := range source.ValidationWorks {
			if !slices.Contains(merged.ValidationWorks, work) {
				merged.ValidationWorks = append(merged.ValidationWorks, work)
			}
		}
		merged.DiagnosticValidations = appendDiagnosticValidations(merged.DiagnosticValidations, source.DiagnosticValidations)
		source = merged
	}
	source.Experience.ID = id
	source.Experience.EmployeeID = target
	source.Experience.Revision = rev + 1
	source.Experience.UpdatedAt = s.cfg.Now().UTC()
	source.LastCommandID = ""
	source.LastCommandFingerprint = ""
	_, err = s.save(ctx, p, target, "experience", id, origin.Title, "import-"+id+stable(origin.ID, origin.Content, stringsForEvidence(origin.EvidenceIDs)), rev, source)
	return err
}
func stringsForEvidence(ids []string) string { raw, _ := json.Marshal(ids); return string(raw) }
