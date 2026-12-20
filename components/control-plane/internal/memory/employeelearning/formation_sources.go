package employeelearning

import (
	"context"
	"errors"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// scanFormation 每批进度均落盘；重启重读来源时 Capture/Distill 回执收敛，不复制原始聊天正文。
func (s *Service) scanFormation(ctx context.Context, p iam.Principal, f Formation) (Formation, bool, error) {
	if f.Coverage.ScanComplete {
		return f, true, nil
	}
	catalog, ok := s.cfg.Sources.(SourceCatalog)
	if !ok {
		return f, false, employee.ErrUnavailable
	}
	root, err := s.cfg.Employees.EnsureRoot(ctx, p)
	if err != nil {
		return f, false, err
	}
	page, err := catalog.HistoricalSources(ctx, p, root.EmployeeID, f.Request.SourceWorkspaceID, f.Request.SourceProjectID, f.SourceCursor, 20)
	if err != nil {
		return f, false, err
	}
	for _, source := range page.Items {
		f.Coverage.SourcesScanned++
		e, err := s.Capture(ctx, p, source.EmployeeID, source.Source)
		if errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) {
			f.Coverage.Unavailable = append(f.Coverage.Unavailable, "source_not_authorized")
			continue
		}
		if err != nil {
			return f, false, err
		}
		if err = s.Distill(ctx, p, source.EmployeeID, e); err != nil {
			return f, false, err
		}
		f.Coverage.SourcesCaptured++
	}
	for _, reason := range page.Unavailable {
		if !slices.Contains(f.Coverage.Unavailable, reason) {
			f.Coverage.Unavailable = append(f.Coverage.Unavailable, reason)
		}
	}
	f.SourceCursor = page.NextCursor
	f.Coverage.ScanComplete = !page.HasMore
	if page.HasMore {
		f.State = "queued"
		f.LeaseUntil = nil
	}
	saved, err := s.saveFormation(ctx, p, f, "scan-"+f.ID+"-"+stable(page.NextCursor))
	return saved, !page.HasMore, err
}

// formationReferences 分析当前授权的员工目录，保留每条来源的员工和范围；发布阶段再限定适用范围。
func (s *Service) formationReferences(ctx context.Context, p iam.Principal, f Formation) ([]ExperienceRef, error) {
	ids := []string{f.EmployeeID}
	if len(f.Request.ExperienceIDs) == 0 {
		if directory, ok := s.cfg.Employees.(interface {
			List(context.Context, iam.Principal, employee.ListRequest) (employee.Page, error)
		}); ok {
			ids = nil
			for page := 1; ; page++ {
				result, err := directory.List(ctx, p, employee.ListRequest{Page: page, Size: 100, Lifecycle: employee.Active})
				if err != nil {
					return nil, err
				}
				for _, emp := range result.Items {
					ids = append(ids, emp.EmployeeID)
				}
				if page*100 >= result.Total {
					break
				}
			}
		}
	}
	refs := []ExperienceRef{}
	for _, id := range ids {
		values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: id}, false)
		if err != nil {
			return nil, err
		}
		for _, v := range values {
			x := v.Experience
			if len(f.Request.ExperienceIDs) == 0 && privatePublicationSource(x) {
				continue
			}
			if len(f.Request.ExperienceIDs) > 0 && !slices.Contains(f.Request.ExperienceIDs, x.ID) {
				continue
			}
			if f.Request.SourceWorkspaceID != "" && x.WorkspaceID != "" && x.WorkspaceID != f.Request.SourceWorkspaceID || f.Request.SourceProjectID != "" && x.ProjectID != f.Request.SourceProjectID {
				continue
			}
			refs = append(refs, ExperienceRef{EmployeeID: id, EntryID: x.ID, Revision: x.Revision, WorkspaceID: x.WorkspaceID, ProjectID: x.ProjectID, AudienceKind: x.AudienceKind, AudienceID: x.AudienceID, Generalized: x.Generalized})
			if len(refs) > 64 {
				return nil, employee.ErrInvalid
			}
		}
	}
	if len(f.Request.ExperienceIDs) > 0 && len(refs) != len(f.Request.ExperienceIDs) {
		return nil, employee.ErrForbidden
	}
	return refs, nil
}
func (s *Service) formationEntries(ctx context.Context, p iam.Principal, f Formation) ([]employee.Experience, error) {
	refs := f.ExperienceRefs
	if len(refs) == 0 {
		// 兼容旧形成记录；新的多员工引用始终明确携带 owner 内员工与 scope。
		for _, id := range f.ExperienceIDs {
			refs = append(refs, ExperienceRef{EmployeeID: f.EmployeeID, EntryID: id, Revision: f.ExperienceRevisions[id]})
		}
	}
	entries := []employee.Experience{}
	for _, ref := range refs {
		if ref.AudienceKind == "group" {
			continue
		}
		if !ref.Generalized && (ref.WorkspaceID != "" && ref.WorkspaceID != f.Request.WorkspaceID || ref.ProjectID != "" && ref.ProjectID != f.Request.ProjectID) {
			continue
		}
		values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: ref.EmployeeID, EntryID: ref.EntryID}, false)
		if err != nil {
			return nil, err
		}
		if len(values) != 1 {
			return nil, employee.ErrForbidden
		}
		x := values[0].Experience
		if x.Revision != ref.Revision {
			return nil, employee.ErrRevisionConflict
		}
		if !x.Generalized && (x.WorkspaceID != "" && x.WorkspaceID != f.Request.WorkspaceID || x.ProjectID != "" && x.ProjectID != f.Request.ProjectID) {
			continue
		}
		entries = append(entries, x)
	}
	return entries, nil
}

// ValidateWorkspacePublication 校验形成共享资产所用的每条权威经验。
func ValidateWorkspacePublication(workspaceID string, entries []employee.Experience) error {
	if workspaceID == "" || len(entries) == 0 {
		return employee.ErrNotReady
	}
	for _, entry := range entries {
		if entry.State != "active" || privatePublicationSource(entry) {
			return employee.ErrNotReady
		}
		if entry.Generalized {
			continue
		}
		if entry.Kind != "instruction" || entry.ProjectID != "" || entry.WorkspaceID != workspaceID {
			return employee.ErrNotReady
		}
	}
	return nil
}

func privatePublicationSource(entry employee.Experience) bool {
	return entry.PrivateSource || entry.WorkspaceID == "" || entry.AudienceKind != "" || entry.AudienceID != ""
}

func hasPrivatePublicationEvidence(sources []Source) bool {
	for _, source := range sources {
		// 当前诊断回执只接受个人 AssistantChat，公开工作区 ID 不能改变原始来源。
		if source.DiagnosticExecutionID != "" || source.WorkspaceID == "" || source.AudienceKind != "" || source.AudienceID != "" {
			return true
		}
	}
	return false
}

func supportedFormationScope(scope string) bool {
	return scope == "" || scope == "workspace"
}
