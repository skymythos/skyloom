package employeelearning

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

// Form 先落盘再返回 queued；网络丢失后用相同 key 找回原操作，不能创建第二套产物。
func (s *Service) Form(ctx context.Context, p iam.Principal, key string, q FormRequest) (Formation, error) {
	if key == "" || strings.TrimSpace(q.Intent) == "" || q.WorkspaceID == "" {
		return Formation{}, employee.ErrInvalid
	}
	if q.Name == "" {
		q.Name = string([]rune(strings.TrimSpace(q.Intent))[:min(40, len([]rune(strings.TrimSpace(q.Intent))))])
	}
	if q.SourceWorkspaceID != "" && !p.CanAccessWorkspace(q.SourceWorkspaceID) || q.SourceProjectID != "" && q.SourceWorkspaceID == "" {
		return Formation{}, employee.ErrForbidden
	}
	if q.Training && (q.EmployeeID == "" || !q.RequireConfirmation || q.ExpectedEmployeeRevision == 0) {
		return Formation{}, employee.ErrInvalid
	}
	if q.Training {
		if _, err := s.trainingEmployee(ctx, p, q); err != nil {
			return Formation{}, err
		}
	}
	if q.EmployeeID == "" {
		root, err := s.cfg.Employees.EnsureRoot(ctx, p)
		if err != nil {
			return Formation{}, err
		}
		q.EmployeeID = root.EmployeeID
	}
	if err := s.access(ctx, p, q.EmployeeID, q.WorkspaceID); err != nil {
		return Formation{}, err
	}
	id := stable(p.SubjectID, "formation", key)
	rawRequest, _ := json.Marshal(q)
	rawPlan, _ := json.Marshal(q.Plan)
	fp := stable(string(rawPlan), string(rawRequest), q.OutputKind, map[bool]string{true: "automatic", false: "explicit"}[q.Automatic])
	prior, err := s.Formation(ctx, p, q.EmployeeID, id)
	if err == nil {
		if !supportedFormationScope(prior.AssetScope) || prior.Fingerprint != fp {
			return Formation{}, employee.ErrIdempotencyConflict
		}
		return prior, nil
	}
	if !errors.Is(err, employee.ErrNotFound) {
		return Formation{}, err
	}
	if q.RequireConfirmation || len(q.ExperienceRefs) > 0 {
		return s.formSelected(ctx, p, key, q, id, fp)
	}
	values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: q.EmployeeID, ExecutionScope: employee.ExecutionScope{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID}}, false)
	if err != nil {
		return Formation{}, err
	}
	ids := []string{}
	revisions := map[string]uint64{}
	for _, v := range values {
		if len(q.ExperienceIDs) > 0 && !slices.Contains(q.ExperienceIDs, v.Experience.ID) {
			continue
		}
		ids = append(ids, v.Experience.ID)
		revisions[v.Experience.ID] = v.Experience.Revision
	}
	if len(q.ExperienceIDs) > 0 && len(ids) != len(q.ExperienceIDs) {
		return Formation{}, employee.ErrForbidden
	}
	if len(ids) > 64 {
		return Formation{}, employee.ErrInvalid
	}
	f := Formation{Plan: q.Plan, ID: id, EmployeeID: q.EmployeeID, Request: q, Fingerprint: fp, State: "queued", Revision: 1, ExperienceIDs: ids, ExperienceRevisions: revisions, Coverage: Coverage{ScanComplete: len(q.ExperienceIDs) > 0}, Automatic: q.Automatic, OutputKind: q.OutputKind, Artifacts: []Artifact{}, UpdatedAt: s.cfg.Now().UTC()}
	_, err = s.save(ctx, p, q.EmployeeID, "formation", id, q.Name, "form-"+key, 0, f)
	if errors.Is(err, employee.ErrRevisionConflict) {
		return s.Form(ctx, p, key, q)
	}
	return f, err
}
func (s *Service) Formation(ctx context.Context, p iam.Principal, emp, id string) (Formation, error) {
	if err := s.access(ctx, p, emp, ""); err != nil {
		return Formation{}, err
	}
	items, err := s.list(ctx, p, emp, "formation")
	if err != nil {
		return Formation{}, err
	}
	for _, v := range items {
		if v.ID == id {
			var f Formation
			if json.Unmarshal([]byte(v.Content), &f) != nil {
				return Formation{}, employee.ErrUnavailable
			}
			if f.EmployeeID != emp || !p.CanAccessWorkspace(f.Request.WorkspaceID) {
				return Formation{}, employee.ErrForbidden
			}
			f.Revision = v.Revision
			return f, nil
		}
	}
	return Formation{}, employee.ErrNotFound
}
func (s *Service) saveFormation(ctx context.Context, p iam.Principal, f Formation, key string) (Formation, error) {
	return s.saveFormationAt(ctx, p, f, key, s.cfg.Now().UTC())
}
func (s *Service) saveFormationAt(ctx context.Context, p iam.Principal, f Formation, key string, now time.Time) (Formation, error) {
	f.UpdatedAt = now
	expected := f.Revision
	f.Revision++
	v, err := s.save(ctx, p, f.EmployeeID, "formation", f.ID, f.Request.Name, key, expected, f)
	if err != nil {
		return Formation{}, err
	}
	f.Revision = v.Revision
	return f, nil
}
func (s *Service) Retry(ctx context.Context, p iam.Principal, emp, id, key string, revision uint64) (Formation, error) {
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
	intent, err := s.intent(ctx, p, emp, "formation-retry", key, struct {
		ID       string
		Revision uint64
	}{id, revision})
	if err != nil {
		return f, err
	}
	commandID := stable("formation-retry", key)
	if f.RetryCommandID == commandID && f.RetryFingerprint == intent.Fingerprint {
		return f, nil
	}
	if f.Revision != revision {
		return f, employee.ErrRevisionConflict
	}
	if f.State != "failed" && f.State != "partial" && f.State != "needs_validation" {
		return f, employee.ErrRevisionConflict
	}
	if f.State == "needs_validation" && !f.Request.RequireConfirmation {
		f.Plan = nil
		f.ExperienceRefs = nil
		f.ExperienceIDs = nil
		f.ExperienceRevisions = map[string]uint64{}
	}
	f.State = "queued"
	f.LeaseUntil = nil
	f.FailureCode = ""
	f.RetryCommandID = commandID
	f.RetryFingerprint = intent.Fingerprint
	return s.saveFormationAt(ctx, p, f, "retry-"+key, intent.StartedAt)
}
func (s *Service) Pending(ctx context.Context, p iam.Principal, emp string) ([]Formation, error) {
	if s.cfg.RuntimeDisabled {
		return nil, nil
	}
	if err := s.access(ctx, p, emp, ""); err != nil {
		return nil, err
	}
	items, err := s.list(ctx, p, emp, "formation")
	if err != nil {
		return nil, err
	}
	out := []Formation{}
	for _, v := range items {
		var f Formation
		if json.Unmarshal([]byte(v.Content), &f) != nil {
			return nil, employee.ErrUnavailable
		}
		f.Revision = v.Revision
		if !supportedFormationScope(f.AssetScope) || !p.CanAccessWorkspace(f.Request.WorkspaceID) {
			continue
		}
		if f.State == "queued" || f.State == "processing" && f.LeaseUntil != nil && !f.LeaseUntil.After(s.cfg.Now()) {
			out = append(out, f)
		}
	}
	return out, nil
}

// Process 以 PostgreSQL CAS 取得有界租约，固定候选与逐项产物先于下一阶段落盘。
// Publisher 的固定 ID 查询负责回收发布结果未知的窗口。
func (s *Service) Process(ctx context.Context, p iam.Principal, emp, id string) (result Formation, err error) {
	if s.cfg.RuntimeDisabled {
		return Formation{}, personalmemory.ErrMemoryDisabled
	}
	f, err := s.Formation(ctx, p, emp, id)
	if err != nil {
		return f, err
	}
	if !supportedFormationScope(f.AssetScope) {
		return Formation{}, employee.ErrNotFound
	}
	if f.State == "completed" {
		return f, nil
	}
	if f.State != "queued" && !(f.State == "processing" && f.LeaseUntil != nil && !f.LeaseUntil.After(s.cfg.Now())) {
		return f, employee.ErrRevisionConflict
	}
	if s.cfg.Publisher == nil {
		return f, employee.ErrUnavailable
	}
	f.State = "processing"
	if f.Stage == "" {
		f.Stage = "planning"
		if !f.Coverage.ScanComplete {
			f.Stage = "scanning"
		}
	}
	lease := s.cfg.Now().Add(5 * time.Minute)
	f.LeaseUntil = &lease
	f, err = s.saveFormation(ctx, p, f, "claim-"+id+"-"+time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return f, err
	}
	defer func() {
		if err != nil {
			f.State = "failed"
			if len(f.Artifacts) > 0 {
				f.State = "partial"
			}
			f.FailureCode = formationFailureCode(f, err)
			if errors.Is(err, employee.ErrPersonalCredentialRequired) {
				f.FailureCode = "learning.personal_credential_required"
			}
			if errors.Is(err, ErrMultipleResponsibilities) {
				f.FailureCode = "learning.multiple_responsibilities"
			}
			if errors.Is(err, employee.ErrNotReady) {
				f.State = "needs_validation"
				f.FailureCode = "learning.application_evidence_required"
			}
			f.LeaseUntil = nil
			saved, saveErr := s.saveFormation(ctx, p, f, "failed-"+id+"-"+time.Now().UTC().Format(time.RFC3339Nano))
			if saveErr == nil {
				result = saved
			} else {
				err = errors.Join(err, saveErr)
			}
		}
	}()
	if err = s.validateTraining(ctx, p, f); err != nil {
		return f, err
	}
	var complete bool
	f, complete, err = s.scanFormation(ctx, p, f)
	if err != nil {
		return f, err
	}
	if !complete {
		return f, nil
	}
	f, err = s.formationStage(ctx, p, f, "planning")
	if err != nil {
		return f, err
	}
	if len(f.ExperienceRefs) == 0 || f.Request.RequireConfirmation && f.Plan == nil {
		var refs []ExperienceRef
		refs = f.ExperienceRefs
		if len(refs) == 0 {
			refs, err = s.formationReferences(ctx, p, f)
		}
		if err != nil {
			return f, err
		}
		f, err = s.planFormation(ctx, p, f, refs)
		if err != nil {
			return f, err
		}
		f, err = s.saveFormation(ctx, p, f, "references-"+id+"-"+stable(f.UpdatedAt.String()))
		if err != nil {
			return f, err
		}
	}
	entries, err := s.publicationEntries(ctx, p, f)
	if err != nil {
		return f, err
	}
	if len(entries) == 0 {
		return f, employee.ErrNotReady
	}
	// 未验证候选只能形成待验证操作；明确交代可直接生效。不能以模型 confidence 代替真实应用。
	for _, v := range entries {
		if v.State != "active" {
			return f, employee.ErrNotReady
		}
	}
	improvesEmployee := !f.Request.Training && f.Plan != nil && f.Plan.ExistingEmployeeID != "" && !hasExecutableEntries(entries)
	if !improvesEmployee {
		if err = ValidateWorkspacePublication(f.Request.WorkspaceID, entries); err != nil {
			return f, err
		}
		f.AssetScope = "workspace"
	}
	if f.Request.RequireConfirmation && !f.Confirmed {
		f.State, f.Stage, f.LeaseUntil = "awaiting_confirmation", "planning", nil
		return s.saveFormation(ctx, p, f, "preview-"+id)
	}
	var ownsExecution bool
	f, ownsExecution, err = s.canonicalFormation(ctx, p, f, entries)
	if err != nil || !ownsExecution {
		return f, err
	}
	if improvesEmployee {
		target, lookupErr := s.cfg.Employees.Get(ctx, p, f.Plan.ExistingEmployeeID, employee.ExecutionScope{WorkspaceID: f.Request.WorkspaceID, ProjectID: f.Request.ProjectID})
		if lookupErr != nil {
			return f, lookupErr
		}
		if target.OwnerUserID != p.SubjectID || target.Kind != employee.Professional || target.Lifecycle != employee.Active {
			return f, employee.ErrForbidden
		}
		improver, ok := s.cfg.Publisher.(EmployeeImprover)
		if !ok {
			return f, employee.ErrUnavailable
		}
		if err = improver.Improve(ctx, p, f, entries, target.EmployeeID); err != nil {
			return f, err
		}
		f.FormedEmployeeID = target.EmployeeID
		f.EmployeeConfigured = true
		f.State = "completed"
		f.LeaseUntil = nil
		f.FailureCode = ""
		return s.saveFormation(ctx, p, f, "complete-"+id)
	}
	f, err = s.formationStage(ctx, p, f, "skills")
	if err != nil {
		return f, err
	}
	var skills []Artifact
	f, skills, err = s.formationSkills(ctx, p, f, entries)
	if err != nil {
		return f, err
	}
	if hasDraftArtifacts(skills) {
		return f, employee.ErrUnavailable
	}
	var role Artifact
	for _, a := range f.Artifacts {
		if a.Kind == "role" || a.Kind == "employee" {
			role = a
		}
	}
	if f.OutputKind == "skill" {
		f.State = "completed"
		f.LeaseUntil = nil
		f.FailureCode = ""
		return s.saveFormation(ctx, p, f, "complete-"+id)
	}
	if role.ID == "" {
		f, err = s.formationStage(ctx, p, f, "role")
		if err != nil {
			return f, err
		}
		role, err = s.publishFormationRole(ctx, p, f, entries, skills)
		if err != nil {
			return f, err
		}
		f.Artifacts = append(f.Artifacts, role)
		f, err = s.saveFormation(ctx, p, f, "role-"+id)
		if err != nil {
			return f, err
		}
	}
	if role.IsDraft {
		return f, employee.ErrUnavailable
	}
	if !f.EmployeeConfigured {
		f, err = s.formationStage(ctx, p, f, "employee")
		if err != nil {
			return f, err
		}
		var employeeID string
		employeeID, err = s.applyFormationEmployee(ctx, p, f, role)
		if f.FormedEmployeeID != "" && employeeID != "" && employeeID != f.FormedEmployeeID {
			return f, employee.ErrIdempotencyConflict
		}
		if employeeID != "" {
			f.FormedEmployeeID = employeeID
		}
		if err != nil {
			return f, err
		}
		if employeeID == "" {
			return f, employee.ErrUnavailable
		}
		f.EmployeeConfigured = true
	}
	f.State = "completed"
	if f.Request.Training {
		f.Stage = "saved"
	}
	f.LeaseUntil = nil
	f.FailureCode = ""
	return s.saveFormation(ctx, p, f, "complete-"+id)
}
