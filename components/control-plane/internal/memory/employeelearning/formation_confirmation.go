package employeelearning

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"strconv"
	"time"
)

// selectedReferences 忽略浏览器范围标签，从权威重建引用，重复和不可复用来源拒绝。
func (s *Service) selectedReferences(ctx context.Context, p iam.Principal, q FormRequest) ([]ExperienceRef, error) {
	if len(q.ExperienceRefs) < 1 || len(q.ExperienceRefs) > 64 || len(q.ExperienceIDs) > 0 {
		return nil, employee.ErrInvalid
	}
	refs := []ExperienceRef{}
	seen := map[string]bool{}
	for _, ref := range q.ExperienceRefs {
		if ref.EmployeeID == "" || ref.EntryID == "" || ref.Revision == 0 || seen[ref.EmployeeID+"/"+ref.EntryID] {
			return nil, employee.ErrInvalid
		}
		seen[ref.EmployeeID+"/"+ref.EntryID] = true
		x, err := s.selectedExperience(ctx, p, ref, q)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ExperienceRef{EmployeeID: x.EmployeeID, EntryID: x.ID, Revision: x.Revision, WorkspaceID: x.WorkspaceID, ProjectID: x.ProjectID, AudienceKind: x.AudienceKind, AudienceID: x.AudienceID, Generalized: x.Generalized})
	}
	return refs, nil
}
func (s *Service) selectedExperience(ctx context.Context, p iam.Principal, ref ExperienceRef, q FormRequest) (employee.Experience, error) {
	owner, err := s.cfg.Employees.Get(ctx, p, ref.EmployeeID, employee.ExecutionScope{})
	if err != nil {
		return employee.Experience{}, err
	}
	if owner.OwnerUserID != p.SubjectID {
		return employee.Experience{}, employee.ErrForbidden
	}
	values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: ref.EmployeeID, EntryID: ref.EntryID}, true)
	if err != nil {
		return employee.Experience{}, err
	}
	if len(values) != 1 {
		return employee.Experience{}, employee.ErrForbidden
	}
	x := values[0].Experience
	if x.Revision != ref.Revision {
		return x, employee.ErrRevisionConflict
	}
	if x.WorkspaceID != "" && x.WorkspaceID != q.WorkspaceID {
		return x, employee.ErrForbidden
	}
	if sourceAvailability(x, q.WorkspaceID, q.ProjectID) != "" {
		return x, employee.ErrNotReady
	}
	return x, nil
}
func (s *Service) formSelected(ctx context.Context, p iam.Principal, key string, q FormRequest, id, fp string) (Formation, error) {
	target, err := s.freezeTraining(ctx, p, q)
	if err != nil {
		return Formation{}, err
	}
	refs, err := s.selectedReferences(ctx, p, q)
	if err != nil {
		return Formation{}, err
	}
	f := Formation{TrainingTarget: target, ID: id, EmployeeID: q.EmployeeID, Request: q, Fingerprint: fp, State: "queued", Stage: "planning", Revision: 1, ExperienceRefs: refs, ExperienceIDs: []string{}, ExperienceRevisions: map[string]uint64{}, Coverage: Coverage{ScanComplete: true}, OutputKind: "employee", Artifacts: []Artifact{}, UpdatedAt: s.cfg.Now().UTC()}
	_, err = s.save(ctx, p, f.EmployeeID, "formation", id, q.Name, "form-"+key, 0, f)
	if errors.Is(err, employee.ErrRevisionConflict) {
		return s.Form(ctx, p, key, q)
	}
	return f, err
}
func (s *Service) publicationEntries(ctx context.Context, p iam.Principal, f Formation) ([]employee.Experience, error) {
	if !f.Request.RequireConfirmation && len(f.Request.ExperienceRefs) == 0 {
		return s.formationEntries(ctx, p, f)
	}
	entries := []employee.Experience{}
	for _, ref := range f.ExperienceRefs {
		x, err := s.selectedExperience(ctx, p, ref, f.Request)
		if err != nil {
			return nil, err
		}
		entries = append(entries, x)
	}
	return entries, nil
}

// Confirm 只将确认事实持久化并重新排队。awaiting_confirmation@7 + K → queued@8；
// 同 K/输入重放返回原操作，不同输入冲突，CAS 防止并发确认覆盖同一版本。
func (s *Service) Confirm(ctx context.Context, p iam.Principal, emp, id, key string, revision uint64) (Formation, error) {
	f, err := s.Formation(ctx, p, emp, id)
	if err != nil {
		return f, err
	}
	if !supportedFormationScope(f.AssetScope) {
		return Formation{}, employee.ErrNotFound
	}
	if err := s.validateTraining(ctx, p, f); err != nil {
		return f, err
	}
	intent, err := s.intent(ctx, p, emp, "formation-confirm", key, struct {
		ID       string
		Revision uint64
	}{id, revision})
	if err != nil {
		return f, err
	}
	command := stable("formation-confirm", key)
	if f.ConfirmCommandID == command && f.ConfirmFingerprint == intent.Fingerprint {
		return f, nil
	}
	if f.Revision != revision || f.State != "awaiting_confirmation" || !f.Request.RequireConfirmation || f.Plan == nil {
		return f, employee.ErrRevisionConflict
	}
	entries, err := s.publicationEntries(ctx, p, f)
	if err != nil {
		return f, err
	}
	if f.AssetScope != "workspace" {
		return f, employee.ErrNotReady
	}
	if err := ValidateWorkspacePublication(f.Request.WorkspaceID, entries); err != nil {
		return f, err
	}
	f.Confirmed = true
	f.State = "queued"
	f.LeaseUntil = nil
	f.ConfirmCommandID = command
	f.ConfirmFingerprint = intent.Fingerprint
	return s.saveConfirmedFormation(ctx, p, f, key, intent.StartedAt)
}

// saveConfirmedFormation 处理两个相同确认同时 CAS 的窗口，返回已经提交的确认事实。
func (s *Service) saveConfirmedFormation(ctx context.Context, p iam.Principal, f Formation, key string, started time.Time) (Formation, error) {
	saved, err := s.saveFormationAt(ctx, p, f, "confirm-"+key, started)
	if !errors.Is(err, employee.ErrRevisionConflict) {
		return saved, err
	}
	current, readErr := s.Formation(ctx, p, f.EmployeeID, f.ID)
	if readErr == nil && current.ConfirmCommandID == f.ConfirmCommandID && current.ConfirmFingerprint == f.ConfirmFingerprint {
		return current, nil
	}
	return f, err
}

func (s *Service) formationStage(ctx context.Context, p iam.Principal, f Formation, stage string) (Formation, error) {
	if f.Request.RequireConfirmation && f.Confirmed {
		if _, err := s.publicationEntries(ctx, p, f); err != nil {
			return f, err
		}
	}
	if f.Stage == stage {
		return f, nil
	}
	f.Stage = stage
	return s.saveFormation(ctx, p, f, "stage-"+f.ID+"-"+stage+"-"+strconv.FormatUint(f.Revision, 10))
}

// validatePublicationSources 在每个不可逆发布前重验全部固定来源，局部完成仍由原回执恢复。
func (s *Service) validatePublicationSources(ctx context.Context, p iam.Principal, f Formation) error {
	if err := s.validateTraining(ctx, p, f); err != nil {
		return err
	}
	if !f.Request.RequireConfirmation {
		return nil
	}
	if !f.Confirmed {
		return employee.ErrRevisionConflict
	}
	entries, err := s.publicationEntries(ctx, p, f)
	if err != nil {
		return err
	}
	return ValidateWorkspacePublication(f.Request.WorkspaceID, entries)
}
